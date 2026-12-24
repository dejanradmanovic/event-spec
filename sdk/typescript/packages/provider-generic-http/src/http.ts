import type { ProviderConfig } from '@dejanradmanovic/event-spec-api';

const RETRYABLE = new Set([429, 500, 502, 503, 504]);

// HttpError is a response with a status the provider doesn't treat as success.
export class HttpError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
    this.name = 'HttpError';
  }
}

// RateLimiter is a token bucket: up to burst requests at once, then rate per second.
export class RateLimiter {
  private tokens: number;
  private last = Date.now();
  private readonly rate: number;
  private readonly burst: number;

  constructor(requestsPerSecond = 30, burstSize?: number) {
    this.rate = requestsPerSecond > 0 ? requestsPerSecond : 30;
    this.burst = burstSize && burstSize > 0 ? burstSize : this.rate * 2;
    this.tokens = this.burst;
  }

  async wait(): Promise<void> {
    for (;;) {
      const now = Date.now();
      this.tokens = Math.min(this.burst, this.tokens + ((now - this.last) / 1000) * this.rate);
      this.last = now;
      if (this.tokens >= 1) {
        this.tokens -= 1;
        return;
      }
      await sleep(((1 - this.tokens) / this.rate) * 1000);
    }
  }
}

// Transport sends requests with retry and backoff on 429 and 5xx, a timeout, the proxy
// settings, and no redirects: a redirect would send the request's headers, credentials
// included, to whatever address the response names.
export class Transport {
  private readonly fetchImpl: typeof fetch | undefined;
  private readonly maxRetries: number;
  private readonly initialBackoffMs: number;
  private readonly maxBackoffMs: number;
  private readonly multiplier: number;
  private readonly jitter: boolean;
  private readonly timeoutMs: number;
  private readonly proxyUrl: string | undefined;
  private readonly proxyMode: ProviderConfig['proxyMode'];

  constructor(config: ProviderConfig & { timeoutMs?: number }) {
    const retry = config.retryConfig ?? {};
    this.fetchImpl = config.fetch;
    this.maxRetries = retry.maxRetries ?? 3;
    this.initialBackoffMs = retry.initialBackoffMs ?? 100;
    this.maxBackoffMs = retry.maxBackoffMs ?? 30_000;
    this.multiplier = retry.multiplier ?? 2.0;
    this.jitter = retry.jitter ?? true;
    this.timeoutMs = config.timeoutMs ?? 30_000;
    this.proxyUrl = config.proxyUrl;
    this.proxyMode = config.proxyMode;
  }

  // rewrite applies the proxy mode to a request URL.
  rewrite(target: URL): string {
    if (!this.proxyUrl) return target.toString();
    switch (this.proxyMode) {
      case 'reverse_proxy': {
        const proxy = new URL(this.proxyUrl);
        const out = new URL(target.toString());
        out.protocol = proxy.protocol;
        out.host = proxy.host;
        if (proxy.pathname && proxy.pathname !== '/') {
          out.pathname = `${proxy.pathname.replace(/\/+$/, '')}/${target.pathname.replace(/^\/+/, '')}`;
        }
        return out.toString();
      }
      case 'custom':
        return this.proxyUrl;
      default:
        return target.toString();
    }
  }

  // send makes the request, retrying a network error, 429 or 5xx with the same body. It
  // returns the final response, whatever its status. label names the request in errors.
  async send(url: string, init: RequestInit, label: string): Promise<Response> {
    ({ url, init } = moveCredentials(url, init));
    let backoff = this.initialBackoffMs;
    let lastError: Error | undefined;
    for (let attempt = 0; attempt <= this.maxRetries; attempt++) {
      if (attempt > 0) {
        await sleep(this.jitter ? backoff * (0.5 + Math.random() * 0.5) : backoff);
        backoff = Math.min(backoff * this.multiplier, this.maxBackoffMs);
      }
      let resp: Response;
      try {
        resp = await (this.fetchImpl ?? fetch)(url, {
          ...init,
          redirect: 'manual',
          signal: AbortSignal.timeout(this.timeoutMs),
        });
      } catch (err) {
        // The fetch error can quote the URL, which may carry credentials: keep only its kind.
        const cause = err instanceof Error ? err.name : 'Error';
        lastError = new Error(`${label}: request failed (${cause})`);
        continue;
      }
      if (!RETRYABLE.has(resp.status)) return resp;
      await resp.body?.cancel();
      lastError = new HttpError(
        `${label}: HTTP ${resp.status} after attempt ${attempt + 1}`,
        resp.status,
      );
    }
    throw lastError ?? new Error(`${label}: request failed`);
  }
}

// moveCredentials takes user:password out of a URL, which fetch refuses, and sends them as
// HTTP Basic credentials unless the request already has an Authorization header.
function moveCredentials(url: string, init: RequestInit): { url: string; init: RequestInit } {
  const u = new URL(url);
  if (!u.username && !u.password) return { url, init };
  const user = decodeURIComponent(u.username);
  const pass = decodeURIComponent(u.password);
  u.username = '';
  u.password = '';
  const headers = { ...(init.headers as Record<string, string> | undefined) };
  if (!Object.keys(headers).some((k) => k.toLowerCase() === 'authorization')) {
    headers.Authorization = 'Basic ' + btoa(unescape(encodeURIComponent(`${user}:${pass}`)));
  }
  return { url: u.toString(), init: { ...init, headers } };
}

// isRedirect reports a 3xx response, or the opaque response a browser returns for a
// redirect it didn't follow.
export function isRedirect(resp: Response): boolean {
  return resp.type === 'opaqueredirect' || (resp.status >= 300 && resp.status < 400);
}

// redactUrl keeps a URL's scheme, host and path, and hides its credentials and query
// values, which can hold secrets.
export function redactUrl(raw: string | URL): string {
  let u: URL;
  try {
    u = new URL(raw.toString());
  } catch {
    return '[unparseable URL]';
  }
  if (u.username || u.password) {
    u.username = 'redacted';
    u.password = '';
  }
  const keys = [...new Set(u.searchParams.keys())];
  u.search = keys.length ? '?' + keys.map((k) => `${formEscape(k)}=redacted`).join('&') : '';
  u.hash = '';
  return u.toString();
}

// formEscape encodes s for application/x-www-form-urlencoded as Go's url.QueryEscape does:
// every byte but letters, digits and -_.~ is escaped, and a space is '+'.
export function formEscape(s: string): string {
  return encodeURIComponent(s)
    .replace(/[!'()*]/g, (c) => '%' + c.charCodeAt(0).toString(16).toUpperCase())
    .replace(/%20/g, '+');
}

// formEncode encodes values with the keys sorted, as Go's url.Values.Encode does.
export function formEncode(values: Record<string, string>): string {
  return Object.keys(values)
    .sort()
    .map((k) => `${formEscape(k)}=${formEscape(values[k])}`)
    .join('&');
}

export function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}
