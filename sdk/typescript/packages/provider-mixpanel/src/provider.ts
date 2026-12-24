import { EventQueue, ErrUnsupportedOperation } from '@dejanradmanovic/event-spec-api';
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
import { DEFAULT_GROUP_KEY, US_HOST } from './config';
import type { MixpanelApi, MixpanelConfig } from './config';
import { HttpError, isRedirect, RateLimiter, Transport } from './http';
import { checkMessage, encode, mapBatch } from './mapper';
import type { ImportEvent, QueuedMessage } from './mapper';

const VERSION = '0.1.0';
// The most events or profile updates Mixpanel takes in one request.
const MAX_BATCH_SIZE = 2000;
const RETRYABLE = new Set([429, 500, 502, 503, 504]);

// MixpanelProvider sends analytics calls to Mixpanel.
// Capabilities: track, identify and group. page and alias throw ErrUnsupportedOperation:
// Mixpanel has no page concept, and links an anonymous user to an identified one through
// the $device_id and $user_id that every event carries. Every call is queued and sent in
// batches of up to batchSize, at most 2000, one request per Mixpanel API.
//
// With the track API every request is a form post with the token in its body, as Mixpanel's
// client SDKs send, which a browser sends without a CORS preflight; with the import API
// every request is JSON, and events are authenticated.
export class MixpanelProvider implements Provider {
  readonly #token: string;
  readonly #host: string;
  readonly #api: MixpanelApi;
  readonly #eventsUrl: string;
  readonly #engageUrl: string;
  readonly #groupsUrl: string;
  readonly #eventsAuth: string | undefined;
  readonly #groupKey: string;
  readonly #batchSize: number;
  readonly #transport: Transport;
  readonly #rateLimiter: RateLimiter;
  readonly #queue: EventQueue<QueuedMessage>;
  readonly #description: string;

  // Throws when the configuration is invalid.
  constructor(config: MixpanelConfig) {
    const fail = (msg: string): never => {
      throw new Error(`mixpanel: ${msg}`);
    };
    if (!config.apiKey) fail('apiKey is required: the Mixpanel project token');
    this.#token = config.apiKey;

    const raw = (config.host ?? '').trim() || US_HOST;
    let u: URL | undefined;
    try {
      u = new URL(raw);
    } catch {
      u = undefined;
    }
    if (!u || (u.protocol !== 'http:' && u.protocol !== 'https:') || !u.host) {
      fail(`host: want an http or https URL such as ${US_HOST}`);
    }
    const url = u as URL;
    // Not quoted: the URL holds credentials.
    if (url.username || url.password) {
      fail("host: credentials don't go in the host; set apiKey or the service account");
    }
    if (url.search) fail('host: want a URL without a query');
    this.#host = `${url.protocol}//${url.host}${url.pathname}`.replace(/\/+$/, '');

    const sa = config.serviceAccount;
    const api = config.api ?? (sa ? 'import' : 'track');
    if (api !== 'track' && api !== 'import') {
      fail(`api: want track or import, got "${config.api}"`);
    }
    // A browser would carry the secret, and /track doesn't take it.
    if (api === 'track' && sa) fail('service account: it authenticates /import; set api to import');
    this.#api = api;

    // /track and the profile APIs take ip=1 to place the update at the request's address:
    // in a browser, the user's.
    let query = '?ip=1&verbose=1';
    this.#eventsUrl = `${this.#host}/track${query}`;
    this.#eventsAuth = undefined;
    if (api === 'import') {
      query = '?verbose=1';
      this.#eventsUrl = `${this.#host}/import?strict=1`;
      this.#eventsAuth = basicAuth(this.#token, '');
    }
    if (sa) {
      if (!sa.username) fail('service account: the username is required');
      if (!sa.secret) fail('service account: the secret is required');
      if (!sa.projectId) fail('service account: the project ID is required');
      this.#eventsUrl += `&project_id=${encodeURIComponent(sa.projectId)}`;
      this.#eventsAuth = basicAuth(sa.username, sa.secret);
    }
    this.#engageUrl = `${this.#host}/engage${query}`;
    this.#groupsUrl = `${this.#host}/groups${query}`;

    this.#groupKey = (config.groupKey ?? '').trim() || DEFAULT_GROUP_KEY;
    const batchSize = config.batchSize && config.batchSize > 0 ? config.batchSize : 100;
    this.#batchSize = Math.min(batchSize, MAX_BATCH_SIZE);
    this.#transport = new Transport(config);
    this.#rateLimiter = new RateLimiter(
      config.rateLimitConfig?.requestsPerSecond,
      config.rateLimitConfig?.burstSize,
    );
    this.#description = describe(config);
    this.#queue = new EventQueue<QueuedMessage>((items) => this.#flushBatch(items), {
      batchSize,
      flushIntervalMs: config.flushIntervalMs ?? 10000,
      maxSize: config.maxQueueSize ?? 10000,
      overflowPolicy: config.overflowPolicy ?? 'drop_oldest',
    });
  }

  metadata(): ProviderMetadata {
    return {
      name: 'mixpanel',
      version: VERSION,
      capabilities: { track: true, identify: true, group: true, page: false, alias: false },
    };
  }

  hooks(): Hook[] {
    return [];
  }

  // track queues a track call as a Mixpanel event of the same name.
  async track(msg: TrackMessage): Promise<void> {
    this.#enqueue({ op: 'track', msg });
  }

  // identify queues an identify call, which sets the traits on the user's profile.
  async identify(msg: IdentifyMessage): Promise<void> {
    this.#enqueue({ op: 'identify', msg });
  }

  // group queues a group call, which sets the traits on the group's profile and, with a
  // user ID, adds the group to the user's profile.
  async group(msg: GroupMessage): Promise<void> {
    this.#enqueue({ op: 'group', msg });
  }

  // page throws ErrUnsupportedOperation: Mixpanel has no page concept.
  async page(_msg: PageMessage): Promise<void> {
    throw ErrUnsupportedOperation;
  }

  // alias throws ErrUnsupportedOperation: Mixpanel links an anonymous user to an identified
  // one through the $device_id and $user_id that every event carries.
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

  #enqueue(q: QueuedMessage): void {
    const reason = checkMessage(q);
    if (reason) throw new Error(`mixpanel: ${reason}`);
    this.#queue.enqueue(q);
  }

  // flushBatch sends the queued calls: events to /track or /import, user profile updates
  // to /engage and group profile updates to /groups, each in requests of up to batchSize
  // and in call order. Every request is attempted; a failure is thrown, and several are thrown as one
  // error naming each.
  async #flushBatch(items: QueuedMessage[]): Promise<void> {
    const m = mapBatch(items, this.#token, this.#groupKey, this.#api);
    const errors: unknown[] = [];
    const each = async <T>(list: T[], send: (chunk: T[]) => Promise<void>) => {
      for (let start = 0; start < list.length; start += this.#batchSize) {
        try {
          await send(list.slice(start, start + this.#batchSize));
        } catch (err) {
          errors.push(err);
        }
      }
    };
    await each(m.events, (chunk) =>
      this.#api === 'track'
        ? this.#sendVerbose('events', this.#eventsUrl, chunk)
        : this.#sendEvents(chunk),
    );
    await each(m.profiles, (chunk) => this.#sendVerbose('user profiles', this.#engageUrl, chunk));
    await each(m.groups, (chunk) => this.#sendVerbose('group profiles', this.#groupsUrl, chunk));
    if (errors.length === 1) throw errors[0];
    if (errors.length > 1) {
      const reasons = errors.map((e) => (e instanceof Error ? e.message : String(e)));
      throw new Error(`mixpanel: ${errors.length} requests failed: ${reasons.join('; ')}`);
    }
  }

  // #sendEvents sends events to /import. With strict validation Mixpanel stores the valid
  // events of a batch and reports the others, which are not sent again: they would fail the
  // same way.
  async #sendEvents(events: ImportEvent[]): Promise<void> {
    const label = `import to ${this.#host}`;
    const resp = await this.#post(label, this.#eventsUrl, this.#eventsAuth, this.#body(events));
    if (resp.status >= 200 && resp.status <= 299 && resp.type !== 'opaqueredirect') {
      await resp.body?.cancel();
      return;
    }
    if (resp.status === 400) {
      const failed = parse(await resp.text())?.failed_records;
      if (Array.isArray(failed) && failed.length > 0) {
        const reasons = new Set<string>();
        for (const r of failed as { field?: string; message?: string }[]) {
          reasons.add(r.field ? `${r.field}: ${r.message ?? ''}` : (r.message ?? ''));
        }
        throw new HttpError(
          `mixpanel: Mixpanel rejected ${failed.length} of ${events.length} events: ` +
            [...reasons].sort().join('; '),
          400,
        );
      }
    } else {
      await resp.body?.cancel();
    }
    throw this.#statusError(label, resp);
  }

  // #sendVerbose sends /track events, or user or group profile updates. Mixpanel answers 200
  // either way, and says in the body whether it took them.
  async #sendVerbose(what: string, endpoint: string, updates: unknown[]): Promise<void> {
    const label = `${what} to ${this.#host}`;
    const resp = await this.#post(label, endpoint, undefined, this.#body(updates));
    if (resp.status < 200 || resp.status > 299 || resp.type === 'opaqueredirect') {
      await resp.body?.cancel();
      throw this.#statusError(label, resp);
    }
    const body = parse(await resp.text());
    if (!body) {
      throw new Error(
        `mixpanel: ${label}: unexpected response; check that host is a Mixpanel API host`,
      );
    }
    if (body.status !== 1) {
      const noun = what === 'events' ? 'events' : 'updates';
      throw new Error(`mixpanel: ${label}: Mixpanel rejected the ${noun}: ${String(body.error)}`);
    }
  }

  // #post sends body with the transport's retries, and returns the final response.
  async #post(
    label: string,
    endpoint: string,
    auth: string | undefined,
    body: string,
  ): Promise<Response> {
    await this.#rateLimiter.wait();
    const headers: Record<string, string> = {
      'Content-Type':
        this.#api === 'track' ? 'application/x-www-form-urlencoded' : 'application/json',
    };
    if (auth) headers.Authorization = auth;
    return this.#transport.send(
      this.#transport.rewrite(endpoint),
      { method: 'POST', headers, body },
      `mixpanel: ${label}`,
      RETRYABLE,
    );
  }

  // #body encodes a request's items: as JSON for /import, or for /track as a form with the
  // JSON in its data field, which a browser sends without a CORS preflight.
  #body(items: unknown[]): string {
    const json = encode(items);
    return this.#api === 'track' ? new URLSearchParams({ data: json }).toString() : json;
  }

  #statusError(label: string, resp: Response): HttpError {
    const s = resp.status;
    let reason = '';
    if (isRedirect(resp)) reason = ': redirects are not followed';
    else if (s === 401) {
      reason = ': Mixpanel rejected the credentials; check the project token or service account';
    } else if (s === 403) {
      reason =
        ": Mixpanel refused the request; check that host is the project's region " +
        'and that the service account can reach the project';
    } else if (s === 413) reason = ': the request is too large; lower batchSize';
    return new HttpError(`mixpanel: ${label}: HTTP ${s}${reason}`, s);
  }
}

// parse reads a JSON object, or returns undefined.
function parse(text: string): Record<string, unknown> | undefined {
  try {
    const v: unknown = JSON.parse(text);
    return v && typeof v === 'object' && !Array.isArray(v)
      ? (v as Record<string, unknown>)
      : undefined;
  } catch {
    return undefined;
  }
}

// basicAuth is an HTTP Basic Authorization value, with the credentials encoded as UTF-8.
function basicAuth(user: string, password: string): string {
  const bytes = new TextEncoder().encode(`${user}:${password}`);
  return `Basic ${btoa(String.fromCharCode(...bytes))}`;
}

// describe states the configuration with the token, the service account secret and the
// proxy URL redacted.
function describe(c: MixpanelConfig): string {
  const parts: string[] = [];
  if (c.host) parts.push(`host: ${c.host.includes('@') ? '[redacted]' : c.host}`);
  if (c.api) parts.push(`api: ${c.api}`);
  if (c.groupKey) parts.push(`groupKey: ${c.groupKey}`);
  if (c.apiKey) parts.push('apiKey: [redacted]');
  if (c.serviceAccount) {
    parts.push(
      `serviceAccount: {username: ${c.serviceAccount.username}, secret: [redacted], ` +
        `projectId: ${c.serviceAccount.projectId}}`,
    );
  }
  if (c.proxyUrl) parts.push(`proxyUrl: [redacted], proxyMode: ${c.proxyMode ?? 'direct'}`);
  return `MixpanelProvider{${parts.join(', ')}}`;
}
