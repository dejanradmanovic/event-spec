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
  EventStore,
  StoredEvent,
} from '@event-spec/api';
import type { EventSpecConfig } from './config';

export type { EventSpecConfig } from './config';

const VERSION = '1.0.0';

// These keep a request below what servers accept: event-spec Cloud takes 500 events and 1 MiB.
const MAX_REQUEST_EVENTS = 500;
const MAX_REQUEST_BYTES = 900_000;

const RETRYABLE_STATUSES = new Set([429, 500, 502, 503, 504]);

// Browsers allow 64 KiB for all requests that outlive their page.
const MAX_LEAVING_BYTES = 60_000;

// How long stored events wait at most for the next try, if nothing says that the network is back.
const MAX_WAIT_MS = 5 * 60_000;

// QueuedEvent is a call as it goes into a batch: its JSON, and how many bytes that is.
interface QueuedEvent extends StoredEvent {
  bytes: number;
}

const bytesOf = (text: string): number => new TextEncoder().encode(text).length;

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
//
// With an eventStore, events that can't be sent go there and are sent later.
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
  private readonly store: EventStore | undefined;
  // The rest is only used with a store.
  // Events on their way, by their ID. One that is taken out of here isn't stored if it fails.
  private readonly inFlight = new Map<string, QueuedEvent>();
  // Events in a request that outlives the page.
  private readonly leaving = new Set<QueuedEvent>();
  private failing = false; // the last request found no network, or no working server
  private sendingStored: Promise<Error | undefined> | undefined;
  private readonly retryMs: number;
  private waitMs: number;
  private retryTimer: ReturnType<typeof setTimeout> | undefined;
  private nextSendTime = 0;
  private lastQueued = 0;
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
    this.retryMs = config.flushIntervalMs || 10_000;
    this.waitMs = this.retryMs;
    this.store = config.eventStore;
    this.store?.connect({
      resume: () => this.resume(),
      leave: (online) => this.leave(online),
      discard: () => this.discard(),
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
    const err = await this.sendStored();
    if (err) throw err;
    await this.post('/v1/flush', JSON.stringify({ source: this.source }));
  }

  // shutdown does what flush does, then every later call throws.
  async shutdown(): Promise<void> {
    this.checkOpen();
    this.closed = true;
    clearTimeout(this.retryTimer);
    await this.queue.shutdown();
    const err = await this.sendStored();
    if (err) throw err;
    await this.post('/v1/flush', JSON.stringify({ source: this.source }));
  }

  private checkOpen(): void {
    if (this.closed) throw new Error('event-spec provider: already shut down');
  }

  private enqueue(event: Record<string, unknown>): void {
    this.checkOpen();
    const json = JSON.stringify(event);
    // Later than the one before it, as stored events are sent in this order.
    const time = (this.lastQueued = Math.max(Date.now(), this.lastQueued + 1));
    const id = (event['message_id'] as string | undefined) ?? `${time}-${Math.random()}`;
    this.queue.enqueue({ id, time, json, bytes: bytesOf(json) });
  }

  // sendBatch sends queued calls in as many requests as their size needs. One that fails
  // doesn't stop the ones after it; the first error is thrown at the end.
  private async sendBatch(events: QueuedEvent[]): Promise<void> {
    if (this.store) for (const event of events) this.inFlight.set(event.id, event);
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
    try {
      await this.post('/v1/batch', this.batchBody(events));
      this.settled(events);
    } catch (err) {
      const refused = err instanceof StatusError && (err.status === 400 || err.status === 413);
      if (!refused || events.length < 2) {
        if (canSucceedLater(err)) this.unsent(events);
        else this.settled(events);
        throw err;
      }
      const half = Math.floor(events.length / 2);
      await this.each([events.slice(0, half), events.slice(half)]);
    }
  }

  private batchBody(events: QueuedEvent[]): string {
    const items = events.map((event) => event.json).join(',');
    return `{"source":${JSON.stringify(this.source)},"events":[${items}]}`;
  }

  // settled is called with events that arrived, or that the server doesn't want.
  private settled(events: QueuedEvent[]): void {
    if (!this.store) return;
    for (const event of events) this.inFlight.delete(event.id);
    this.failing = false;
    this.waitMs = this.retryMs;
    this.store.remove(events);
    // The network works, so what is stored can go as well.
    if (!this.closed && !this.sendingStored) void this.sendStored();
  }

  // unsent is called with events that can be sent later.
  private unsent(events: QueuedEvent[]): void {
    if (!this.store) return;
    this.failing = true;
    this.store.add(events.filter((event) => this.inFlight.delete(event.id)));
    this.retryLater();
  }

  // sendStored sends the stored events, each at most once, until there is no network. It returns
  // the first error instead of throwing it.
  private sendStored(): Promise<Error | undefined> {
    const store = this.store;
    if (!store) return Promise.resolve(undefined);
    this.sendingStored ??= (async () => {
      let firstError: Error | undefined;
      const tried = new Set<string>();
      const send = async (): Promise<void> => {
        for (;;) {
          const batch: QueuedEvent[] = [];
          let size = 0;
          for (const event of store.list()) {
            if (tried.has(event.id) || this.inFlight.has(event.id)) continue;
            const bytes = bytesOf(event.json);
            if (batch.length > 0 && size + bytes > MAX_REQUEST_BYTES) break;
            batch.push({ ...event, bytes });
            size += bytes + 1;
            if (batch.length === MAX_REQUEST_EVENTS) break;
          }
          if (batch.length === 0) return;
          for (const event of batch) {
            tried.add(event.id);
            this.inFlight.set(event.id, event);
          }
          try {
            await this.sendEvents(batch);
          } catch (err) {
            firstError ??= err instanceof Error ? err : new Error(String(err));
            if (this.failing) return;
          }
        }
      };
      try {
        await store.exclusive(send);
        if (store.list().length > 0) this.retryLater();
      } catch (err) {
        firstError ??= err instanceof Error ? err : new Error(String(err));
      }
      this.sendingStored = undefined;
      return firstError;
    })();
    return this.sendingStored;
  }

  // retryLater sends the stored events after a while, which gets longer with each time.
  private retryLater(): void {
    if (this.closed || this.retryTimer !== undefined) return;
    this.retryTimer = setTimeout(() => {
      this.retryTimer = undefined;
      void this.sendStored();
    }, this.waitMs);
    this.waitMs = Math.min(this.waitMs * 2, MAX_WAIT_MS);
  }

  private resume(): void {
    if (this.closed) return;
    clearTimeout(this.retryTimer);
    this.retryTimer = undefined;
    this.waitMs = this.retryMs;
    void this.sendStored();
  }

  private leave(online: boolean): void {
    const store = this.store;
    if (!store || this.closed) return;
    const now: QueuedEvent[] = [];
    const rest: QueuedEvent[] = [];
    let size = bytesOf(this.batchBody([]));
    // Without a network it's better to store them all. If they can't be stored, trying is all
    // there is.
    const trySending = !store.lasting || (online && !this.failing);
    for (const event of this.queue.drain()) {
      if (trySending && now.length < MAX_REQUEST_EVENTS && size + event.bytes < MAX_LEAVING_BYTES) {
        now.push(event);
        size += event.bytes + 1;
      } else {
        rest.push(event);
      }
    }
    // The browser can cut off a request that is on its way.
    if (store.lasting) store.add([...this.inFlight.values()]);
    if (rest.length > 0) {
      store.add(rest);
      this.retryLater();
    }
    // These aren't stored: nobody would be there to see that they arrived, and the next visit
    // would send them all again.
    if (now.length > 0) void this.sendLeaving(now);
  }

  // sendLeaving sends events in a request that the browser finishes when the page is gone. If the
  // page is still there after all, a failure is handled as any other.
  private async sendLeaving(events: QueuedEvent[]): Promise<void> {
    for (const event of events) this.leaving.add(event);
    let failure: unknown;
    try {
      await this.request('/v1/batch', this.batchBody(events), true);
    } catch (err) {
      failure = err;
    }
    // Without those that were discarded meanwhile.
    const left = events.filter((event) => this.leaving.delete(event));
    if (failure === undefined) {
      this.settled(left);
    } else if (left.length > 0) {
      for (const event of left) this.inFlight.set(event.id, event);
      if (canSucceedLater(failure)) this.unsent(left);
      else await this.sendEvents(left).catch(() => {});
    }
  }

  private discard(): void {
    this.queue.drain();
    this.inFlight.clear();
    this.leaving.clear();
    clearTimeout(this.retryTimer);
    this.retryTimer = undefined;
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
        await this.request(path, body);
        return;
      } catch (err) {
        lastError = err instanceof Error ? err : new Error(String(err));
        if (!canSucceedLater(err)) break;
        if (attempt === this.maxRetries) break;
      }
    }
    throw lastError ?? new Error(`event-spec provider: request to ${path} failed`);
  }

  // request makes one request. With keepalive, the browser finishes it when the page is gone.
  private async request(path: string, body: string, keepalive?: true): Promise<void> {
    const resp = await (this.fetchImpl ?? fetch)(this.baseURL + path, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Accept: 'application/json',
        Authorization: `Bearer ${this.apiKey}`,
      },
      body,
      ...(keepalive && { keepalive }),
    });
    if (!resp.ok) {
      throw new StatusError(resp.status, path);
    }
  }
}

// canSucceedLater is true for network errors and for answers that are worth another try.
function canSucceedLater(err: unknown): boolean {
  return !(err instanceof StatusError) || RETRYABLE_STATUSES.has(err.status);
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
