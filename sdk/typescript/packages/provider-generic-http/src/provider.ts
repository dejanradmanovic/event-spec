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
import { DEFAULT_ENDPOINTS } from './config';
import type { GenericHttpConfig, Operation } from './config';
import { formEscape, HttpError, isRedirect, RateLimiter, redactUrl, Transport } from './http';
import { encode, mapMessage } from './mapper';
import type { QueuedMessage, WireEvent } from './mapper';
import { oauth2Source, TokenCache } from './tokens';

// The order a flush sends operations in when it holds several.
const OPERATIONS: Operation[] = ['track', 'identify', 'group', 'page', 'alias'];

const HEADER_NAME = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/;

// GenericHttpProvider sends analytics calls as JSON to configurable HTTP endpoints.
// Capabilities: track, identify, group, page and alias. Every call is queued and sent in
// batches, one request per operation.
export class GenericHttpProvider implements Provider {
  readonly #endpoints: Record<Operation, URL>;
  readonly #method: 'POST' | 'PUT';
  readonly #headers: Record<string, string>;
  readonly #apiKey: string | undefined;
  readonly #tokens: TokenCache | undefined;
  readonly #singleEvent: boolean;
  readonly #transport: Transport;
  readonly #rateLimiter: RateLimiter;
  readonly #queue: EventQueue<QueuedMessage>;
  readonly #description: string;

  // Throws when the configuration is invalid.
  constructor(config: GenericHttpConfig) {
    const fail = (msg: string): never => {
      throw new Error(`generic-http: ${msg}`);
    };
    const base = parseAbsolute('baseUrl', config.baseUrl, fail);
    const endpoints = {} as Record<Operation, URL>;
    for (const op of OPERATIONS) {
      endpoints[op] = resolveEndpoint(base, config.endpoints?.[op] || DEFAULT_ENDPOINTS[op], (m) =>
        fail(`endpoints.${op}: ${m}`),
      );
    }
    this.#endpoints = endpoints;

    const method = (config.method ?? 'POST').toUpperCase();
    if (method !== 'POST' && method !== 'PUT') {
      fail(`method: want POST or PUT, got "${config.method}"`);
    }
    this.#method = method as 'POST' | 'PUT';

    const sources = [config.apiKey, config.auth, config.tokenSource].filter(Boolean).length;
    if (sources > 1) fail('set only one of apiKey, auth and tokenSource');

    const headers: Record<string, string> = {};
    for (const [name, value] of Object.entries(config.headers ?? {})) {
      if (!HEADER_NAME.test(name)) fail(`headers: "${name}" is not a valid header name`);
      if (/[\r\n\0]/.test(value)) fail(`headers.${name}: the value contains a line break`);
      const lower = name.toLowerCase();
      if (lower === 'content-type') {
        fail("headers: Content-Type is always application/json and can't be set");
      }
      if (lower === 'authorization' && sources > 0) {
        fail("headers: Authorization can't be set together with apiKey, auth or tokenSource");
      }
      headers[name] = value;
    }
    this.#headers = headers;

    this.#transport = new Transport(config);
    this.#apiKey = config.apiKey || undefined;
    this.#singleEvent = config.singleEvent ?? false;
    this.#rateLimiter = new RateLimiter(
      config.rateLimitConfig?.requestsPerSecond,
      config.rateLimitConfig?.burstSize,
    );

    if (config.tokenSource) {
      this.#tokens = new TokenCache(config.tokenSource);
    } else if (config.auth) {
      const a = config.auth;
      const tokenUrl = parseAbsolute('auth.tokenUrl', a.tokenUrl, fail);
      const grant = a.grantType ?? 'client_credentials';
      if (grant !== 'client_credentials' && grant !== 'refresh_token') {
        fail(`auth.grantType: want client_credentials or refresh_token, got "${grant}"`);
      }
      const clientAuth = a.clientAuth ?? 'basic';
      if (clientAuth !== 'basic' && clientAuth !== 'post') {
        fail(`auth.clientAuth: want basic or post, got "${clientAuth}"`);
      }
      if (!a.clientId) fail('auth.clientId is required');
      if (grant === 'refresh_token' && !a.refreshToken) {
        fail('auth.refreshToken is required for the refresh_token grant');
      }
      this.#tokens = new TokenCache(oauth2Source(a, tokenUrl, this.#transport));
    }

    this.#description = describe(config);
    this.#queue = new EventQueue<QueuedMessage>((items) => this.#flushBatch(items), {
      batchSize: config.batchSize ?? 100,
      flushIntervalMs: config.flushIntervalMs ?? 10000,
      maxSize: config.maxQueueSize ?? 10000,
      overflowPolicy: config.overflowPolicy ?? 'drop_oldest',
    });
  }

  metadata(): ProviderMetadata {
    return {
      name: 'generic-http',
      version: '0.1.0',
      capabilities: { track: true, identify: true, group: true, page: true, alias: true },
    };
  }

  hooks(): Hook[] {
    return [];
  }

  async track(msg: TrackMessage): Promise<void> {
    this.#queue.enqueue({ op: 'track', msg });
  }

  async identify(msg: IdentifyMessage): Promise<void> {
    this.#queue.enqueue({ op: 'identify', msg });
  }

  async group(msg: GroupMessage): Promise<void> {
    this.#queue.enqueue({ op: 'group', msg });
  }

  async page(msg: PageMessage): Promise<void> {
    this.#queue.enqueue({ op: 'page', msg });
  }

  async alias(msg: AliasMessage): Promise<void> {
    this.#queue.enqueue({ op: 'alias', msg });
  }

  // flush sends everything queued and waits for it.
  async flush(): Promise<void> {
    await this.#queue.flushAll();
  }

  // shutdown sends everything queued and stops the flush timer.
  async shutdown(): Promise<void> {
    await this.#queue.shutdown();
  }

  // The provider's string forms describe its configuration with every secret redacted.
  toString(): string {
    return this.#description;
  }

  toJSON(): string {
    return this.#description;
  }

  [Symbol.for('nodejs.util.inspect.custom')](): string {
    return this.#description;
  }

  // flushBatch sends a batch's messages, one operation at a time: in one request per
  // operation, or one by one in single-event mode. Every request is attempted; a failure is
  // thrown, and several are thrown as one error naming each.
  async #flushBatch(items: QueuedMessage[]): Promise<void> {
    const errors: unknown[] = [];
    for (const op of OPERATIONS) {
      const events = items.filter((q) => q.op === op).map(mapMessage);
      if (events.length === 0) continue;
      const payloads: (WireEvent | { batch: WireEvent[] })[] = this.#singleEvent
        ? events
        : [{ batch: events }];
      for (const payload of payloads) {
        try {
          await this.#send(op, payload);
        } catch (err) {
          errors.push(err);
        }
      }
    }
    if (errors.length === 1) throw errors[0];
    if (errors.length > 1) {
      const reasons = errors.map((e) => (e instanceof Error ? e.message : String(e)));
      throw new Error(`generic-http: ${errors.length} requests failed: ${reasons.join('; ')}`);
    }
  }

  // #send makes one request to op's endpoint. With a token, a 401 refreshes the token and
  // sends the request once more.
  async #send(op: Operation, payload: unknown): Promise<void> {
    const body = encode(payload);
    const endpoint = this.#endpoints[op];
    const target = this.#transport.rewrite(endpoint);
    const label = `generic-http: ${op} to ${redactUrl(endpoint)}`;

    for (let attempt = 0; ; attempt++) {
      let token = '';
      if (this.#tokens) {
        try {
          token = await this.#tokens.get();
        } catch (err) {
          const reason = err instanceof Error ? err.message : String(err);
          throw new Error(`generic-http: ${op}: access token: ${reason}`);
        }
      }
      await this.#rateLimiter.wait();
      const headers: Record<string, string> = {
        ...this.#headers,
        'Content-Type': 'application/json',
      };
      if (token) headers.Authorization = `Bearer ${token}`;
      else if (this.#apiKey) headers.Authorization = this.#apiKey;

      const resp = await this.#transport.send(
        target,
        { method: this.#method, headers, body },
        label,
      );
      await resp.body?.cancel();

      if (resp.status === 401 && this.#tokens) {
        this.#tokens.invalidate(token);
        if (attempt === 0) continue;
      }
      if (resp.status >= 200 && resp.status < 300 && resp.type !== 'opaqueredirect') return;
      if (isRedirect(resp)) {
        throw new HttpError(
          `${label}: HTTP ${resp.status}: redirects are not followed`,
          resp.status,
        );
      }
      throw new HttpError(`${label}: HTTP ${resp.status}`, resp.status);
    }
  }
}

type Fail = (msg: string) => never;

// parseAbsolute parses an absolute http or https URL.
function parseAbsolute(field: string, raw: string | undefined, fail: Fail): URL {
  if (!raw || !raw.trim()) return fail(`${field} is required`);
  let u: URL;
  try {
    u = new URL(raw);
  } catch {
    return fail(`${field}: want an absolute http or https URL, got ${redactUrl(raw)}`);
  }
  if ((u.protocol !== 'http:' && u.protocol !== 'https:') || !u.host) {
    return fail(`${field}: want an absolute http or https URL, got ${redactUrl(raw)}`);
  }
  return u;
}

// resolveEndpoint returns an absolute endpoint as is, and joins a path to base, keeping
// base's path. A query in either is kept; the endpoint's values win.
function resolveEndpoint(base: URL, endpoint: string, fail: Fail): URL {
  if (/^https?:\/\//.test(endpoint)) return parseAbsolute('endpoint', endpoint, fail);
  if (/^[a-z][a-z0-9+.-]*:/i.test(endpoint) || endpoint.startsWith('//')) {
    return fail(
      `want a path such as /v1/track or an absolute http or https URL, got ${redactUrl(endpoint)}`,
    );
  }
  const [rawPath, ...rest] = endpoint.split('#')[0].split('?');
  const query = rest.join('?');
  const u = new URL(base.toString());
  u.hash = '';
  u.pathname = `${base.pathname.replace(/\/+$/, '')}/${rawPath.replace(/^\/+/, '')}`;
  if (query) {
    const merged = new Map<string, string[]>();
    for (const [k, v] of base.searchParams) merged.set(k, [...(merged.get(k) ?? []), v]);
    const own = new URLSearchParams(query);
    for (const k of new Set(own.keys())) merged.set(k, own.getAll(k));
    const keys = [...merged.keys()].sort();
    u.search = keys
      .flatMap((k) => (merged.get(k) ?? []).map((v) => `${formEscape(k)}=${formEscape(v)}`))
      .join('&');
  }
  return u;
}

// describe states the configuration with every secret redacted.
function describe(c: GenericHttpConfig): string {
  const parts = [`baseUrl: ${redactUrl(c.baseUrl)}`];
  for (const op of OPERATIONS) {
    const e = c.endpoints?.[op];
    if (e) parts.push(`endpoints.${op}: ${/^https?:/.test(e) ? redactUrl(e) : e.split('?')[0]}`);
  }
  if (c.method) parts.push(`method: ${c.method}`);
  if (c.headers && Object.keys(c.headers).length) {
    parts.push(`headers: [${Object.keys(c.headers).sort().join(' ')}] (values redacted)`);
  }
  if (c.singleEvent) parts.push('singleEvent: true');
  if (c.apiKey) parts.push('apiKey: [redacted]');
  if (c.auth) {
    parts.push(
      `auth: {tokenUrl: ${redactUrl(c.auth.tokenUrl)}, grantType: ${c.auth.grantType ?? 'client_credentials'}, ` +
        `clientId: ${c.auth.clientId}${c.auth.clientSecret ? ', clientSecret: [redacted]' : ''}` +
        `${c.auth.refreshToken ? ', refreshToken: [redacted]' : ''}}`,
    );
  }
  if (c.tokenSource) parts.push('tokenSource: set');
  return `GenericHttpProvider{${parts.join(', ')}}`;
}
