import { ErrUnsupportedOperation, EventQueue } from '@event-spec/api';
import type {
  Provider,
  ProviderMetadata,
  Hook,
  TrackMessage,
  IdentifyMessage,
  GroupMessage,
  PageMessage,
  AliasMessage,
} from '@event-spec/api';
import type { EventSpecConfig } from './config';

export type { EventSpecConfig } from './config';

const VERSION = '1.0.0';

// These keep a request below what servers accept: event-spec Cloud takes 500 events and 1 MiB.
const MAX_REQUEST_EVENTS = 500;
const MAX_REQUEST_BYTES = 900_000;

const RETRYABLE_STATUSES = new Set([429, 500, 502, 503, 504]);

// QueuedEvent is a call as it goes into a batch: its JSON, and how many bytes that is.
interface QueuedEvent {
  json: string;
  bytes: number;
}

// StatusError is an answer other than 2xx.
class StatusError extends Error {
  constructor(
    readonly status: number,
    path: string,
  ) {
    super(`event-spec provider: unexpected status ${status} from ${path}`);
  }
}

// EventSpecProvider is a thin-client Provider that forwards every analytics call
// to an event-spec runtime ingestion server over HTTP.
//
// Calls are queued and sent in batches, so they return before their event is sent. Call
// shutdown() before the program ends, or flush() in a serverless function, or the events still
// in the queue are lost.
export class EventSpecProvider implements Provider {
  private readonly baseURL: string;
  private readonly fetchImpl: typeof fetch | undefined;
  private readonly apiKey: string;
  private readonly source: string;
  private readonly maxRetries: number;
  private readonly initialBackoffMs: number;
  private readonly maxBackoffMs: number;
  private readonly multiplier: number;
  private readonly jitter: boolean;
  private readonly rateLimitIntervalMs: number;
  private readonly queue: EventQueue<QueuedEvent>;
  private nextSendTime = 0;
  private closed = false;

  constructor(config: EventSpecConfig) {
    const retry = config.retryConfig ?? {};
    const rateLimit = config.rateLimitConfig ?? {};

    this.baseURL = resolveBaseURL(config);
    this.fetchImpl = config.fetch;
    this.apiKey = config.apiKey;
    this.source = config.source;
    this.maxRetries = retry.maxRetries ?? 3;
    this.initialBackoffMs = retry.initialBackoffMs ?? 100;
    this.maxBackoffMs = retry.maxBackoffMs ?? 30_000;
    this.multiplier = retry.multiplier ?? 2.0;
    this.jitter = retry.jitter ?? true;
    this.rateLimitIntervalMs =
      rateLimit.requestsPerSecond && rateLimit.requestsPerSecond > 0
        ? Math.ceil(1000 / rateLimit.requestsPerSecond)
        : 0;
    this.queue = new EventQueue((events) => this.sendBatch(events), {
      batchSize: Math.min(config.batchSize ?? 100, MAX_REQUEST_EVENTS),
      flushIntervalMs: config.flushIntervalMs ?? 10_000,
      maxSize: config.maxQueueSize ?? 10_000,
      overflowPolicy: config.overflowPolicy ?? 'drop_oldest',
    });
  }

  metadata(): ProviderMetadata {
    return {
      name: 'event-spec',
      version: VERSION,
      capabilities: { track: true, identify: true, group: true, page: true, alias: true },
    };
  }

  hooks(): Hook[] {
    return [];
  }

  async track(msg: TrackMessage): Promise<void> {
    this.enqueue({
      type: 'track',
      message_id: msg.messageId || undefined,
      event_name: msg.eventName,
      properties: msg.properties,
      context: buildContext(msg),
      timestamp: msg.timestamp.toISOString(),
    });
  }

  async identify(msg: IdentifyMessage): Promise<void> {
    this.enqueue({
      type: 'identify',
      message_id: msg.messageId || undefined,
      user_id: msg.userId,
      traits: msg.traits,
      context: buildContext(msg),
      timestamp: msg.timestamp.toISOString(),
    });
  }

  async group(msg: GroupMessage): Promise<void> {
    this.enqueue({
      type: 'group',
      message_id: msg.messageId || undefined,
      group_id: msg.groupId,
      traits: msg.traits,
      context: buildContext(msg),
      timestamp: msg.timestamp.toISOString(),
    });
  }

  async page(msg: PageMessage): Promise<void> {
    this.enqueue({
      type: 'page',
      message_id: msg.messageId || undefined,
      name: msg.name,
      properties: msg.properties,
      context: buildContext(msg),
      timestamp: msg.timestamp.toISOString(),
    });
  }

  async alias(msg: AliasMessage): Promise<void> {
    this.enqueue({
      type: 'alias',
      message_id: msg.messageId || undefined,
      user_id: msg.userId,
      previous_id: msg.previousId,
      timestamp: msg.timestamp.toISOString(),
    });
  }

  // flush sends every queued call, then asks the server to send on what it holds itself.
  async flush(): Promise<void> {
    this.checkOpen();
    await this.queue.flushAll();
    await this.post('/v1/flush', JSON.stringify({ source: this.source }));
  }

  // shutdown does what flush does, then every later call throws.
  async shutdown(): Promise<void> {
    this.checkOpen();
    this.closed = true;
    await this.queue.shutdown();
    await this.post('/v1/flush', JSON.stringify({ source: this.source }));
  }

  private checkOpen(): void {
    if (this.closed) throw new Error('event-spec provider: already shut down');
  }

  private enqueue(event: Record<string, unknown>): void {
    this.checkOpen();
    const json = JSON.stringify(event);
    this.queue.enqueue({ json, bytes: new TextEncoder().encode(json).length });
  }

  // sendBatch sends queued calls in as many requests as their size needs. One that fails
  // doesn't stop the ones after it; the first error is thrown at the end.
  private async sendBatch(events: QueuedEvent[]): Promise<void> {
    const requests: QueuedEvent[][] = [];
    let size = Infinity;
    for (const event of events) {
      if (size + event.bytes > MAX_REQUEST_BYTES) {
        requests.push([]);
        size = 0;
      }
      requests[requests.length - 1]!.push(event);
      size += event.bytes + 1; // the comma
    }
    await this.each(requests);
  }

  private async each(requests: QueuedEvent[][]): Promise<void> {
    const errors: unknown[] = [];
    for (const events of requests) {
      await this.sendEvents(events).catch((err: unknown) => errors.push(err));
    }
    if (errors.length > 0) throw errors[0];
  }

  // sendEvents sends one request. A server can refuse a whole request because of one event in
  // it, so a refused request is sent again as two halves, down to the event at fault. The
  // events keep their message IDs, so one that did arrive the first time isn't counted twice.
  private async sendEvents(events: QueuedEvent[]): Promise<void> {
    const items = events.map((event) => event.json).join(',');
    try {
      await this.post('/v1/batch', `{"source":${JSON.stringify(this.source)},"events":[${items}]}`);
    } catch (err) {
      const refused = err instanceof StatusError && (err.status === 400 || err.status === 413);
      if (!refused || events.length < 2) throw err;
      const half = Math.floor(events.length / 2);
      await this.each([events.slice(0, half), events.slice(half)]);
    }
  }

  private async post(path: string, body: string): Promise<void> {
    // Rate limiting: reserve a send slot and delay until it opens.
    if (this.rateLimitIntervalMs > 0) {
      const now = Date.now();
      const waitUntil = Math.max(now, this.nextSendTime);
      this.nextSendTime = waitUntil + this.rateLimitIntervalMs;
      if (waitUntil > now) {
        await sleep(waitUntil - now);
      }
    }

    let lastError: Error | undefined;
    let backoff = this.initialBackoffMs;

    for (let attempt = 0; attempt <= this.maxRetries; attempt++) {
      if (attempt > 0) {
        const delay = this.jitter ? backoff * (0.5 + Math.random() * 0.5) : backoff;
        await sleep(delay);
        backoff = Math.min(backoff * this.multiplier, this.maxBackoffMs);
      }
      try {
        const resp = await (this.fetchImpl ?? fetch)(this.baseURL + path, {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            Accept: 'application/json',
            Authorization: `Bearer ${this.apiKey}`,
          },
          body,
        });
        if (!resp.ok) {
          throw new StatusError(resp.status, path);
        }
        return;
      } catch (err) {
        lastError = err instanceof Error ? err : new Error(String(err));
        if (err instanceof StatusError && !RETRYABLE_STATUSES.has(err.status)) break;
        if (attempt === this.maxRetries) break;
      }
    }
    throw lastError ?? new Error(`event-spec provider: request to ${path} failed`);
  }
}

// resolveBaseURL applies proxy rewriting from config to the baseURL.
function resolveBaseURL(config: EventSpecConfig): string {
  const base = config.baseURL;
  if (!config.proxyUrl) return base;
  switch (config.proxyMode) {
    case 'reverse_proxy': {
      try {
        const proxy = new URL(config.proxyUrl);
        const target = new URL(base);
        target.protocol = proxy.protocol;
        target.host = proxy.host;
        if (proxy.pathname && proxy.pathname !== '/') {
          const basePath = proxy.pathname.replace(/\/$/, '');
          const provPath = target.pathname.replace(/^\//, '');
          target.pathname = `${basePath}/${provPath}`;
        }
        return target.toString().replace(/\/$/, '');
      } catch {
        return base;
      }
    }
    case 'custom':
      return config.proxyUrl.replace(/\/$/, '');
    default:
      return base;
  }
}

// buildContext puts the message context back into one attributes map, each field under the
// attribute name the client took it from, so the relay's client sees the attributes the app
// set and gives its providers the same context. Empty IDs are left out, as the Go provider does.
function buildContext(
  msg: TrackMessage | IdentifyMessage | GroupMessage | PageMessage,
): Record<string, unknown> {
  const ctx: Record<string, unknown> = {};
  if ('userId' in msg && msg.userId) ctx['user_id'] = msg.userId;
  if ('anonymousId' in msg && msg.anonymousId) ctx['anonymous_id'] = msg.anonymousId;
  const mc = msg.context ?? {};
  const attrs: Record<string, unknown> = {};
  const texts: [string, string | undefined][] = [
    ['user_agent', mc.userAgent],
    ['ip_address', mc.ipAddress],
    ['locale', mc.locale],
    ['timezone', mc.timezone],
  ];
  for (const [name, value] of texts) if (value) attrs[name] = value;
  const maps: [string, Record<string, unknown> | undefined][] = [
    ['library', mc.library],
    ['app', mc.app],
    ['device', mc.device],
    ['os', mc.os],
    ['network', mc.network],
    ['screen', mc.screen],
  ];
  for (const [name, value] of maps) {
    if (value && Object.keys(value).length > 0) attrs[name] = value;
  }
  if (mc.extra) Object.assign(attrs, mc.extra);
  if (Object.keys(attrs).length > 0) ctx['attributes'] = attrs;
  return ctx;
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

// Re-export ErrUnsupportedOperation for consumers that need it.
export { ErrUnsupportedOperation };
