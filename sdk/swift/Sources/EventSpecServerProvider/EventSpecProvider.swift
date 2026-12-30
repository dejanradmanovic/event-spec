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
/// All five operations are supported. Calls are queued and sent in batches, as `POST /v1/batch`
/// with a bearer token: when a batch is full, by the call that fills it, and on a timer. A value
/// JSON cannot represent is still reported on the call. Any 2xx status counts as delivered.
/// Call `shutdown()` before the program ends, or the events still in the queue are lost. After
/// it, every call throws `EventSpecError.shutdown`.
///
/// With an `eventStore`, events that can't be sent go there and are sent later.
public final class EventSpecProvider: Provider {
  public let metadata = ProviderMetadata(
    name: "event-spec",
    version: "1.0.0",
    capabilities: ProviderCapabilities(
      track: true, identify: true, group: true, page: true, alias: true)
  )

  private let source: String
  private let flushURL: URL
  private let http: HTTPSender
  private let queue: EventQueue<QueuedEvent>
  /// `nil` without a store, as on a server.
  private let unsent: UnsentEvents?
  private let state = ShutdownFlag()
  private let clock = QueueClock()

  /// Throws `EventSpecError.invalidURL` when the base URL or proxy URL is malformed.
  public init(config: EventSpecConfig, transport: (any HTTPTransport)? = nil) throws {
    let pc = config.providerConfig
    // Trailing slashes are dropped so "https://host/" does not produce "https://host//v1/batch".
    var base = Substring(config.baseURL)
    while base.hasSuffix("/") { base = base.dropLast() }
    func url(_ path: String) throws -> URL {
      try translatingErrors { try resolveURL(endpoint: base + path, config: pc) }
    }
    let batchURL = try url("/v1/batch")
    self.source = config.source
    self.flushURL = try url("/v1/flush")
    let http = HTTPSender(
      headers: ["Authorization": "Bearer \(config.apiKey)"],
      transport: transport ?? URLSessionTransport(timeout: pc.timeout),
      retry: pc.retry,
      rateLimit: pc.rateLimit,
      isSuccess: { (200..<300).contains($0) }
    )
    self.http = http
    let sender = BatchSender(
      source: config.source, url: batchURL, http: http,
      retryable: pc.retry.retryableStatusCodes)
    var options = pc.queueOptions
    options.batchSize = min(options.batchSize, BatchSender.maxEvents)
    guard let store = config.eventStore else {
      self.unsent = nil
      self.queue = EventQueue(options: options) { try await sender.send($0, nil) }
      return
    }
    // The queue and the store need each other.
    let link = Link()
    let queue = EventQueue<QueuedEvent>(options: options) {
      try await sender.send($0, link.unsent)
    }
    let interval = options.flushInterval
    let unsent = UnsentEvents(
      store: store, retryInterval: interval > 0 && interval.isFinite ? min(interval, 300) : 10,
      drain: { await queue.drain().map(\.stored) },
      send: { try await sender.send($1.map(QueuedEvent.init), $0) })
    link.unsent = unsent
    self.queue = queue
    self.unsent = unsent
    store.connect(unsent)
  }

  public func track(_ message: TrackMessage) async throws {
    try await enqueue(message.messageId) { try Requests.track(message) }
  }

  public func identify(_ message: IdentifyMessage) async throws {
    try await enqueue(message.messageId) { try Requests.identify(message) }
  }

  public func group(_ message: GroupMessage) async throws {
    try await enqueue(message.messageId) { try Requests.group(message) }
  }

  public func page(_ message: PageMessage) async throws {
    try await enqueue(message.messageId) { try Requests.page(message) }
  }

  public func alias(_ message: AliasMessage) async throws {
    try await enqueue(message.messageId) { try Requests.alias(message) }
  }

  /// Sends every queued call, then asks the server to send on what it holds itself
  /// (`POST /v1/flush`) and waits for its answer.
  public func flush() async throws {
    try state.checkOpen()
    try await queue.flush()
    if let error = await unsent?.sendStored(waiting: true) { throw error }
    try await http.deliver(Requests.flush(source: source), to: flushURL)
  }

  /// Does what `flush()` does, then closes: every later call throws `EventSpecError.shutdown`,
  /// a second `shutdown()` included.
  public func shutdown() async throws {
    try state.close()
    await unsent?.close()
    try await queue.shutdown()
    if let error = await unsent?.sendStored(waiting: true) { throw error }
    try await http.deliver(Requests.flush(source: source), to: flushURL)
  }

  private func enqueue(_ messageId: String, _ event: () throws -> [String: Any]) async throws {
    try state.checkOpen()
    let data = try translatingErrors { try Requests.encode(event()) }
    do {
      try await queue.enqueue(
        QueuedEvent(
          id: messageId.isEmpty ? UUID().uuidString : messageId, time: clock.next(), data: data))
    } catch QueueError.closed {
      throw EventSpecError.shutdown
    }
  }
}

extension HTTPSender {
  /// `post`, reporting its errors as `EventSpecError`.
  fileprivate func deliver(_ body: Data, to url: URL) async throws {
    do {
      try await post(body, to: url)
    } catch let error as HTTPDeliveryError {
      throw EventSpecError(error)
    }
  }
}

/// A call as it goes into a batch.
struct QueuedEvent: Sendable {
  var id: String
  var time: Double
  var data: Data

  var stored: StoredEvent {
    StoredEvent(id: id, time: time, json: String(decoding: data, as: UTF8.self))
  }
}

extension QueuedEvent {
  init(_ event: StoredEvent) {
    self.init(id: event.id, time: event.time, data: Data(event.json.utf8))
  }
}

/// Set once, before the queue is used.
private final class Link: @unchecked Sendable {
  var unsent: UnsentEvents?
}

/// Sends encoded events to `/v1/batch`.
struct BatchSender: Sendable {
  /// These keep a request below what servers accept: event-spec Cloud takes 500 events and 1 MiB.
  static let maxEvents = 500
  static let maxBytes = 900_000

  let source: String
  let url: URL
  let http: HTTPSender
  let retryable: Set<Int>

  /// Sends queued calls in as many requests as their size needs.
  func send(_ events: [QueuedEvent], _ unsent: UnsentEvents?) async throws {
    if let unsent { await unsent.starts(events.map(\.stored)) }
    var requests: [[QueuedEvent]] = []
    var size = Self.maxBytes
    for event in events {
      if size + event.data.count > Self.maxBytes {
        requests.append([])
        size = 0
      }
      requests[requests.count - 1].append(event)
      size += event.data.count + 1  // the comma
    }
    do {
      try await sendEach(requests, unsent)
    } catch let error as CancellationError {
      if let unsent { await unsent.unsent(events.map(\.stored), noNetwork: false) }
      throw error
    }
  }

  /// Sends every request, also after one that fails; the first error is thrown at the end.
  private func sendEach(_ requests: [[QueuedEvent]], _ unsent: UnsentEvents?) async throws {
    var firstError: (any Error)?
    for events in requests {
      do {
        try await sendRequest(events, unsent)
      } catch let error as CancellationError {
        throw error
      } catch {
        firstError = firstError ?? error
      }
    }
    if let firstError { throw firstError }
  }

  /// A server can refuse a whole request because of one event in it, so a refused request is
  /// sent again as two halves, down to the event at fault. The events keep their message IDs,
  /// so one that did arrive the first time isn't counted twice.
  private func sendRequest(_ events: [QueuedEvent], _ unsent: UnsentEvents?) async throws {
    do {
      try await http.deliver(
        Requests.batch(source: source, events: events.map(\.data)), to: url)
      if let unsent { await unsent.settled(events.map(\.stored)) }
    } catch let error as EventSpecError {
      guard error == .unexpectedStatus(400) || error == .unexpectedStatus(413), events.count > 1
      else {
        if let unsent {
          if canSucceedLater(error) {
            await unsent.unsent(events.map(\.stored))
          } else {
            await unsent.settled(events.map(\.stored))
          }
        }
        throw error
      }
      let half = events.count / 2
      try await sendEach([Array(events[..<half]), Array(events[half...])], unsent)
    }
  }

  private func canSucceedLater(_ error: EventSpecError) -> Bool {
    switch error {
    case .requestFailed: return true
    case .unexpectedStatus(let status): return retryable.contains(status)
    default: return false
    }
  }
}

/// The time an event is queued: later than the one before it, as stored events are sent in this
/// order.
private final class QueueClock: @unchecked Sendable {
  private let lock = NSLock()
  private var last: Double = 0

  func next() -> Double {
    lock.lock()
    defer { lock.unlock() }
    last = max(Date().timeIntervalSince1970, last + 0.000_01)
    return last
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
