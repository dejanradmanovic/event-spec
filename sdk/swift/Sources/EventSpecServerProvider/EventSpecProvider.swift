import EventSpecAnalytics
// Re-exported so `HTTPTransport`, `HTTPRequest`, `HTTPResponse` and `URLSessionTransport` are
// available to anyone who imports this module, to inject a transport.
@_exported import EventSpecHTTP
import Foundation

/// Errors `EventSpecProvider` reports. None of them carries the API key.
public enum EventSpecError: Error, Equatable, CustomStringConvertible {
  /// The base URL or proxy URL could not be parsed.
  case invalidURL(String)
  /// The server (or the proxy) answered with a status outside 2xx, after any retries.
  case unexpectedStatus(Int)
  /// The request could not be completed, after any retries.
  case requestFailed(String)
  /// A value has no JSON representation, such as `NaN` or an arbitrary object.
  case unencodableValue(path: String, type: String)
  /// `shutdown()` has been called; the provider accepts no further calls.
  case shutdown

  public var description: String {
    switch self {
    case .invalidURL(let url): return "event-spec: invalid URL \(url)"
    case .unexpectedStatus(let code): return "event-spec: unexpected status \(code)"
    case .requestFailed(let reason): return "event-spec: request failed: \(reason)"
    case .unencodableValue(let path, let type):
      return "event-spec: \(path) holds \(type), which cannot be encoded as JSON"
    case .shutdown: return "event-spec: provider already shut down"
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

/// Runs `body`, reporting a shared-HTTP error as the matching `EventSpecError`.
func translatingErrors<T>(_ body: () throws -> T) throws -> T {
  do { return try body() } catch let error as HTTPDeliveryError { throw EventSpecError(error) }
}

/// A thin client for the event-spec runtime server: every call is forwarded to the server's
/// analytics relay, which runs validation, sampling and the fan-out to vendors. The app needs
/// only the server URL, an API key and a source name.
///
/// All five operations are supported and each is one `POST /v1/<operation>` with a bearer token;
/// any 2xx status counts as delivered. There is no client-side queue, as in the Go provider:
/// `flush()` asks the server to drain its own queue. After `shutdown()`, every call throws
/// `EventSpecError.shutdown`.
public final class EventSpecProvider: Provider {
  public let metadata = ProviderMetadata(
    name: "event-spec",
    version: "1.0.0",
    capabilities: ProviderCapabilities(
      track: true, identify: true, group: true, page: true, alias: true)
  )

  private enum Path: String, CaseIterable {
    case track = "/v1/track"
    case identify = "/v1/identify"
    case group = "/v1/group"
    case page = "/v1/page"
    case alias = "/v1/alias"
    case flush = "/v1/flush"
  }

  private let source: String
  private let urls: [Path: URL]
  private let http: HTTPSender
  private let state = ShutdownFlag()

  /// Throws `EventSpecError.invalidURL` when the base URL or proxy URL is malformed.
  public init(config: EventSpecConfig, transport: (any HTTPTransport)? = nil) throws {
    let pc = config.providerConfig
    // Trailing slashes are dropped so "https://host/" does not produce "https://host//v1/track".
    var base = Substring(config.baseURL)
    while base.hasSuffix("/") { base = base.dropLast() }
    var urls: [Path: URL] = [:]
    for path in Path.allCases {
      urls[path] = try translatingErrors {
        try resolveURL(endpoint: base + path.rawValue, config: pc)
      }
    }
    self.source = config.source
    self.urls = urls
    self.http = HTTPSender(
      headers: ["Authorization": "Bearer \(config.apiKey)"],
      transport: transport ?? URLSessionTransport(timeout: pc.timeout),
      retry: pc.retry,
      rateLimit: pc.rateLimit,
      isSuccess: { (200..<300).contains($0) }
    )
  }

  public func track(_ message: TrackMessage) async throws {
    try state.checkOpen()
    try await post(.track, Requests.track(message, source: source))
  }

  public func identify(_ message: IdentifyMessage) async throws {
    try state.checkOpen()
    try await post(.identify, Requests.identify(message, source: source))
  }

  public func group(_ message: GroupMessage) async throws {
    try state.checkOpen()
    try await post(.group, Requests.group(message, source: source))
  }

  public func page(_ message: PageMessage) async throws {
    try state.checkOpen()
    try await post(.page, Requests.page(message, source: source))
  }

  public func alias(_ message: AliasMessage) async throws {
    try state.checkOpen()
    try await post(.alias, Requests.alias(message, source: source))
  }

  /// Asks the server to drain its queue (`POST /v1/flush`) and waits for its answer.
  public func flush() async throws {
    try state.checkOpen()
    try await post(.flush, Requests.flush(source: source))
  }

  /// Flushes the server queue once, then closes: this and every later call throws
  /// `EventSpecError.shutdown`, a second `shutdown()` included.
  public func shutdown() async throws {
    try state.close()
    try await post(.flush, Requests.flush(source: source))
  }

  private func post(_ path: Path, _ body: [String: Any]) async throws {
    let data = try translatingErrors { try Requests.encode(body) }
    // `urls` holds every `Path`, filled in `init`.
    guard let url = urls[path] else { preconditionFailure("no URL for \(path)") }
    do {
      try await http.post(data, to: url)
    } catch let error as HTTPDeliveryError {
      throw EventSpecError(error)
    }
  }
}

/// Go's `atomic.Bool` `closed`: `close()` succeeds once.
private final class ShutdownFlag: @unchecked Sendable {
  private let lock = NSLock()
  private var closed = false

  func checkOpen() throws {
    lock.lock()
    defer { lock.unlock() }
    if closed { throw EventSpecError.shutdown }
  }

  func close() throws {
    lock.lock()
    defer { lock.unlock() }
    if closed { throw EventSpecError.shutdown }
    closed = true
  }
}
