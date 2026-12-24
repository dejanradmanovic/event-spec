import type { OverflowPolicy } from './queue';

export type ProxyMode = 'direct' | 'reverse_proxy' | 'custom';

export interface RetryConfig {
  maxRetries?: number;
  initialBackoffMs?: number;
  maxBackoffMs?: number;
  multiplier?: number;
  jitter?: boolean;
}

export interface RateLimitConfig {
  requestsPerSecond?: number;
  // burstSize is how many requests may go at once before the rate applies, for providers
  // that limit with a token bucket. Defaults to twice requestsPerSecond.
  burstSize?: number;
}

// ProviderConfig holds construction settings common to all provider implementations.
// Providers extend this interface with their own required fields (e.g. apiKey, endpoint).
export interface ProviderConfig {
  // Proxy — override the destination URL to bypass ad-blockers.
  proxyUrl?: string;
  proxyMode?: ProxyMode;

  // Batching & queue
  batchSize?: number;
  flushIntervalMs?: number;
  maxQueueSize?: number;
  overflowPolicy?: OverflowPolicy;

  // Retry & backoff
  retryConfig?: RetryConfig;

  // Rate limiting
  rateLimitConfig?: RateLimitConfig;

  // fetch replaces the global fetch for the provider's HTTP requests, for example with one
  // that adds trace-context headers (the OpenTelemetry hook's traceContextFetch) or routes
  // through a custom agent. Each retry attempt is a separate call. Defaults to the global
  // fetch, looked up when each request is made.
  fetch?: typeof fetch;
}
