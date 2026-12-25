import { ErrUnsupportedOperation, EventQueue } from '@dejanradmanovic/event-spec-api';
import type {
  AliasMessage,
  GroupMessage,
  Hook,
  IdentifyMessage,
  PageMessage,
  Provider,
  ProviderMetadata,
  TrackMessage,
} from '@dejanradmanovic/event-spec-api';
import {
  MAX_EVENTS_PER_REQUEST,
  MAX_REMEMBERED_USERS,
  MAX_REQUEST_BYTES,
  MAX_USER_PROPERTIES,
  MAX_VALUE_LENGTH,
  MAX_VALUE_LENGTH_360,
} from './config';
import type { GA4Config } from './config';
import { HttpError, isRedirect, RateLimiter, Transport } from './http';
import { checkUserProperties, encode, mapCall, userPropertiesObject } from './mapper';
import type { Head, QueuedMessage } from './mapper';
import { userKey, Users } from './users';

const VERSION = '0.1.0';
const GLOBAL_HOST = 'https://www.google-analytics.com';
const EU_HOST = 'https://region1.google-analytics.com';
const COLLECT_PATH = '/mp/collect';
const DEBUG_PATH = '/debug/mp/collect';
const RETRYABLE = new Set([429, 500, 502, 503, 504]);

const utf8 = new TextEncoder();
const bytes = (s: string): number => utf8.encode(s).length;

// The events of one request head, in call order.
interface Group {
  head: Head;
  events: string[];
}

// GA4Provider sends analytics calls to Google Analytics 4 through the Measurement
// Protocol.
//
// Capabilities: track and page, and identify unless disableIdentifyUserProperties is set.
// group and alias throw ErrUnsupportedOperation. A page call is sent as a page_view event.
// Every call is queued; a flush sends each user's events in requests of up to
// MAX_EVENTS_PER_REQUEST events and MAX_REQUEST_BYTES. A call GA4 would drop fails when it
// is made.
export class GA4Provider implements Provider {
  readonly #endpoint: string;
  readonly #query: [string, string][];
  readonly #host: string;
  readonly #web: boolean;
  readonly #debug: boolean;
  readonly #identify: boolean;
  readonly #maxValue: number;
  readonly #batchSize: number;
  readonly #users = new Users(MAX_REMEMBERED_USERS);
  readonly #transport: Transport;
  readonly #rateLimiter: RateLimiter;
  readonly #queue: EventQueue<QueuedMessage>;
  readonly #description: string;

  // Throws when the configuration is invalid.
  constructor(config: GA4Config) {
    const fail = (msg: string): never => {
      throw new Error(`ga4: ${msg}`);
    };
    if (!config.apiKey) {
      fail("apiKey is required: the data stream's Measurement Protocol API secret");
    }
    const measurementId = (config.measurementId ?? '').trim();
    const firebaseAppId = (config.firebaseAppId ?? '').trim();
    if (measurementId && firebaseAppId) {
      fail(
        'set measurementId for a web data stream or firebaseAppId for an app data stream, not both',
      );
    }
    if (!measurementId && !firebaseAppId) {
      fail('measurementId (a web data stream) or firebaseAppId (an app data stream) is required');
    }
    this.#query = [
      ['api_secret', config.apiKey],
      measurementId ? ['measurement_id', measurementId] : ['firebase_app_id', firebaseAppId],
    ];

    let host = GLOBAL_HOST;
    const region = (config.region ?? '').trim().toLowerCase();
    if (region === 'eu') host = EU_HOST;
    else if (region !== '' && region !== 'global') {
      fail(`region "${config.region}": want "global" or "eu"`);
    }
    this.#debug = config.debug ?? false;
    this.#endpoint = host + (this.#debug ? DEBUG_PATH : COLLECT_PATH);
    this.#host = host.replace(/^https:\/\//, '');
    this.#web = measurementId !== '';
    this.#identify = !config.disableIdentifyUserProperties;
    this.#maxValue = config.analytics360 ? MAX_VALUE_LENGTH_360 : MAX_VALUE_LENGTH;
    this.#batchSize =
      config.batchSize && config.batchSize > 0 && config.batchSize <= MAX_EVENTS_PER_REQUEST
        ? config.batchSize
        : MAX_EVENTS_PER_REQUEST;

    this.#transport = new Transport(config);
    this.#rateLimiter = new RateLimiter(
      config.rateLimitConfig?.requestsPerSecond,
      config.rateLimitConfig?.burstSize,
    );
    this.#description = describe(config);
    this.#queue = new EventQueue<QueuedMessage>((items) => this.#flushBatch(items), {
      batchSize: config.batchSize && config.batchSize > 0 ? config.batchSize : 100,
      flushIntervalMs: config.flushIntervalMs ?? 10000,
      maxSize: config.maxQueueSize ?? 10000,
      overflowPolicy: config.overflowPolicy ?? 'drop_oldest',
    });
  }

  metadata(): ProviderMetadata {
    return {
      name: 'ga4',
      version: VERSION,
      capabilities: {
        track: true,
        identify: this.#identify,
        group: false,
        page: true,
        alias: false,
      },
    };
  }

  hooks(): Hook[] {
    return [];
  }

  // track queues a track call as a GA4 event of the same name.
  async track(msg: TrackMessage): Promise<void> {
    this.#enqueue({ op: 'track', msg });
  }

  // identify keeps the user's traits, to send as user_properties with the user's later
  // events, which are matched by user ID, or by anonymous ID when the call has none. The
  // traits are checked now; nothing is sent until the user's next event. With
  // disableIdentifyUserProperties it throws ErrUnsupportedOperation.
  async identify(msg: IdentifyMessage): Promise<void> {
    if (!this.#identify) throw ErrUnsupportedOperation;
    if (!userKey(msg.userId, msg.anonymousId)) {
      throw new Error('ga4: the identify call has neither a user ID nor an anonymous ID');
    }
    const traits = checkUserProperties(msg.traits);
    const n = Object.keys(traits).length;
    if (n > MAX_USER_PROPERTIES) {
      throw new Error(
        `ga4: the identify call has ${n} user properties; GA4 takes at most ${MAX_USER_PROPERTIES}`,
      );
    }
    // Queued, so the traits reach the events that follow the call, and not those before it.
    this.#queue.enqueue({ op: 'identify', msg: { ...msg, traits } });
  }

  // group throws: GA4 has no group call.
  async group(_msg: GroupMessage): Promise<void> {
    throw ErrUnsupportedOperation;
  }

  // page queues a page call as a page_view event. Its name is the page_title, and the url,
  // referrer and title properties are sent as page_location, page_referrer and page_title.
  async page(msg: PageMessage): Promise<void> {
    this.#enqueue({ op: 'page', msg });
  }

  // alias throws: GA4 has no alias call.
  async alias(_msg: AliasMessage): Promise<void> {
    throw ErrUnsupportedOperation;
  }

  // flush sends everything queued and waits for it.
  async flush(): Promise<void> {
    await this.#queue.flushAll();
  }

  // shutdown sends everything queued and stops the flush timer.
  async shutdown(): Promise<void> {
    await this.#queue.shutdown();
  }

  // The provider's string forms describe its configuration with the secrets redacted.
  toString(): string {
    return this.#description;
  }

  toJSON(): string {
    return this.#description;
  }

  [Symbol.for('nodejs.util.inspect.custom')](): string {
    return this.#description;
  }

  // #enqueue checks the call now, so a call GA4 would drop is reported for that call.
  #enqueue(q: Exclude<QueuedMessage, { op: 'identify' }>): void {
    const m = mapCall(q, this.#web, this.#maxValue);
    let size: number;
    try {
      size = requestSize(m.head, [encode(m.event)]);
    } catch (err) {
      throw new Error(`ga4: encode: ${err instanceof Error ? err.message : String(err)}`);
    }
    if (size > MAX_REQUEST_BYTES) {
      throw new Error(
        `ga4: the ${q.op} call is ${size} bytes as JSON; a GA4 request must be under 130 kB`,
      );
    }
    this.#queue.enqueue(q);
  }

  // #flushBatch sends the queued calls. Identify calls update their user's user properties
  // in call order, so an event gets the traits identified before it. Events are grouped by
  // request head (the IDs, IP and user properties), each group in call order, and each
  // group is sent in requests of up to batchSize events within MAX_REQUEST_BYTES. Every
  // request is attempted; a failure is thrown, and several are thrown as one error naming
  // each.
  async #flushBatch(items: QueuedMessage[]): Promise<void> {
    const errors: unknown[] = [];
    const groups = new Map<string, Group>();
    for (const q of items) {
      if (q.op === 'identify') {
        this.#users.merge(userKey(q.msg.userId, q.msg.anonymousId), q.msg.traits);
        continue;
      }
      try {
        const m = mapCall(q, this.#web, this.#maxValue);
        m.head.user_properties = userPropertiesObject(
          this.#users.get(userKey(q.msg.userId, q.msg.anonymousId)),
        );
        if (!m.head.user_properties) delete m.head.user_properties;
        const key = encode(m.head);
        let g = groups.get(key);
        if (!g) {
          g = { head: m.head, events: [] };
          groups.set(key, g);
        }
        g.events.push(encode(m.event));
      } catch (err) {
        errors.push(err);
      }
    }
    for (const g of groups.values()) {
      // The head with "events":[] once, then each event and its comma.
      const overhead = requestSize(g.head, []);
      let chunk: string[] = [];
      let size = overhead;
      for (const e of g.events) {
        let add = bytes(e) + (chunk.length > 0 ? 1 : 0);
        if (
          chunk.length > 0 &&
          (chunk.length === this.#batchSize || size + add > MAX_REQUEST_BYTES)
        ) {
          await this.#trySend(g.head, chunk, errors);
          chunk = [];
          size = overhead;
          add = bytes(e);
        }
        chunk.push(e);
        size += add;
      }
      if (chunk.length > 0) await this.#trySend(g.head, chunk, errors);
    }
    if (errors.length === 1) throw errors[0];
    if (errors.length > 1) {
      const reasons = errors.map((e) => (e instanceof Error ? e.message : String(e)));
      throw new Error(`ga4: ${errors.length} requests failed: ${reasons.join('; ')}`);
    }
  }

  async #trySend(head: Head, events: string[], errors: unknown[]): Promise<void> {
    try {
      await this.#send(head, events);
    } catch (err) {
      errors.push(err);
    }
  }

  // #send posts one request with the transport's retries.
  async #send(head: Head, events: string[]): Promise<void> {
    const body = requestBody(head, events);
    await this.#rateLimiter.wait();
    const label =
      events.length === 1
        ? `ga4: 1 event to ${this.#host}`
        : `ga4: ${events.length} events to ${this.#host}`;
    const resp = await this.#transport.send(
      this.#target(),
      { method: 'POST', headers: { 'Content-Type': 'application/json' }, body },
      label,
      RETRYABLE,
    );
    if (resp.status < 200 || resp.status > 299 || resp.type === 'opaqueredirect') {
      await resp.body?.cancel();
      const reason = isRedirect(resp) ? ': redirects are not followed' : '';
      throw new HttpError(`${label}: HTTP ${resp.status}${reason}`, resp.status);
    }
    if (!this.#debug) {
      await resp.body?.cancel();
      return;
    }
    validationError(label, await resp.text());
  }

  // #target is the request URL: the endpoint through the proxy settings, with the stream's
  // query added to any query the proxy URL has.
  #target(): string {
    const u = new URL(this.#transport.rewrite(this.#endpoint));
    for (const [k, v] of this.#query) u.searchParams.set(k, v);
    u.searchParams.sort();
    return u.toString();
  }
}

// requestBody is the request for head and its encoded events. Its keys are in the Go
// provider's order.
function requestBody(head: Head, events: string[]): string {
  const parts: string[] = [];
  for (const k of [
    'client_id',
    'app_instance_id',
    'user_id',
    'ip_override',
    'user_properties',
  ] as const) {
    if (head[k] !== undefined) parts.push(`${JSON.stringify(k)}:${encode(head[k])}`);
  }
  parts.push(`"events":[${events.join(',')}]`);
  return `{${parts.join(',')}}`;
}

// requestSize is the size in bytes of a request for head and events.
function requestSize(head: Head, events: string[]): number {
  return bytes(requestBody(head, events));
}

// validationError throws the validation server's messages, if any.
function validationError(label: string, body: string): void {
  let resp: {
    validationMessages?: { fieldPath?: string; description?: string; validationCode?: string }[];
  };
  try {
    resp = JSON.parse(body);
  } catch {
    throw new Error(`${label}: the validation server's response is not JSON`);
  }
  const msgs = resp?.validationMessages ?? [];
  if (msgs.length === 0) return;
  const text = msgs.map((m) => {
    const s = `${m.validationCode ?? ''}: ${m.description ?? ''}`;
    return m.fieldPath ? `${m.fieldPath}: ${s}` : s;
  });
  throw new Error(`${label}: the validation server reports ${text.join('; ')}`);
}

// describe states the configuration with the API secret and the proxy URL redacted.
function describe(c: GA4Config): string {
  const parts: string[] = [];
  if (c.measurementId) parts.push(`measurementId: ${c.measurementId}`);
  if (c.firebaseAppId) parts.push(`firebaseAppId: ${c.firebaseAppId}`);
  if (c.region) parts.push(`region: ${c.region}`);
  if (c.debug) parts.push('debug: true');
  if (c.analytics360) parts.push('analytics360: true');
  if (c.disableIdentifyUserProperties) parts.push('disableIdentifyUserProperties: true');
  if (c.apiKey) parts.push('apiKey: [redacted]');
  if (c.proxyUrl) parts.push(`proxyUrl: [redacted], proxyMode: ${c.proxyMode ?? 'direct'}`);
  return `GA4Provider{${parts.join(', ')}}`;
}
