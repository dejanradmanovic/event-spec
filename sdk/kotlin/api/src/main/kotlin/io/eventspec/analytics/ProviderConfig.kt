package io.eventspec.analytics

// ProxyMode controls how HTTP traffic is routed to the provider's API.
enum class ProxyMode {
  DIRECT, // no proxy (default)
  REVERSE_PROXY, // replace scheme+host with proxyUrl, keep provider path
  CUSTOM, // use proxyUrl as the complete replacement URL
}

// RetryConfig controls retry behaviour for failed HTTP requests.
data class RetryConfig(
    val maxRetries: Int = 3,
    val initialBackoffMs: Long = 100L,
    val maxBackoffMs: Long = 30_000L,
    val multiplier: Double = 2.0,
    val jitter: Boolean = true,
)

// RateLimitConfig enforces a per-provider request rate limit.
data class RateLimitConfig(
    // 0 = the provider's default: unlimited for Amplitude and event-spec, 30 for generic HTTP.
    val requestsPerSecond: Int = 0,
    // How many requests may go at once before the rate applies, for providers that limit with
    // a token bucket. 0 = twice requestsPerSecond.
    val burstSize: Int = 0,
)

// ProviderConfig holds construction settings common to all provider implementations.
// Compose this into provider-specific config data classes.
data class ProviderConfig(
    // Proxy — override the destination URL to bypass ad-blockers.
    val proxyUrl: String? = null,
    val proxyMode: ProxyMode = ProxyMode.DIRECT,

    // Batching & queue
    val batchSize: Int = 100,
    val flushIntervalMs: Long = 10_000,
    val maxQueueSize: Int = 10_000,
    val overflowPolicy: OverflowPolicy = OverflowPolicy.DROP_OLDEST,

    // Retry & backoff
    val retryConfig: RetryConfig = RetryConfig(),

    // Rate limiting
    val rateLimitConfig: RateLimitConfig = RateLimitConfig(),

    // Extra headers for every HTTP request the provider makes, retries included. It is called
    // for each request, in the coroutine that makes it, so it can read context-dependent values
    // such as the current trace context. The provider's own headers take precedence.
    val requestHeaders: (() -> Map<String, String>)? = null,
)
