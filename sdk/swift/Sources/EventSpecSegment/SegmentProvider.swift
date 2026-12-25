import EventSpecAnalytics
// Re-exported so `HTTPTransport`, `HTTPRequest`, `HTTPResponse` and `URLSessionTransport` are
// available to anyone who imports this module, as for the other providers.
@_exported import EventSpecHTTP
import Foundation

private let version = "0.1.0"

/// The statuses Segment's own libraries send again: the server errors other than 501 and 505, rate
/// limiting (429), and 408, 410 and 460, which Segment uses for transient failures. Every other
/// status fails without a retry.
private let segmentRetryable: Set<Int> = [408, 410, 429, 460, 500, 502, 503, 504]

/// Sends analytics calls to Segment.
///
/// Capabilities: track, identify, group, page and alias. Every call is queued and sent to
/// `/v1/batch` in the order the calls were made, in requests of up to `providerConfig.batchSize`
/// messages and `SegmentConfig.maxRequestBytes`. A call larger than
/// `SegmentConfig.maxMessageBytes` is rejected when it is made.
///
/// The default transport doesn't follow redirects: a 3xx fails the request, so the write key never
/// goes to the address the response names. A transport you pass in decides that for itself.
public final class SegmentProvider: Provider, CustomStringConvertible,
  CustomDebugStringConvertible
{
  public let metadata = ProviderMetadata(
    name: "segment",
    version: version,
    capabilities: ProviderCapabilities(
      track: true, identify: true, group: true, page: true, alias: true)
  )

  public let description: String
  public var debugDescription: String { description }

  private let queue: EventQueue<SegmentMessage>

  /// Throws `SegmentError.invalidConfiguration` when the configuration is invalid.
  public convenience init(config: SegmentConfig, transport: (any HTTPTransport)? = nil) throws {
    try self.init(config: config, transport: transport, now: { Date() })
  }

  /// `now` is the clock for `sentAt`.
  init(
    config: SegmentConfig, transport: (any HTTPTransport)?, now: @escaping @Sendable () -> Date
  ) throws {
    guard !config.apiKey.isEmpty else {
      throw SegmentError.invalidConfiguration(
        "apiKey is required: the Segment source's write key")
    }
    let raw = config.host.trimmingCharacters(in: .whitespaces)
    let hostString = raw.isEmpty ? SegmentConfig.usHost : raw
    guard let parsed = URLComponents(string: hostString),
      parsed.scheme == "http" || parsed.scheme == "https", !(parsed.host ?? "").isEmpty
    else {
      throw SegmentError.invalidConfiguration(
        "host: want an http or https URL such as \(SegmentConfig.usHost)")
    }
    // Not quoted: the URL holds credentials.
    guard parsed.user == nil, parsed.password == nil else {
      throw SegmentError.invalidConfiguration(
        "host: credentials don't go in the host; set apiKey to the write key")
    }
    guard parsed.query == nil else {
      throw SegmentError.invalidConfiguration("host: want a URL without a query")
    }
    var host = hostString
    while host.hasSuffix("/") { host.removeLast() }

    let pc = config.providerConfig
    let url: URL
    do {
      url = try resolveURL(endpoint: "\(host)/v1/batch", config: pc)
    } catch {
      throw SegmentError.invalidConfiguration("proxyURL: want an http or https URL")
    }
    var retry = pc.retry
    if retry.retryableStatusCodes == RetryConfig().retryableStatusCodes {
      retry.retryableStatusCodes = segmentRetryable
    }
    let sender = Sender(
      host: host, url: url,
      auth: "Basic " + Data("\(config.apiKey):".utf8).base64EncodedString(), now: now,
      http: HTTPSender(
        transport: transport ?? URLSessionTransport(timeout: pc.timeout, followRedirects: false),
        retry: retry, rateLimit: pc.rateLimit, isSuccess: { (200..<300).contains($0) }))
    self.queue = EventQueue(options: pc.queueOptions) { batch in try await sender.send(batch) }
    self.description = config.description.replacingOccurrences(
      of: "SegmentConfig(", with: "SegmentProvider(")
  }

  public var hooks: [any Hook] { [] }

  /// Queues a track call as a Segment track message. Each call is checked and encoded when it is
  /// made, so one Segment would reject is reported for that call instead of failing a batch later.
  public func track(_ message: TrackMessage) async throws {
    try await queue.enqueue(try SegmentMapper.message(message))
  }

  /// Queues an identify call as a Segment identify message.
  public func identify(_ message: IdentifyMessage) async throws {
    try await queue.enqueue(try SegmentMapper.message(message))
  }

  /// Queues a group call as a Segment group message.
  public func group(_ message: GroupMessage) async throws {
    try await queue.enqueue(try SegmentMapper.message(message))
  }

  /// Queues a page call as a Segment page message.
  public func page(_ message: PageMessage) async throws {
    try await queue.enqueue(try SegmentMapper.message(message))
  }

  /// Queues an alias call as a Segment alias message, which links `previousId` to `userId`.
  public func alias(_ message: AliasMessage) async throws {
    try await queue.enqueue(try SegmentMapper.message(message))
  }

  /// Sends everything queued and waits for it.
  public func flush() async throws {
    try await queue.flush()
  }

  /// Flushes what is queued and rejects further calls.
  public func shutdown() async throws {
    try await queue.shutdown()
  }
}

/// Sends batches. Shared by the provider and its queue, so the queue's flush handler doesn't
/// retain the provider.
private struct Sender: Sendable {
  let host: String
  let url: URL
  let auth: String
  let now: @Sendable () -> Date
  let http: HTTPSender

  /// The body is {"batch":[...],"sentAt":"2006-01-02T15:04:05.000Z"}.
  private static let overhead =
    #"{"batch":[],"sentAt":""}"#.utf8.count + "2006-01-02T15:04:05.000Z".utf8.count

  /// Sends the messages in order, in requests whose body stays within
  /// `SegmentConfig.maxRequestBytes`. The queue hands over at most `batchSize` messages at a time.
  /// Every request is attempted; a failure is thrown, and several are thrown as one
  /// `SegmentError.multiple`.
  func send(_ messages: [SegmentMessage]) async throws {
    var errors: [SegmentError] = []
    var chunk: [Data] = []
    var size = Self.overhead
    func flushChunk() async throws {
      defer {
        chunk = []
        size = Self.overhead
      }
      guard !chunk.isEmpty else { return }
      do {
        try await post(chunk)
      } catch let error as SegmentError {
        errors.append(error)
      }
    }
    for message in messages {
      // The comma before every message but the first.
      var add = chunk.isEmpty ? message.json.count : message.json.count + 1
      if !chunk.isEmpty, size + add > SegmentConfig.maxRequestBytes {
        try await flushChunk()
        add = message.json.count
      }
      chunk.append(message.json)
      size += add
    }
    try await flushChunk()
    switch errors.count {
    case 0: return
    case 1: throw errors[0]
    default: throw SegmentError.multiple(errors)
    }
  }

  private func post(_ messages: [Data]) async throws {
    let label = "batch to \(host)"
    var body = Data(#"{"batch":["#.utf8)
    for (i, json) in messages.enumerated() {
      if i > 0 { body.append(UInt8(ascii: ",")) }
      body.append(json)
    }
    body.append(Data(#"],"sentAt":""#.utf8))
    body.append(Data(try SegmentMapper.timestamp(now()).utf8))
    body.append(Data(#""}"#.utf8))
    let headers = ["Content-Type": "application/json", "Authorization": auth]
    let response: HTTPResponse
    do {
      response = try await http.send(HTTPRequest(url: url, headers: headers, body: body))
    } catch let error as HTTPDeliveryError {
      if case .unexpectedStatus(let status) = error {
        throw SegmentError.unexpectedStatus(status, label: label)
      }
      throw SegmentError.requestFailed(label: label)
    }
    guard (200..<300).contains(response.statusCode) else {
      throw SegmentError.unexpectedStatus(response.statusCode, label: label)
    }
  }
}
