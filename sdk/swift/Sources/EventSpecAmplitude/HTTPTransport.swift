import EventSpecAnalytics
import Foundation

#if canImport(FoundationNetworking)
  import FoundationNetworking
#endif

public struct HTTPRequest: Sendable {
  public var url: URL
  public var method: String
  public var headers: [String: String]
  public var body: Data

  public init(url: URL, method: String = "POST", headers: [String: String] = [:], body: Data) {
    self.url = url
    self.method = method
    self.headers = headers
    self.body = body
  }
}

public struct HTTPResponse: Sendable {
  public var statusCode: Int

  public init(statusCode: Int) {
    self.statusCode = statusCode
  }
}

/// Sends one HTTP request. `AmplitudeProvider` adds retries and rate limiting around it.
/// Inject your own to use a different HTTP stack, or a fake in tests.
public protocol HTTPTransport: Sendable {
  func send(_ request: HTTPRequest) async throws -> HTTPResponse
}

/// `HTTPTransport` on `URLSession`. Uses the completion-handler API so it works back to the
/// package's oldest supported platforms, and cancels the request when the calling task is
/// cancelled.
public struct URLSessionTransport: HTTPTransport {
  private let session: URLSession

  public init(timeout: Double = 30) {
    let configuration = URLSessionConfiguration.ephemeral
    configuration.timeoutIntervalForRequest = timeout
    self.session = URLSession(configuration: configuration)
  }

  public init(session: URLSession) {
    self.session = session
  }

  public func send(_ request: HTTPRequest) async throws -> HTTPResponse {
    var urlRequest = URLRequest(url: request.url)
    urlRequest.httpMethod = request.method
    urlRequest.httpBody = request.body
    for (name, value) in request.headers {
      urlRequest.setValue(value, forHTTPHeaderField: name)
    }
    let pending = PendingTask()
    return try await withTaskCancellationHandler {
      try await withCheckedThrowingContinuation { continuation in
        let task = session.dataTask(with: urlRequest) { _, response, error in
          if let error {
            continuation.resume(throwing: error)
          } else if let http = response as? HTTPURLResponse {
            continuation.resume(returning: HTTPResponse(statusCode: http.statusCode))
          } else {
            continuation.resume(throwing: URLError(.badServerResponse))
          }
        }
        pending.start(task)
      }
    } onCancel: {
      pending.cancel()
    }
  }
}

/// Holds the data task so a cancellation that arrives before or after it starts still cancels it.
private final class PendingTask: @unchecked Sendable {
  private let lock = NSLock()
  private var task: URLSessionDataTask?
  private var cancelled = false

  func start(_ task: URLSessionDataTask) {
    lock.lock()
    self.task = task
    let cancelled = self.cancelled
    lock.unlock()
    if cancelled { task.cancel() } else { task.resume() }
  }

  func cancel() {
    lock.lock()
    cancelled = true
    let task = self.task
    lock.unlock()
    task?.cancel()
  }
}

/// A token bucket matching the Go runtime's `provider.RateLimiter`: `requestsPerSecond` tokens a
/// second, a capacity of `burstSize`, starting full.
actor RateLimiter {
  private let rate: Double
  private let burst: Double
  private var tokens: Double
  private var last: Double

  init?(_ config: RateLimitConfig) {
    guard config.requestsPerSecond > 0, config.requestsPerSecond.isFinite else { return nil }
    rate = config.requestsPerSecond
    // Kept in Double: converting `rps * 2` to Int would trap for a very large rate.
    burst = max(1, config.burstSize.map(Double.init) ?? (config.requestsPerSecond * 2).rounded(.up))
    tokens = burst
    last = ProcessInfo.processInfo.systemUptime
  }

  func acquire() async throws {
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
func nanoseconds(_ seconds: Double) -> UInt64 {
  let scaled = seconds * 1_000_000_000
  guard scaled > 0 else { return 0 }  // also NaN
  return scaled < Double(UInt64.max) ? UInt64(scaled) : UInt64.max  // +infinity included
}

/// The URL requests go to, after applying the proxy settings. Mirrors the Go runtime's
/// `Transport.RewriteURL`.
func effectiveURL(endpoint: String, config: ProviderConfig) throws -> URL {
  guard let target = URLComponents(string: endpoint), target.scheme != nil, target.host != nil
  else { throw AmplitudeError.invalidURL(endpoint) }

  guard let proxyURL = config.proxyURL, !proxyURL.isEmpty, config.proxyMode != .direct else {
    return try url(target, endpoint)
  }
  guard let proxy = URLComponents(string: proxyURL), proxy.scheme != nil, proxy.host != nil
  else { throw AmplitudeError.invalidURL(proxyURL) }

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
  guard let url = components.url else { throw AmplitudeError.invalidURL(original) }
  return url
}
