import EventSpecAnalytics
import Foundation

/// What the shared HTTP pieces report. Each provider translates these into its own public error
/// type, so none of this module's types leak into a provider's API. None carries a credential.
package enum HTTPDeliveryError: Error, Equatable {
  /// The endpoint or proxy URL could not be parsed.
  case invalidURL(String)
  /// The server answered with a status the provider does not accept, after any retries.
  case unexpectedStatus(Int)
  /// The request could not be completed, after any retries.
  case requestFailed(String)
  /// A value has no JSON representation, such as `NaN` or an arbitrary object.
  case unencodableValue(path: String, type: String)
}

/// POSTs a body with retries, jittered exponential backoff and a token-bucket rate limit, as the
/// Go runtime's `provider.Transport` does.
package struct HTTPSender: Sendable {
  private let headers: [String: String]
  private let transport: any HTTPTransport
  private let retry: RetryConfig
  private let limiter: RateLimiter?
  private let isSuccess: @Sendable (Int) -> Bool

  /// `headers` are added to `Content-Type` and `Accept`, both `application/json`. `isSuccess`
  /// decides which non-retryable statuses count as delivered.
  package init(
    headers: [String: String] = [:],
    transport: any HTTPTransport,
    retry: RetryConfig,
    rateLimit: RateLimitConfig,
    isSuccess: @escaping @Sendable (Int) -> Bool
  ) {
    self.headers = ["Content-Type": "application/json", "Accept": "application/json"]
      .merging(headers) { _, new in new }
    self.transport = transport
    self.retry = retry
    self.limiter = RateLimiter(rateLimit)
    self.isSuccess = isSuccess
  }

  /// Throws `HTTPDeliveryError`, or `CancellationError` when the calling task is cancelled.
  package func post(_ body: Data, to url: URL) async throws {
    let response = try await send(HTTPRequest(url: url, headers: headers, body: body))
    guard isSuccess(response.statusCode) else {
      throw HTTPDeliveryError.unexpectedStatus(response.statusCode)
    }
  }

  /// Sends `request` as it is, without this sender's headers, retrying network errors and
  /// retryable statuses with the same request. Returns the first response with any other status,
  /// whatever it is, and throws `HTTPDeliveryError` when the retries run out.
  ///
  /// `attemptHeaders`, when set, is called before each attempt and its headers are added to that
  /// attempt only, for headers that change from one attempt to the next.
  package func send(
    _ request: HTTPRequest, attemptHeaders: (@Sendable () -> [String: String])? = nil
  ) async throws -> HTTPResponse {
    var backoff = min(retry.initialBackoff, retry.maxBackoff)
    var lastError = HTTPDeliveryError.requestFailed("no attempt made")
    for attempt in 0...max(0, retry.maxRetries) {
      if attempt > 0 {
        try await Task.sleep(nanoseconds: nanoseconds(jittered(backoff)))
        backoff = min(backoff * retry.multiplier, retry.maxBackoff)
      }
      // Every attempt takes a token, retries included, so retrying a 429 cannot exceed the rate.
      try await limiter?.acquire()
      var attemptRequest = request
      if let attemptHeaders {
        attemptRequest.headers.merge(attemptHeaders()) { _, new in new }
      }
      let response: HTTPResponse
      do {
        response = try await transport.send(attemptRequest)
      } catch {
        try Task.checkCancellation()
        lastError = .requestFailed(String(describing: error))
        continue
      }
      if retry.retryableStatusCodes.contains(response.statusCode) {
        lastError = .unexpectedStatus(response.statusCode)
        continue
      }
      return response
    }
    throw lastError
  }

  /// Matches Go's `jitteredBackoff`: a uniform draw from [backoff / 2, backoff].
  private func jittered(_ backoff: Double) -> Double {
    guard retry.jitter, backoff > 0 else { return backoff }
    return backoff / 2 + Double.random(in: 0...(backoff / 2))
  }
}

/// A token bucket matching the Go runtime's `provider.RateLimiter`: `requestsPerSecond` tokens a
/// second, a capacity of `burstSize`, starting full.
package actor RateLimiter {
  private let rate: Double
  private let burst: Double
  private var tokens: Double
  private var last: Double

  /// Nil when `requestsPerSecond` is 0 or less (or not finite): no limit.
  package init?(_ config: RateLimitConfig) {
    guard config.requestsPerSecond > 0, config.requestsPerSecond.isFinite else { return nil }
    rate = config.requestsPerSecond
    // Kept in Double: converting `rps * 2` to Int would trap for a very large rate.
    burst = max(1, config.burstSize.map(Double.init) ?? (config.requestsPerSecond * 2).rounded(.up))
    tokens = burst
    last = ProcessInfo.processInfo.systemUptime
  }

  package func acquire() async throws {
    while true {
      let now = ProcessInfo.processInfo.systemUptime
      tokens = min(burst, tokens + (now - last) * rate)
      last = now
      if tokens >= 1 {
        tokens -= 1
        return
      }
      let wait = (1 - tokens) / rate
      try await Task.sleep(nanoseconds: nanoseconds(wait))
    }
  }
}

/// Seconds to a sleep duration, clamped: a tiny rate gives a wait too long for `UInt64`
/// nanoseconds, and converting that unchecked would trap.
package func nanoseconds(_ seconds: Double) -> UInt64 {
  let scaled = seconds * 1_000_000_000
  guard scaled > 0 else { return 0 }  // also NaN
  return scaled < Double(UInt64.max) ? UInt64(scaled) : UInt64.max  // +infinity included
}

/// The URL requests go to, after applying the proxy settings. Mirrors the Go runtime's
/// `Transport.RewriteURL`.
package func resolveURL(endpoint: String, config: ProviderConfig) throws -> URL {
  guard let target = URLComponents(string: endpoint), target.scheme != nil, target.host != nil
  else { throw HTTPDeliveryError.invalidURL(endpoint) }

  guard let proxyURL = config.proxyURL, !proxyURL.isEmpty, config.proxyMode != .direct else {
    return try url(target, endpoint)
  }
  guard let proxy = URLComponents(string: proxyURL), proxy.scheme != nil, proxy.host != nil
  else { throw HTTPDeliveryError.invalidURL(proxyURL) }

  switch config.proxyMode {
  case .direct:
    return try url(target, endpoint)
  case .custom:
    return try url(proxy, proxyURL)
  case .reverseProxy:
    var rewritten = target
    rewritten.scheme = proxy.scheme
    rewritten.host = proxy.host
    rewritten.port = proxy.port
    if !proxy.path.isEmpty, proxy.path != "/" {
      let basePath = proxy.path.hasSuffix("/") ? String(proxy.path.dropLast()) : proxy.path
      let providerPath = target.path.drop(while: { $0 == "/" })
      rewritten.path = basePath + "/" + providerPath
    }
    return try url(rewritten, proxyURL)
  }
}

private func url(_ components: URLComponents, _ original: String) throws -> URL {
  guard let url = components.url else { throw HTTPDeliveryError.invalidURL(original) }
  return url
}
