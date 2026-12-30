import { ErrUnsupportedOperation } from '@event-spec/api';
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

// EventSpecProvider is a thin-client Provider that forwards every analytics call
// to an event-spec runtime ingestion server over HTTP.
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
    await this.post('/v1/track', {
      source: this.source,
      message_id: msg.messageId || undefined,
      event_name: msg.eventName,
      properties: msg.properties,
      context: buildContext(msg),
      timestamp: msg.timestamp.toISOString(),
    });
  }

  async identify(msg: IdentifyMessage): Promise<void> {
    await this.post('/v1/identify', {
      source: this.source,
      message_id: msg.messageId || undefined,
      user_id: msg.userId,
      traits: msg.traits,
      context: buildContext(msg),
      timestamp: msg.timestamp.toISOString(),
    });
  }

  async group(msg: GroupMessage): Promise<void> {
    await this.post('/v1/group', {
      source: this.source,
      message_id: msg.messageId || undefined,
      group_id: msg.groupId,
      traits: msg.traits,
      context: buildContext(msg),
      timestamp: msg.timestamp.toISOString(),
    });
  }

  async page(msg: PageMessage): Promise<void> {
    await this.post('/v1/page', {
      source: this.source,
      message_id: msg.messageId || undefined,
      name: msg.name,
      properties: msg.properties,
      context: buildContext(msg),
      timestamp: msg.timestamp.toISOString(),
    });
  }

  async alias(msg: AliasMessage): Promise<void> {
    await this.post('/v1/alias', {
      source: this.source,
      message_id: msg.messageId || undefined,
      user_id: msg.userId,
      previous_id: msg.previousId,
      timestamp: msg.timestamp.toISOString(),
    });
  }

  async flush(): Promise<void> {
    if (this.closed) throw new Error('event-spec provider: already shut down');
    await this.post('/v1/flush', { source: this.source });
  }

  async shutdown(): Promise<void> {
    if (this.closed) throw new Error('event-spec provider: already shut down');
    await this.post('/v1/flush', { source: this.source });
    this.closed = true;
  }

  private async post(path: string, body: unknown): Promise<void> {
    if (this.closed) throw new Error('event-spec provider: already shut down');

    // Rate limiting: reserve a send slot and delay until it opens.
    if (this.rateLimitIntervalMs > 0) {
      const now = Date.now();
      const waitUntil = Math.max(now, this.nextSendTime);
      this.nextSendTime = waitUntil + this.rateLimitIntervalMs;
      if (waitUntil > now) {
        await sleep(waitUntil - now);
      }
    }

    const serialized = JSON.stringify(body);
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
          body: serialized,
        });
        if (!resp.ok) {
          throw new Error(`event-spec provider: unexpected status ${resp.status} from ${path}`);
        }
        return;
      } catch (err) {
        lastError = err instanceof Error ? err : new Error(String(err));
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
