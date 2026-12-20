import EventSpecAnalytics
import Foundation

/// Errors `AmplitudeProvider` reports. None of them carries the API key.
public enum AmplitudeError: Error, Equatable, CustomStringConvertible {
  /// The endpoint or proxy URL could not be parsed.
  case invalidURL(String)
  /// Amplitude (or the proxy) answered with a status other than 200, after any retries.
  case unexpectedStatus(Int)
  /// The request could not be completed, after any retries.
  case requestFailed(String)
  /// A property value has no JSON representation, such as `NaN` or an arbitrary object.
  case unencodableValue(path: String, type: String)

  public var description: String {
    switch self {
    case .invalidURL(let url): return "amplitude: invalid URL \(url)"
    case .unexpectedStatus(let code): return "amplitude: unexpected status \(code)"
    case .requestFailed(let reason): return "amplitude: request failed: \(reason)"
    case .unencodableValue(let path, let type):
      return "amplitude: \(path) holds \(type), which cannot be encoded as JSON"
    }
  }
}

/// Sends events to Amplitude through its HTTP batch API.
///
/// Capabilities: track, identify, group and alias. `page` throws
/// `ProviderError.unsupportedOperation(.page)`, because Amplitude has no page concept.
///
/// Track events are queued and sent in batches (`providerConfig.batchSize`, `flushInterval`).
/// Identify, group and alias are sent immediately: profile, group membership and identity merges
/// must reach Amplitude before the track events that depend on them.
public final class AmplitudeProvider: Provider {
  public let metadata = ProviderMetadata(
    name: "amplitude",
    version: "0.1.0",
    capabilities: ProviderCapabilities(
      track: true, identify: true, group: true, page: false, alias: true)
  )

  private let sender: Sender
  private let queue: EventQueue<TrackMessage>

  /// Throws `AmplitudeError.invalidURL` when the endpoint or proxy URL is malformed.
  public init(config: AmplitudeConfig, transport: (any HTTPTransport)? = nil) throws {
    let sender = Sender(
      apiKey: config.apiKey,
      url: try effectiveURL(endpoint: config.endpoint, config: config.providerConfig),
      transport: transport ?? URLSessionTransport(timeout: config.providerConfig.timeout),
      retry: config.providerConfig.retry,
      limiter: RateLimiter(config.providerConfig.rateLimit)
    )
    self.sender = sender
    self.queue = EventQueue(options: config.providerConfig.queueOptions) { batch in
      try await sender.send(try batch.map(AmplitudeMapper.event))
    }
  }

  /// Queues the event. An event that cannot be encoded is rejected here, so it is reported for
  /// this call instead of failing the whole batch later.
  public func track(_ message: TrackMessage) async throws {
    _ = try AmplitudeMapper.event(message)
    try await queue.enqueue(message)
  }

  public func identify(_ message: IdentifyMessage) async throws {
    try await sender.send([AmplitudeMapper.event(message)])
  }

  public func group(_ message: GroupMessage) async throws {
    try await sender.send([AmplitudeMapper.event(message)])
  }

  public func page(_ message: PageMessage) async throws {
    throw ProviderError.unsupportedOperation(.page)
  }

  public func alias(_ message: AliasMessage) async throws {
    try await sender.send([AmplitudeMapper.event(message)])
  }

  /// Sends every queued track event and waits for the deliveries to finish.
  public func flush() async throws {
    try await queue.flush()
  }

  /// Flushes what is queued and rejects further track events.
  public func shutdown() async throws {
    try await queue.shutdown()
  }
}

/// Encodes, rate-limits and POSTs one batch, retrying as `RetryConfig` says. Shared by the
/// provider and its queue, so the queue's flush handler does not retain the provider.
private struct Sender: Sendable {
  let apiKey: String
  let url: URL
  let transport: any HTTPTransport
  let retry: RetryConfig
  let limiter: RateLimiter?

  func send(_ events: [[String: Any]]) async throws {
    guard !events.isEmpty else { return }
    let body = try AmplitudeMapper.body(apiKey: apiKey, events: events)
    try await post(body)
  }

  private func post(_ body: Data) async throws {
    try await limiter?.acquire()
    let request = HTTPRequest(
      url: url,
      headers: ["Content-Type": "application/json", "Accept": "application/json"],
      body: body
    )

    var backoff = retry.initialBackoff
    var lastError = AmplitudeError.requestFailed("no attempt made")
    for attempt in 0...max(0, retry.maxRetries) {
      if attempt > 0 {
        try await Task.sleep(nanoseconds: nanoseconds(jittered(backoff)))
        backoff = min(backoff * retry.multiplier, retry.maxBackoff)
      }
      let response: HTTPResponse
      do {
        response = try await transport.send(request)
      } catch {
        try Task.checkCancellation()
        lastError = .requestFailed(String(describing: error))
        continue
      }
      if retry.retryableStatusCodes.contains(response.statusCode) {
        lastError = .unexpectedStatus(response.statusCode)
        continue
      }
      guard response.statusCode == 200 else {
        throw AmplitudeError.unexpectedStatus(response.statusCode)
      }
      return
    }
    throw lastError
  }

  /// Matches Go's `jitteredBackoff`: a uniform draw from [backoff / 2, backoff].
  private func jittered(_ backoff: Double) -> Double {
    guard retry.jitter, backoff > 0 else { return backoff }
    return backoff / 2 + Double.random(in: 0...(backoff / 2))
  }

  private func nanoseconds(_ seconds: Double) -> UInt64 {
    let scaled = seconds * 1_000_000_000
    guard scaled.isFinite, scaled > 0 else { return 0 }
    return scaled < Double(UInt64.max) ? UInt64(scaled) : UInt64.max
  }
}
