import { EventQueue } from '@dejanradmanovic/event-spec-api';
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
import { DEFAULT_CHANNEL, MAX_MESSAGE_BYTES, MAX_REQUEST_BYTES } from './config';
import type { RudderStackConfig } from './config';
import { HttpError, isRedirect, RateLimiter, Transport } from './http';
import { checkMessage, encodeMessage, timestamp, withSentAt } from './mapper';
import type { Encoded, QueuedMessage } from './mapper';

const VERSION = '0.1.0';
const BATCH_PATH = '/v1/batch';
const RETRYABLE = new Set([429, 500, 502, 503, 504]);
// The body is {"batch":[...]}.
const OVERHEAD = '{"batch":[]}'.length;

// RudderStackProvider sends analytics calls to a RudderStack data plane.
// Capabilities: track, identify, group, page and alias. Every call is queued and sent to
// /v1/batch in the order the calls were made, in requests of up to batchSize messages and
// MAX_REQUEST_BYTES. A call larger than MAX_MESSAGE_BYTES is rejected when it is made.
export class RudderStackProvider implements Provider {
  readonly #auth: string;
  readonly #host: string;
  readonly #endpoint: string;
  readonly #channel: string;
  readonly #transport: Transport;
  readonly #rateLimiter: RateLimiter;
  readonly #queue: EventQueue<Encoded>;
  readonly #description: string;
  // now is the clock for each message's sentAt.
  now: () => Date = () => new Date();

  // Throws when the configuration is invalid.
  constructor(config: RudderStackConfig) {
    const fail = (msg: string): never => {
      throw new Error(`rudderstack: ${msg}`);
    };
    if (!config.apiKey) fail("apiKey is required: the RudderStack source's write key");
    this.#auth = basicAuth(config.apiKey, '');

    const raw = (config.dataPlaneUrl ?? '').trim();
    if (!raw) {
      fail(
        "dataPlaneUrl is required: the workspace's data plane, from RudderStack's Connections page",
      );
    }
    let u: URL | undefined;
    try {
      u = new URL(raw);
    } catch {
      u = undefined;
    }
    if (!u || (u.protocol !== 'http:' && u.protocol !== 'https:') || !u.host) {
      fail('dataPlaneUrl: want an http or https URL');
    }
    const url = u as URL;
    // Not quoted: the URL holds credentials.
    if (url.username || url.password) {
      fail("dataPlaneUrl: credentials don't go in the URL; set apiKey to the write key");
    }
    if (url.search) fail('dataPlaneUrl: want a URL without a query');
    this.#host = `${url.protocol}//${url.host}${url.pathname}`.replace(/\/+$/, '');
    this.#endpoint = this.#host + BATCH_PATH;
    this.#channel = (config.channel ?? '').trim() || DEFAULT_CHANNEL;

    const batchSize = config.batchSize && config.batchSize > 0 ? config.batchSize : 100;
    this.#transport = new Transport(config);
    this.#rateLimiter = new RateLimiter(
      config.rateLimitConfig?.requestsPerSecond,
      config.rateLimitConfig?.burstSize,
    );
    this.#description = describe(config);
    this.#queue = new EventQueue<Encoded>((items) => this.#flushBatch(items), {
      batchSize,
      flushIntervalMs: config.flushIntervalMs ?? 10000,
      maxSize: config.maxQueueSize ?? 10000,
      overflowPolicy: config.overflowPolicy ?? 'drop_oldest',
    });
  }

  metadata(): ProviderMetadata {
    return {
      name: 'rudderstack',
      version: VERSION,
      capabilities: { track: true, identify: true, group: true, page: true, alias: true },
    };
  }

  hooks(): Hook[] {
    return [];
  }

  // track queues a track call as a RudderStack track message.
  async track(msg: TrackMessage): Promise<void> {
    this.#enqueue({ op: 'track', msg });
  }

  // identify queues an identify call as a RudderStack identify message.
  async identify(msg: IdentifyMessage): Promise<void> {
    this.#enqueue({ op: 'identify', msg });
  }

  // group queues a group call as a RudderStack group message.
  async group(msg: GroupMessage): Promise<void> {
    this.#enqueue({ op: 'group', msg });
  }

  // page queues a page call as a RudderStack page message.
  async page(msg: PageMessage): Promise<void> {
    this.#enqueue({ op: 'page', msg });
  }

  // alias queues an alias call as a RudderStack alias message, which links previousId to
  // userId.
  async alias(msg: AliasMessage): Promise<void> {
    this.#enqueue({ op: 'alias', msg });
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

  // #enqueue checks the call and encodes it now, so a call RudderStack would reject is
  // reported for that call instead of failing a whole batch later.
  #enqueue(q: QueuedMessage): void {
    const reason = checkMessage(q);
    if (reason) throw new Error(`rudderstack: ${reason}`);
    let e: Encoded;
    try {
      e = encodeMessage(q, this.#channel);
    } catch (err) {
      const cause = err instanceof Error ? err.message : String(err);
      throw new Error(`rudderstack: encode: ${cause}`);
    }
    if (e.bytes > MAX_MESSAGE_BYTES) {
      throw new Error(
        `rudderstack: the ${q.op} call is ${e.bytes} bytes as JSON; the most a message may be is ${MAX_MESSAGE_BYTES}`,
      );
    }
    this.#queue.enqueue(e);
  }

  // flushBatch sends the queued calls in order, in requests whose body stays within
  // MAX_REQUEST_BYTES; the queue hands over at most batchSize calls at a time. Every message
  // of a flush carries the same sentAt. Every request is attempted; a failure is thrown,
  // and several are thrown as one error naming each.
  async #flushBatch(items: Encoded[]): Promise<void> {
    const sentAt = timestamp(this.now());
    const errors: unknown[] = [];
    let chunk: string[] = [];
    let size = OVERHEAD;
    const send = async () => {
      if (chunk.length > 0) {
        try {
          await this.#send(chunk);
        } catch (err) {
          errors.push(err);
        }
      }
      chunk = [];
      size = OVERHEAD;
    };
    for (const item of items) {
      // The comma before every message but the first.
      let add = chunk.length > 0 ? item.bytes + 1 : item.bytes;
      if (chunk.length > 0 && size + add > MAX_REQUEST_BYTES) {
        await send();
        add = item.bytes;
      }
      chunk.push(withSentAt(item, sentAt));
      size += add;
    }
    await send();
    if (errors.length === 1) throw errors[0];
    if (errors.length > 1) {
      const reasons = errors.map((e) => (e instanceof Error ? e.message : String(e)));
      throw new Error(`rudderstack: ${errors.length} requests failed: ${reasons.join('; ')}`);
    }
  }

  // #send posts one batch with the transport's retries.
  async #send(messages: string[]): Promise<void> {
    const body = `{"batch":[${messages.join(',')}]}`;
    await this.#rateLimiter.wait();
    const label = `rudderstack: batch to ${this.#host}`;
    const resp = await this.#transport.send(
      this.#transport.rewrite(this.#endpoint),
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Authorization: this.#auth },
        body,
      },
      label,
      RETRYABLE,
    );
    await resp.body?.cancel();
    if (resp.status >= 200 && resp.status <= 299 && resp.type !== 'opaqueredirect') return;
    throw statusError(label, resp);
  }
}

function statusError(label: string, resp: Response): HttpError {
  const s = resp.status;
  let reason = '';
  if (isRedirect(resp)) reason = ': redirects are not followed';
  else if (s === 400) reason = ': RudderStack rejected the batch as malformed';
  else if (s === 401) {
    reason =
      ": RudderStack rejected the write key; check apiKey and that it belongs to this data plane's workspace";
  } else if (s === 404) {
    reason = ': the source is disabled, or the URL is not a RudderStack data plane';
  } else if (s === 413) reason = ': the request is too large; lower batchSize';
  return new HttpError(`${label}: HTTP ${s}${reason}`, s);
}

// basicAuth is an HTTP Basic Authorization value, with the credentials encoded as UTF-8.
function basicAuth(user: string, password: string): string {
  const bytes = new TextEncoder().encode(`${user}:${password}`);
  return `Basic ${btoa(String.fromCharCode(...bytes))}`;
}

// describe states the configuration with the write key and the proxy URL redacted. The
// constructor has already rejected a data plane URL with credentials.
function describe(c: RudderStackConfig): string {
  const parts: string[] = [];
  if (c.dataPlaneUrl) parts.push(`dataPlaneUrl: ${c.dataPlaneUrl}`);
  if (c.channel) parts.push(`channel: ${c.channel}`);
  if (c.apiKey) parts.push('apiKey: [redacted]');
  if (c.proxyUrl) parts.push(`proxyUrl: [redacted], proxyMode: ${c.proxyMode ?? 'direct'}`);
  return `RudderStackProvider{${parts.join(', ')}}`;
}
