import EventSpecAnalytics
// Re-exported so `HTTPTransport`, `HTTPRequest`, `HTTPResponse` and `URLSessionTransport` are
// available to anyone who imports this module, as for the other providers.
@_exported import EventSpecHTTP
import Foundation

private let version = "0.1.0"

/// The statuses sent again: rate limiting (429) and the server errors other than 501 and 505.
/// Every other status fails without a retry.
private let rudderStackRetryable: Set<Int> = [429, 500, 502, 503, 504]

/// Sends analytics calls to a RudderStack data plane.
///
/// Capabilities: track, identify, group, page and alias. Every call is queued and sent to
/// `/v1/batch` in the order the calls were made, in requests of up to `providerConfig.batchSize`
/// messages and `RudderStackConfig.maxRequestBytes`. A call larger than
/// `RudderStackConfig.maxMessageBytes` is rejected when it is made.
///
/// The default transport doesn't follow redirects: a 3xx fails the request, so the write key never
/// goes to the address the response names. A transport you pass in decides that for itself.
public final class RudderStackProvider: Provider, CustomStringConvertible,
  CustomDebugStringConvertible
{
  public let metadata = ProviderMetadata(
    name: "rudderstack",
    version: version,
    capabilities: ProviderCapabilities(
      track: true, identify: true, group: true, page: true, alias: true)
  )

  public let description: String
  public var debugDescription: String { description }

  private let queue: EventQueue<RudderStackMessage>
  private let channel: String

  /// Throws `RudderStackError.invalidConfiguration` when the configuration is invalid.
  public convenience init(config: RudderStackConfig, transport: (any HTTPTransport)? = nil) throws {
    try self.init(config: config, transport: transport, now: { Date() })
  }

  /// `now` is the clock for each message's `sentAt`.
  init(
    config: RudderStackConfig, transport: (any HTTPTransport)?,
    now: @escaping @Sendable () -> Date
  ) throws {
    guard !config.apiKey.isEmpty else {
      throw RudderStackError.invalidConfiguration(
        "apiKey is required: the RudderStack source's write key")
    }
    let raw = config.dataPlaneURL.trimmingCharacters(in: .whitespaces)
    guard !raw.isEmpty else {
      throw RudderStackError.invalidConfiguration(
        "dataPlaneURL is required: the workspace's data plane, from RudderStack's Connections page"
      )
    }
    guard let parsed = URLComponents(string: raw),
      parsed.scheme == "http" || parsed.scheme == "https", !(parsed.host ?? "").isEmpty
    else {
      throw RudderStackError.invalidConfiguration("dataPlaneURL: want an http or https URL")
    }
    // Not quoted: the URL holds credentials.
    guard parsed.user == nil, parsed.password == nil else {
      throw RudderStackError.invalidConfiguration(
        "dataPlaneURL: credentials don't go in the URL; set apiKey to the write key")
    }
    guard parsed.query == nil else {
      throw RudderStackError.invalidConfiguration("dataPlaneURL: want a URL without a query")
    }
    var host = raw
    while host.hasSuffix("/") { host.removeLast() }
    let channel = config.channel.trimmingCharacters(in: .whitespaces)
    self.channel = channel.isEmpty ? RudderStackConfig.defaultChannel : channel

    let pc = config.providerConfig
    let url: URL
    do {
      url = try resolveURL(endpoint: "\(host)/v1/batch", config: pc)
    } catch {
      throw RudderStackError.invalidConfiguration("proxyURL: want an http or https URL")
    }
    var retry = pc.retry
    if retry.retryableStatusCodes == RetryConfig().retryableStatusCodes {
      retry.retryableStatusCodes = rudderStackRetryable
    }
    let sender = Sender(
      host: host, url: url,
      auth: "Basic " + Data("\(config.apiKey):".utf8).base64EncodedString(), now: now,
      http: HTTPSender(
        transport: transport ?? URLSessionTransport(timeout: pc.timeout, followRedirects: false),
        retry: retry, rateLimit: pc.rateLimit, isSuccess: { (200..<300).contains($0) }))
    self.queue = EventQueue(options: pc.queueOptions) { batch in try await sender.send(batch) }
    self.description = config.description.replacingOccurrences(
      of: "RudderStackConfig(", with: "RudderStackProvider(")
  }

  public var hooks: [any Hook] { [] }

  /// Queues a track call as a RudderStack track message. Each call is checked and encoded when it
  /// is made, so one RudderStack would reject is reported for that call instead of failing a batch
  /// later.
  public func track(_ message: TrackMessage) async throws {
    try await queue.enqueue(try RudderStackMapper.message(message, channel: channel))
  }

  /// Queues an identify call as a RudderStack identify message.
  public func identify(_ message: IdentifyMessage) async throws {
    try await queue.enqueue(try RudderStackMapper.message(message, channel: channel))
  }

  /// Queues a group call as a RudderStack group message.
  public func group(_ message: GroupMessage) async throws {
    try await queue.enqueue(try RudderStackMapper.message(message, channel: channel))
  }

  /// Queues a page call as a RudderStack page message.
  public func page(_ message: PageMessage) async throws {
    try await queue.enqueue(try RudderStackMapper.message(message, channel: channel))
  }

  /// Queues an alias call as a RudderStack alias message, which links `previousId` to `userId`.
  public func alias(_ message: AliasMessage) async throws {
    try await queue.enqueue(try RudderStackMapper.message(message, channel: channel))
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

  /// The body is {"batch":[...]}.
  private static let overhead = #"{"batch":[]}"#.utf8.count

  /// Sends the messages in order, in requests whose body stays within
  /// `RudderStackConfig.maxRequestBytes`; the queue hands over at most `batchSize` messages at a
  /// time. Every message of a flush carries the same `sentAt`. Every request is attempted; a
  /// failure is thrown, and several are thrown as one `RudderStackError.multiple`.
  func send(_ messages: [RudderStackMessage]) async throws {
    let sentAt = try RudderStackMapper.timestamp(now())
    var errors: [RudderStackError] = []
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
      } catch let error as RudderStackError {
        errors.append(error)
      }
    }
    for message in messages {
      // The comma before every message but the first.
      var add = chunk.isEmpty ? message.bytes : message.bytes + 1
      if !chunk.isEmpty, size + add > RudderStackConfig.maxRequestBytes {
        try await flushChunk()
        add = message.bytes
      }
      chunk.append(message.json(sentAt: sentAt))
      size += add
    }
    try await flushChunk()
    switch errors.count {
    case 0: return
    case 1: throw errors[0]
    default: throw RudderStackError.multiple(errors)
    }
  }

  private func post(_ messages: [Data]) async throws {
    let label = "batch to \(host)"
    var body = Data(#"{"batch":["#.utf8)
    for (i, json) in messages.enumerated() {
      if i > 0 { body.append(UInt8(ascii: ",")) }
      body.append(json)
    }
    body.append(Data("]}".utf8))
    let headers = ["Content-Type": "application/json", "Authorization": auth]
    let response: HTTPResponse
    do {
      response = try await http.send(HTTPRequest(url: url, headers: headers, body: body))
    } catch let error as HTTPDeliveryError {
      if case .unexpectedStatus(let status) = error {
        throw RudderStackError.unexpectedStatus(status, label: label)
      }
      throw RudderStackError.requestFailed(label: label)
    }
    guard (200..<300).contains(response.statusCode) else {
      throw RudderStackError.unexpectedStatus(response.statusCode, label: label)
    }
  }
}
