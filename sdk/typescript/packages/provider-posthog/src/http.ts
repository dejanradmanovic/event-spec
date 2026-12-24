import type { ProviderConfig } from '@dejanradmanovic/event-spec-api';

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

// Transport sends requests with retry and backoff, a timeout, the proxy settings, and no
// redirects: a redirect would send the project API key to whatever address the response
// names.
export class Transport {
  private readonly fetchImpl: typeof fetch | undefined;
  readonly maxRetries: number;
  readonly initialBackoffMs: number;
  readonly maxBackoffMs: number;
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
  rewrite(target: string): string {
    if (!this.proxyUrl) return target;
    switch (this.proxyMode) {
      case 'reverse_proxy': {
        const proxy = new URL(this.proxyUrl);
        const out = new URL(target);
        out.protocol = proxy.protocol;
        out.host = proxy.host;
        if (proxy.pathname && proxy.pathname !== '/') {
          out.pathname = `${proxy.pathname.replace(/\/+$/, '')}/${out.pathname.replace(/^\/+/, '')}`;
        }
        return out.toString();
      }
      case 'custom':
        return this.proxyUrl;
      default:
        return target;
    }
  }

  // send makes the request, retrying a network error or a status in retryable with the
  // same body. attemptHeaders adds the headers that change with each attempt, counted from
  // 1. It returns the final response, whatever its status. label names the request in
  // errors.
  async send(
    url: string,
    init: RequestInit & { headers: Record<string, string> },
    label: string,
    retryable: ReadonlySet<number>,
    attemptHeaders?: () => Record<string, string>,
  ): Promise<Response> {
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
          headers: { ...init.headers, ...attemptHeaders?.() },
          redirect: 'manual',
          signal: AbortSignal.timeout(this.timeoutMs),
        });
      } catch (err) {
        const cause = err instanceof Error ? err.name : 'Error';
        lastError = new Error(`${label}: request failed (${cause})`);
        continue;
      }
      if (!retryable.has(resp.status)) return resp;
      await resp.body?.cancel();
      lastError = new HttpError(
        `${label}: HTTP ${resp.status} after attempt ${attempt + 1}`,
        resp.status,
      );
    }
    throw lastError ?? new Error(`${label}: request failed`);
  }
}

// isRedirect reports a 3xx response, or the opaque response a browser returns for a
// redirect it didn't follow.
export function isRedirect(resp: Response): boolean {
  return resp.type === 'opaqueredirect' || (resp.status >= 300 && resp.status < 400);
}

export function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}
