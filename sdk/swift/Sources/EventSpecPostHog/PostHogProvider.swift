import EventSpecAnalytics
// Re-exported so `HTTPTransport`, `HTTPRequest`, `HTTPResponse` and `URLSessionTransport` are
// available to anyone who imports this module, as for the other providers.
@_exported import EventSpecHTTP
import Foundation

private let version = "0.1.0"
private let sdkInfo = "event-spec-swift/\(version)"

/// PostHog's capture v1 statuses worth another attempt.
private let captureV1Retryable: Set<Int> = [404, 408, 429, 500, 502, 503, 504]

/// Sends analytics calls to PostHog.
///
/// Capabilities: track, identify, group, page and alias. Every call is queued and sent in batches
/// of up to `providerConfig.batchSize` events, in the order the calls were made.
///
/// The default transport doesn't follow redirects: a 3xx fails the request, so the API key never
/// goes to the address the response names. A transport you pass in decides that for itself.
public final class PostHogProvider: Provider, CustomStringConvertible,
  CustomDebugStringConvertible
{
  public let metadata = ProviderMetadata(
    name: "posthog",
    version: version,
    capabilities: ProviderCapabilities(
      track: true, identify: true, group: true, page: true, alias: true)
  )

  public let description: String
  public var debugDescription: String { description }

  private let groupType: String
  private let queue: EventQueue<PostHogEvent>

  /// Throws `PostHogError.invalidConfiguration` when the configuration is invalid.
  public convenience init(config: PostHogConfig, transport: (any HTTPTransport)? = nil) throws {
    try self.init(config: config, transport: transport, now: { Date() })
  }

  /// `now` is the clock for `created_at` and `PostHog-Request-Timestamp`.
  init(
    config: PostHogConfig, transport: (any HTTPTransport)?, now: @escaping @Sendable () -> Date
  ) throws {
    guard !config.apiKey.isEmpty else {
      throw PostHogError.invalidConfiguration("apiKey is required: the PostHog project API key")
    }
    let raw = config.host.trimmingCharacters(in: .whitespaces)
    let hostString = raw.isEmpty ? PostHogConfig.usHost : raw
    guard let parsed = URLComponents(string: hostString),
      parsed.scheme == "http" || parsed.scheme == "https", !(parsed.host ?? "").isEmpty
    else {
      throw PostHogError.invalidConfiguration(
        "host: want an http or https URL such as \(PostHogConfig.usHost)")
    }
    // Not quoted: the URL holds credentials.
    guard parsed.user == nil, parsed.password == nil else {
      throw PostHogError.invalidConfiguration(
        "host: credentials don't go in the host; set apiKey to the project API key")
    }
    guard parsed.query == nil else {
      throw PostHogError.invalidConfiguration("host: want a URL without a query")
    }
    var host = hostString
    while host.hasSuffix("/") { host.removeLast() }

    let path = config.api == .batch ? "/batch/" : "/i/v1/analytics/events"
    let pc = config.providerConfig
    let url: URL
    do {
      url = try resolveURL(endpoint: host + path, config: pc)
    } catch {
      throw PostHogError.invalidConfiguration("proxyURL: want an http or https URL")
    }

    var retry = pc.retry
    // The default set is the legacy API's; capture v1 also retries 404 and 408.
    if config.api == .captureV1, retry.retryableStatusCodes == RetryConfig().retryableStatusCodes {
      retry.retryableStatusCodes = captureV1Retryable
    }
    let groupType = config.groupType.trimmingCharacters(in: .whitespaces)
    self.groupType = groupType.isEmpty ? PostHogConfig.defaultGroupType : groupType

    let sender = Sender(
      api: config.api, url: url, host: host, apiKey: config.apiKey,
      batchSize: pc.batchSize > 0 ? pc.batchSize : 100, retry: retry, now: now,
      http: HTTPSender(
        transport: transport ?? URLSessionTransport(timeout: pc.timeout, followRedirects: false),
        retry: retry, rateLimit: pc.rateLimit, isSuccess: { (200..<300).contains($0) }))
    self.queue = EventQueue(options: pc.queueOptions) { batch in try await sender.send(batch) }
    self.description = config.description.replacingOccurrences(
      of: "PostHogConfig(", with: "PostHogProvider(")
  }

  /// Queues a track call as a PostHog event of the same name. Each call is mapped when it is made,
  /// so one that can't be sent is reported for that call instead of failing the batch later.
  public func track(_ message: TrackMessage) async throws {
    try await queue.enqueue(try PostHogMapper.event(message))
  }

  /// Queues a `$identify` event that sets the person's properties.
  public func identify(_ message: IdentifyMessage) async throws {
    try await queue.enqueue(try PostHogMapper.event(message))
  }

  /// Queues a `$groupidentify` event for the configured group type.
  public func group(_ message: GroupMessage) async throws {
    try await queue.enqueue(try PostHogMapper.event(message, groupType: groupType))
  }

  /// Queues a `$pageview` event.
  public func page(_ message: PageMessage) async throws {
    try await queue.enqueue(try PostHogMapper.event(message))
  }

  /// Queues a `$create_alias` event, which attaches `previousId` to `userId`.
  public func alias(_ message: AliasMessage) async throws {
    try await queue.enqueue(try PostHogMapper.event(message))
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

/// Counts the attempts of one batch, transport retries included.
private final class AttemptCounter: @unchecked Sendable {
  private let lock = NSLock()
  private var count = 0

  func next() -> Int {
    lock.lock()
    defer { lock.unlock() }
    count += 1
    return count
  }
}

/// Encodes batches and sends them. Shared by the provider and its queue, so the queue's flush
/// handler doesn't retain the provider.
private struct Sender: Sendable {
  let api: PostHogAPI
  let url: URL
  let host: String
  let apiKey: String
  let batchSize: Int
  let retry: RetryConfig
  let now: @Sendable () -> Date
  let http: HTTPSender

  /// Sends the events in order, in requests of up to `batchSize`. Every request is attempted; a
  /// failure is thrown, and several are thrown as one `PostHogError.multiple`.
  func send(_ events: [PostHogEvent]) async throws {
    var errors: [PostHogError] = []
    for start in stride(from: 0, to: events.count, by: batchSize) {
      let chunk = Array(events[start..<min(start + batchSize, events.count)])
      do {
        if api == .batch { try await sendLegacy(chunk) } else { try await sendCaptureV1(chunk) }
      } catch let error as PostHogError {
        errors.append(error)
      }
    }
    switch errors.count {
    case 0: return
    case 1: throw errors[0]
    default: throw PostHogError.multiple(errors)
    }
  }

  private func sendLegacy(_ events: [PostHogEvent]) async throws {
    let body = try encode(["api_key": apiKey, "batch": events.map(\.payload)])
    let response = try await post(body, headers: [:], attemptHeaders: nil)
    guard (200..<300).contains(response.statusCode) else {
      throw PostHogError.unexpectedStatus(response.statusCode, host: host)
    }
  }

  /// Sends to capture v1, then sends again the events PostHog asks to be retried, with the same
  /// request ID, and reports the ones it drops.
  private func sendCaptureV1(_ events: [PostHogEvent]) async throws {
    let headers = [
      "Authorization": "Bearer \(apiKey)",
      "PostHog-Sdk-Info": sdkInfo,
      "PostHog-Request-Id": UUID().uuidString.lowercased(),
    ]
    let counter = AttemptCounter()
    let now = self.now
    let attemptHeaders: @Sendable () -> [String: String] = {
      [
        "PostHog-Attempt": String(counter.next()),
        "PostHog-Request-Timestamp": (try? PostHogMapper.timestamp(now())) ?? "",
      ]
    }
    var errors: [PostHogError] = []
    func failure(_ error: PostHogError? = nil) -> PostHogError {
      let all = errors + (error.map { [$0] } ?? [])
      return all.count == 1 ? all[0] : .multiple(all)
    }

    var pending = events
    var backoff = min(retry.initialBackoff, retry.maxBackoff)
    var round = 0
    while true {
      let body = try encode([
        "created_at": try PostHogMapper.timestamp(now()), "batch": pending.map(\.payload),
      ])
      let response: HTTPResponse
      do {
        response = try await post(body, headers: headers, attemptHeaders: attemptHeaders)
      } catch let error as PostHogError {
        throw failure(error)
      }
      guard (200..<300).contains(response.statusCode) else {
        throw failure(.unexpectedStatus(response.statusCode, host: host))
      }
      let (toRetry, dropped) = try results(response.body, pending)
      if let dropped { errors.append(dropped) }
      if toRetry.isEmpty {
        if !errors.isEmpty { throw failure() }
        return
      }
      if round >= retry.maxRetries {
        throw failure(.notStored(count: toRetry.count, attempts: round + 1))
      }
      try await Task.sleep(nanoseconds: nanoseconds(backoff))
      backoff = min(backoff * 2, retry.maxBackoff)
      pending = toRetry
      round += 1
    }
  }

  /// Reads capture v1's per-event results: the events to send again, and the ones dropped. An
  /// event without a result was stored.
  private func results(_ body: Data, _ events: [PostHogEvent]) throws -> (
    [PostHogEvent], PostHogError?
  ) {
    guard let object = try? JSONSerialization.jsonObject(with: body) as? [String: Any],
      let results = object["results"] as? [String: Any]
    else { throw PostHogError.missingResults(host: host) }
    var retry: [PostHogEvent] = []
    var dropped = 0
    var reasons = Set<String>()
    for event in events {
      guard let result = results[event.uuid] as? [String: Any] else { continue }
      switch result["result"] as? String {
      case "retry":
        retry.append(event)
      case "drop":
        dropped += 1
        if let details = result["details"] as? String, !details.isEmpty { reasons.insert(details) }
      default:
        break
      }
    }
    let error =
      dropped == 0
      ? nil : PostHogError.dropped(count: dropped, total: events.count, reasons: reasons.sorted())
    return (retry, error)
  }

  private func encode(_ payload: [String: Any]) throws -> Data {
    do {
      return try PostHogMapper.encode(payload)
    } catch {
      throw PostHogError.unencodableValue(path: "batch", type: "\(type(of: error))")
    }
  }

  private func post(
    _ body: Data, headers: [String: String], attemptHeaders: (@Sendable () -> [String: String])?
  ) async throws -> HTTPResponse {
    var all = headers
    all["Content-Type"] = "application/json"
    all["User-Agent"] = sdkInfo
    do {
      return try await http.send(
        HTTPRequest(url: url, headers: all, body: body), attemptHeaders: attemptHeaders)
    } catch let error as HTTPDeliveryError {
      if case .unexpectedStatus(let status) = error {
        throw PostHogError.unexpectedStatus(status, host: host)
      }
      throw PostHogError.requestFailed(host: host)
    }
  }
}
