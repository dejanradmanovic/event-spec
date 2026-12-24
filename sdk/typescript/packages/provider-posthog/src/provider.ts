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
import { DEFAULT_GROUP_TYPE, US_HOST } from './config';
import type { PostHogApi, PostHogConfig } from './config';
import { HttpError, isRedirect, RateLimiter, sleep, Transport } from './http';
import { checkMessage, encode, mapMessage, timestamp } from './mapper';
import type { PostHogEvent, QueuedMessage } from './mapper';
import { randomUuid } from './uuid';

const VERSION = '0.1.0';
const SDK_INFO = `event-spec-typescript/${VERSION}`;
const CAPTURE_V1_PATH = '/i/v1/analytics/events';
const BATCH_PATH = '/batch/';

// PostHog's capture v1 statuses worth another attempt; the legacy batch API retries the
// usual ones.
const CAPTURE_V1_RETRYABLE = new Set([404, 408, 429, 500, 502, 503, 504]);
const BATCH_RETRYABLE = new Set([429, 500, 502, 503, 504]);

// PostHogProvider sends analytics calls to PostHog.
// Capabilities: track, identify, group, page and alias. Every call is queued and sent in
// batches of up to batchSize events, in the order the calls were made.
export class PostHogProvider implements Provider {
  readonly #apiKey: string;
  readonly #endpoint: string;
  readonly #host: string;
  readonly #api: PostHogApi;
  readonly #groupType: string;
  readonly #batchSize: number;
  readonly #retryable: ReadonlySet<number>;
  readonly #transport: Transport;
  readonly #rateLimiter: RateLimiter;
  readonly #queue: EventQueue<QueuedMessage>;
  readonly #description: string;
  // now is the clock for created_at and PostHog-Request-Timestamp.
  now: () => Date = () => new Date();

  // Throws when the configuration is invalid.
  constructor(config: PostHogConfig) {
    const fail = (msg: string): never => {
      throw new Error(`posthog: ${msg}`);
    };
    if (!config.apiKey) fail('apiKey is required: the PostHog project API key');
    this.#apiKey = config.apiKey;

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
      fail("host: credentials don't go in the host; set apiKey to the project API key");
    }
    if (url.search) fail('host: want a URL without a query');
    this.#host = `${url.protocol}//${url.host}${url.pathname}`.replace(/\/+$/, '');

    const api = config.api ?? 'capture_v1';
    if (api !== 'capture_v1' && api !== 'batch') {
      fail(`api: want capture_v1 or batch, got "${config.api}"`);
    }
    this.#api = api;
    this.#endpoint = this.#host + (api === 'batch' ? BATCH_PATH : CAPTURE_V1_PATH);
    this.#retryable = api === 'batch' ? BATCH_RETRYABLE : CAPTURE_V1_RETRYABLE;

    this.#groupType = (config.groupType ?? '').trim() || DEFAULT_GROUP_TYPE;
    this.#batchSize = config.batchSize && config.batchSize > 0 ? config.batchSize : 100;
    this.#transport = new Transport(config);
    this.#rateLimiter = new RateLimiter(
      config.rateLimitConfig?.requestsPerSecond,
      config.rateLimitConfig?.burstSize,
    );
    this.#description = describe(config);
    this.#queue = new EventQueue<QueuedMessage>((items) => this.#flushBatch(items), {
      batchSize: this.#batchSize,
      flushIntervalMs: config.flushIntervalMs ?? 10000,
      maxSize: config.maxQueueSize ?? 10000,
      overflowPolicy: config.overflowPolicy ?? 'drop_oldest',
    });
  }

  metadata(): ProviderMetadata {
    return {
      name: 'posthog',
      version: VERSION,
      capabilities: { track: true, identify: true, group: true, page: true, alias: true },
    };
  }

  hooks(): Hook[] {
    return [];
  }

  // track queues a track call as a PostHog event of the same name.
  async track(msg: TrackMessage): Promise<void> {
    this.#enqueue({ op: 'track', msg });
  }

  // identify queues a $identify event that sets the person's properties.
  async identify(msg: IdentifyMessage): Promise<void> {
    this.#enqueue({ op: 'identify', msg });
  }

  // group queues a $groupidentify event for the configured group type.
  async group(msg: GroupMessage): Promise<void> {
    this.#enqueue({ op: 'group', msg });
  }

  // page queues a $pageview event.
  async page(msg: PageMessage): Promise<void> {
    this.#enqueue({ op: 'page', msg });
  }

  // alias queues a $create_alias event, which attaches previousId to userId.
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

  // The provider's string forms describe its configuration with the API key redacted.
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
    if (reason) throw new Error(`posthog: ${reason}`);
    this.#queue.enqueue(q);
  }

  // flushBatch sends the queued calls in order, in requests of up to batchSize events.
  // Every request is attempted; a failure is thrown, and several are thrown as one error
  // naming each.
  async #flushBatch(items: QueuedMessage[]): Promise<void> {
    const events = items.map((q) => mapMessage(q, this.#groupType));
    const errors: unknown[] = [];
    for (let start = 0; start < events.length; start += this.#batchSize) {
      const chunk = events.slice(start, start + this.#batchSize);
      try {
        if (this.#api === 'batch') await this.#sendBatch(chunk);
        else await this.#sendCaptureV1(chunk);
      } catch (err) {
        errors.push(err);
      }
    }
    if (errors.length === 1) throw errors[0];
    if (errors.length > 1) {
      const reasons = errors.map((e) => (e instanceof Error ? e.message : String(e)));
      throw new Error(`posthog: ${errors.length} requests failed: ${reasons.join('; ')}`);
    }
  }

  // #sendBatch sends events to the legacy /batch/ endpoint.
  async #sendBatch(events: PostHogEvent[]): Promise<void> {
    const resp = await this.#post(encode({ api_key: this.#apiKey, batch: events }), {});
    await resp.body?.cancel();
    if (resp.status < 200 || resp.status > 299 || resp.type === 'opaqueredirect') {
      throw this.#statusError(resp);
    }
  }

  // #sendCaptureV1 sends events to capture v1, then sends again the events PostHog asks to
  // be retried, with the same request ID, and reports the ones it drops.
  async #sendCaptureV1(events: PostHogEvent[]): Promise<void> {
    const requestId = randomUuid();
    let attempt = 0;
    const attemptHeaders = () => ({
      'PostHog-Attempt': String(++attempt),
      'PostHog-Request-Timestamp': timestamp(this.now()),
    });
    let backoff = this.#transport.initialBackoffMs;
    const errors: Error[] = [];
    const joined = (extra?: Error): Error => {
      const all = extra ? [...errors, extra] : errors;
      return all.length === 1 ? all[0] : new Error(all.map((e) => e.message).join('; '));
    };

    for (let round = 0; ; round++) {
      const body = encode({ created_at: timestamp(this.now()), batch: events });
      let resp: Response;
      try {
        resp = await this.#post(
          body,
          {
            Authorization: `Bearer ${this.#apiKey}`,
            'PostHog-Sdk-Info': SDK_INFO,
            'PostHog-Request-Id': requestId,
          },
          attemptHeaders,
        );
      } catch (err) {
        throw joined(err instanceof Error ? err : new Error(String(err)));
      }
      if (resp.status < 200 || resp.status > 299 || resp.type === 'opaqueredirect') {
        await resp.body?.cancel();
        throw joined(this.#statusError(resp));
      }
      const { retry, dropped } = this.#readResults(await resp.text(), events);
      if (dropped) errors.push(dropped);
      if (retry.length === 0) {
        if (errors.length) throw joined();
        return;
      }
      if (round >= this.#transport.maxRetries) {
        throw joined(
          new Error(
            `posthog: ${retry.length} events were still not stored after ${round + 1} attempts`,
          ),
        );
      }
      await sleep(backoff);
      backoff = Math.min(backoff * 2, this.#transport.maxBackoffMs);
      events = retry;
    }
  }

  // #readResults reads capture v1's per-event results: the events to send again, and an
  // error describing the ones PostHog dropped.
  #readResults(body: string, events: PostHogEvent[]): { retry: PostHogEvent[]; dropped?: Error } {
    let results: Record<string, { result?: string; details?: string }> | undefined;
    try {
      const parsed = JSON.parse(body) as { results?: unknown };
      if (parsed && typeof parsed.results === 'object' && parsed.results !== null) {
        results = parsed.results as typeof results;
      }
    } catch {
      results = undefined;
    }
    if (!results) {
      throw new Error(
        `posthog: capture to ${this.#host}: the response has no per-event results; ` +
          'check that host is a PostHog ingestion host',
      );
    }
    const retry: PostHogEvent[] = [];
    let dropped = 0;
    const reasons = new Set<string>();
    for (const ev of events) {
      const r = results[ev.uuid];
      if (!r) continue;
      if (r.result === 'retry') retry.push(ev);
      else if (r.result === 'drop') {
        dropped++;
        if (r.details) reasons.add(r.details);
      }
    }
    if (!dropped) return { retry };
    const list = [...reasons].sort();
    return {
      retry,
      dropped: new Error(
        `posthog: PostHog dropped ${dropped} of ${events.length} events` +
          (list.length ? `: ${list.join(', ')}` : ''),
      ),
    };
  }

  // #post sends body to the capture endpoint, with the transport's retries, and returns the
  // final response.
  async #post(
    body: string,
    headers: Record<string, string>,
    attemptHeaders?: () => Record<string, string>,
  ): Promise<Response> {
    await this.#rateLimiter.wait();
    return this.#transport.send(
      this.#transport.rewrite(this.#endpoint),
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'User-Agent': SDK_INFO, ...headers },
        body,
      },
      `posthog: capture to ${this.#host}`,
      this.#retryable,
      attemptHeaders,
    );
  }

  #statusError(resp: Response): HttpError {
    const s = resp.status;
    let reason = '';
    if (isRedirect(resp)) reason = ': redirects are not followed';
    else if (s === 401) reason = ': PostHog rejected the project API key';
    else if (s === 402) reason = ': the PostHog project is over its billing quota';
    else if (s === 413) reason = ': the request is too large; lower batchSize';
    return new HttpError(`posthog: capture to ${this.#host}: HTTP ${s}${reason}`, s);
  }
}

// describe states the configuration with the API key and the proxy URL redacted.
function describe(c: PostHogConfig): string {
  const parts: string[] = [];
  if (c.host) parts.push(`host: ${c.host.includes('@') ? '[redacted]' : c.host}`);
  if (c.api) parts.push(`api: ${c.api}`);
  if (c.groupType) parts.push(`groupType: ${c.groupType}`);
  if (c.apiKey) parts.push('apiKey: [redacted]');
  if (c.proxyUrl) parts.push(`proxyUrl: [redacted], proxyMode: ${c.proxyMode ?? 'direct'}`);
  return `PostHogProvider{${parts.join(', ')}}`;
}
