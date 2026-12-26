import EventSpecAnalytics
// Re-exported so `HTTPTransport`, `HTTPRequest`, `HTTPResponse` and `URLSessionTransport`
// are available to anyone who imports this module, as they were before they moved.
@_exported import EventSpecHTTP
import Foundation

/// Errors `AmplitudeProvider` reports. None of them carries the API key.
public enum AmplitudeError: Error, Equatable, CustomStringConvertible {
  /// The configuration is invalid, such as an empty API key.
  case invalidConfiguration(String)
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
    case .invalidConfiguration(let message): return "amplitude: \(message)"
    case .invalidURL(let url): return "amplitude: invalid URL \(url)"
    case .unexpectedStatus(let code): return "amplitude: unexpected status \(code)"
    case .requestFailed(let reason): return "amplitude: request failed: \(reason)"
    case .unencodableValue(let path, let type):
      return "amplitude: \(path) holds \(type), which cannot be encoded as JSON"
    }
  }

  init(_ error: HTTPDeliveryError) {
    switch error {
    case .invalidURL(let url): self = .invalidURL(url)
    case .unexpectedStatus(let code): self = .unexpectedStatus(code)
    case .requestFailed(let reason): self = .requestFailed(reason)
    case .unencodableValue(let path, let type): self = .unencodableValue(path: path, type: type)
    }
  }
}

/// Runs `body`, reporting a shared-HTTP error as the matching `AmplitudeError`.
func translatingErrors<T>(_ body: () throws -> T) throws -> T {
  do { return try body() } catch let error as HTTPDeliveryError { throw AmplitudeError(error) }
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
  private let queue: EventQueue<MappedEvent>

  /// Throws `AmplitudeError.invalidConfiguration` when the API key is empty, and
  /// `AmplitudeError.invalidURL` when the endpoint or proxy URL is malformed.
  public init(config: AmplitudeConfig, transport: (any HTTPTransport)? = nil) throws {
    guard !config.apiKey.isEmpty else {
      throw AmplitudeError.invalidConfiguration("apiKey is required: the Amplitude API key")
    }
    let pc = config.providerConfig
    let sender = Sender(
      apiKey: config.apiKey,
      url: try translatingErrors { try resolveURL(endpoint: config.endpoint, config: pc) },
      http: HTTPSender(
        transport: transport ?? URLSessionTransport(timeout: pc.timeout),
        retry: pc.retry,
        rateLimit: pc.rateLimit,
        isSuccess: { $0 == 200 }
      )
    )
    self.sender = sender
    self.queue = EventQueue(options: config.providerConfig.queueOptions) { batch in
      try await sender.send(batch.map(\.payload))
    }
  }

  /// Maps the event and queues the result. An event that cannot be encoded is rejected here, so
  /// it is reported for this call instead of failing the whole batch later, and later changes to
  /// mutable objects inside the message's properties cannot reach the queued payload.
  public func track(_ message: TrackMessage) async throws {
    try await queue.enqueue(MappedEvent(payload: try AmplitudeMapper.event(message)))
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

/// An event already mapped by `AmplitudeMapper`: only strings, numbers, booleans, `NSNull`, and
/// fresh arrays and dictionaries of those, none of which is shared or mutated afterwards.
private struct MappedEvent: @unchecked Sendable {
  let payload: [String: Any]
}

/// Encodes one batch and hands it to the shared `HTTPSender`. Shared by the provider and its
/// queue, so the queue's flush handler does not retain the provider.
private struct Sender: Sendable {
  let apiKey: String
  let url: URL
  let http: HTTPSender

  func send(_ events: [[String: Any]]) async throws {
    guard !events.isEmpty else { return }
    let body = try AmplitudeMapper.body(apiKey: apiKey, events: events)
    do {
      try await http.post(body, to: url)
    } catch let error as HTTPDeliveryError {
      throw AmplitudeError(error)
    }
  }
}
