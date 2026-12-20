/// How a provider routes HTTP traffic, for example to bypass ad blockers.
public enum ProxyMode: String, Sendable {
  /// Send to the provider's own endpoint.
  case direct
  /// Keep the provider's path but send to the proxy's scheme, host and port, prefixed by the
  /// proxy's path when it has one.
  case reverseProxy = "reverse_proxy"
  /// Send to the proxy URL exactly as given.
  case custom
}

/// Retry and backoff for failed HTTP requests.
public struct RetryConfig: Sendable {
  /// Retries after the first attempt. Zero disables retrying.
  public var maxRetries: Int
  /// Seconds before the first retry.
  public var initialBackoff: Double
  /// Upper bound, in seconds, on the delay between attempts.
  public var maxBackoff: Double
  public var multiplier: Double
  /// Wait a random duration in [backoff / 2, backoff] instead of exactly `backoff`.
  public var jitter: Bool
  /// HTTP statuses that are retried. Any other status is returned to the provider as is.
  public var retryableStatusCodes: Set<Int>

  public init(
    maxRetries: Int = 3,
    initialBackoff: Double = 0.1,
    maxBackoff: Double = 30,
    multiplier: Double = 2,
    jitter: Bool = true,
    retryableStatusCodes: Set<Int> = [429, 500, 502, 503, 504]
  ) {
    self.maxRetries = maxRetries
    self.initialBackoff = initialBackoff
    self.maxBackoff = maxBackoff
    self.multiplier = multiplier
    self.jitter = jitter
    self.retryableStatusCodes = retryableStatusCodes
  }
}

/// A per-provider token bucket on outgoing requests.
public struct RateLimitConfig: Sendable {
  /// Sustained request rate. Zero or less disables rate limiting.
  public var requestsPerSecond: Double
  /// Maximum burst. `nil` means twice `requestsPerSecond`, as in the Go runtime.
  public var burstSize: Int?

  public init(requestsPerSecond: Double = 30, burstSize: Int? = nil) {
    self.requestsPerSecond = requestsPerSecond
    self.burstSize = burstSize
  }
}

/// Construction settings shared by every provider implementation. Provider-specific
/// configuration types compose this.
public struct ProviderConfig: Sendable {
  public var proxyURL: String?
  public var proxyMode: ProxyMode

  public var batchSize: Int
  /// Seconds between automatic flushes. Zero or less disables the timer.
  public var flushInterval: Double
  public var maxQueueSize: Int
  public var overflowPolicy: OverflowPolicy

  public var retry: RetryConfig
  public var rateLimit: RateLimitConfig

  /// Seconds before a single HTTP request times out.
  public var timeout: Double

  public init(
    proxyURL: String? = nil,
    proxyMode: ProxyMode = .direct,
    batchSize: Int = 100,
    flushInterval: Double = 10,
    maxQueueSize: Int = 10_000,
    overflowPolicy: OverflowPolicy = .dropOldest,
    retry: RetryConfig = RetryConfig(),
    rateLimit: RateLimitConfig = RateLimitConfig(),
    timeout: Double = 30
  ) {
    self.proxyURL = proxyURL
    self.proxyMode = proxyMode
    self.batchSize = batchSize
    self.flushInterval = flushInterval
    self.maxQueueSize = maxQueueSize
    self.overflowPolicy = overflowPolicy
    self.retry = retry
    self.rateLimit = rateLimit
    self.timeout = timeout
  }

  /// The queue settings this configuration implies.
  public var queueOptions: QueueOptions {
    QueueOptions(
      maxSize: maxQueueSize,
      batchSize: batchSize,
      flushInterval: flushInterval,
      overflowPolicy: overflowPolicy
    )
  }
}
