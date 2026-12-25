import EventSpecAnalytics
// Re-exported so `HTTPTransport`, `HTTPRequest`, `HTTPResponse` and `URLSessionTransport` are
// available to anyone who imports this module, as for the other providers.
@_exported import EventSpecHTTP
import Foundation

private let version = "0.1.0"

/// The statuses sent again: rate limiting (429) and the server errors other than 501 and 505.
/// Every other status fails without a retry.
private let ga4Retryable: Set<Int> = [429, 500, 502, 503, 504]

/// Sends analytics calls to Google Analytics 4 through the Measurement Protocol.
///
/// Capabilities: track and page, and identify unless `disableIdentifyUserProperties` is set.
/// group and alias throw `ProviderError.unsupportedOperation`. A page call is sent as a page_view
/// event. Every call is queued; a flush sends each user's events in requests of up to
/// `GA4Config.maxEventsPerRequest` events and `GA4Config.maxRequestBytes`. A call GA4 would drop
/// fails when it is made.
///
/// The default transport doesn't follow redirects: a 3xx fails the request, so the API secret never
/// goes to the address the response names. A transport you pass in decides that for itself.
public final class GA4Provider: Provider, CustomStringConvertible, CustomDebugStringConvertible {
  public let metadata: ProviderMetadata
  public let description: String
  public var debugDescription: String { description }

  private let queue: EventQueue<GA4Call>
  private let web: Bool
  private let identifyEnabled: Bool
  private let maxValue: Int

  /// Throws `GA4Error.invalidConfiguration` when the configuration is invalid.
  public init(config: GA4Config, transport: (any HTTPTransport)? = nil) throws {
    guard !config.apiKey.isEmpty else {
      throw GA4Error.invalidConfiguration(
        "apiKey is required: the data stream's Measurement Protocol API secret")
    }
    let measurementID = config.measurementID.trimmingCharacters(in: .whitespaces)
    let firebaseAppID = config.firebaseAppID.trimmingCharacters(in: .whitespaces)
    guard measurementID.isEmpty || firebaseAppID.isEmpty else {
      throw GA4Error.invalidConfiguration(
        "set measurementID for a web data stream or firebaseAppID for an app data stream, not both"
      )
    }
    guard !measurementID.isEmpty || !firebaseAppID.isEmpty else {
      throw GA4Error.invalidConfiguration(
        "measurementID (a web data stream) or firebaseAppID (an app data stream) is required")
    }
    web = !measurementID.isEmpty
    identifyEnabled = !config.disableIdentifyUserProperties
    maxValue = config.analytics360 ? GA4Config.maxValueLength360 : GA4Config.maxValueLength
    metadata = ProviderMetadata(
      name: "ga4", version: version,
      capabilities: ProviderCapabilities(
        track: true, identify: identifyEnabled, group: false, page: true, alias: false))

    let host = config.region == .eu ? "region1.google-analytics.com" : "www.google-analytics.com"
    let path = config.debug ? "/debug/mp/collect" : "/mp/collect"
    let pc = config.providerConfig
    let url: URL
    do {
      let resolved = try resolveURL(endpoint: "https://\(host)\(path)", config: pc)
      url = try withQuery(
        resolved,
        [
          ("api_secret", config.apiKey),
          web ? ("measurement_id", measurementID) : ("firebase_app_id", firebaseAppID),
        ])
    } catch {
      throw GA4Error.invalidConfiguration("proxyURL: want an http or https URL")
    }
    var retry = pc.retry
    if retry.retryableStatusCodes == RetryConfig().retryableStatusCodes {
      retry.retryableStatusCodes = ga4Retryable
    }
    let batchSize =
      (1...GA4Config.maxEventsPerRequest).contains(pc.batchSize)
      ? pc.batchSize : GA4Config.maxEventsPerRequest
    let sender = Sender(
      host: host, url: url, debug: config.debug, web: web, maxValue: maxValue,
      batchSize: batchSize, users: Users(limit: GA4Config.maxRememberedUsers),
      http: HTTPSender(
        transport: transport ?? URLSessionTransport(timeout: pc.timeout, followRedirects: false),
        retry: retry, rateLimit: pc.rateLimit, isSuccess: { (200..<300).contains($0) }))
    queue = EventQueue(options: pc.queueOptions) { batch in try await sender.send(batch) }
    description = config.description.replacingOccurrences(of: "GA4Config(", with: "GA4Provider(")
  }

  public var hooks: [any Hook] { [] }

  /// Queues a track call as a GA4 event of the same name. Each call is checked when it is made,
  /// so one GA4 would drop is reported for that call.
  public func track(_ message: TrackMessage) async throws {
    try await enqueue(.track(message))
  }

  /// Keeps the user's traits, to send as user_properties with the user's later events, which are
  /// matched by user ID, or by anonymous ID when the call has none. The traits are checked now;
  /// nothing is sent until the user's next event. With `disableIdentifyUserProperties` it throws
  /// `ProviderError.unsupportedOperation`.
  public func identify(_ message: IdentifyMessage) async throws {
    guard identifyEnabled else { throw ProviderError.unsupportedOperation(.identify) }
    let key = userKey(message.userId, message.anonymousId)
    guard !key.isEmpty else {
      throw GA4Error.invalidCall("the identify call has neither a user ID nor an anonymous ID")
    }
    let traits = try GA4Mapper.userProperties(message.traits)
    guard traits.count <= GA4Config.maxUserProperties else {
      throw GA4Error.invalidCall(
        "the identify call has \(traits.count) user properties; GA4 takes at most \(GA4Config.maxUserProperties)"
      )
    }
    // Queued, so the traits reach the events that follow the call, and not those before it.
    try await queue.enqueue(.identify(key: key, traits: traits))
  }

  /// Throws: GA4 has no group call.
  public func group(_ message: GroupMessage) async throws {
    throw ProviderError.unsupportedOperation(.group)
  }

  /// Queues a page call as a page_view event. Its name is the page_title, and the url, referrer
  /// and title properties are sent as page_location, page_referrer and page_title.
  public func page(_ message: PageMessage) async throws {
    try await enqueue(.page(message))
  }

  /// Throws: GA4 has no alias call.
  public func alias(_ message: AliasMessage) async throws {
    throw ProviderError.unsupportedOperation(.alias)
  }

  /// Sends everything queued and waits for it.
  public func flush() async throws {
    try await queue.flush()
  }

  /// Flushes what is queued and rejects further calls.
  public func shutdown() async throws {
    try await queue.shutdown()
  }

  private func enqueue(_ call: GA4Call) async throws {
    let (head, event) = try GA4Mapper.map(call, web: web, maxValue: maxValue)
    let size = try head.body([event]).utf8.count
    guard size <= GA4Config.maxRequestBytes else {
      var op = "track"
      if case .page = call { op = "page" }
      throw GA4Error.invalidCall(
        "the \(op) call is \(size) bytes as JSON; a GA4 request must be under 130 kB")
    }
    try await queue.enqueue(call)
  }
}

/// The user key: the user ID, or the anonymous ID when there is none.
func userKey(_ userID: String, _ anonymousID: String) -> String {
  if !userID.isEmpty { return "u:\(userID)" }
  if !anonymousID.isEmpty { return "a:\(anonymousID)" }
  return ""
}

/// Keeps each identified user's traits, to send as user_properties with the user's later events.
/// Past `limit` users, the one identified or seen longest ago is forgotten.
final class Users: @unchecked Sendable {
  private let lock = NSLock()
  private let limit: Int
  private var props: [String: [String: Any]] = [:]
  /// Keys in use order: the first is the one used longest ago.
  private var order: [String] = []

  init(limit: Int) { self.limit = limit }

  /// Adds `traits` to the user's, a trait replacing one of the same name.
  func merge(_ key: String, _ traits: [String: Any]) {
    guard !key.isEmpty, !traits.isEmpty else { return }
    lock.lock()
    defer { lock.unlock() }
    props[key, default: [:]].merge(traits) { _, new in new }
    touch(key)
  }

  /// The user's traits, or nil.
  func get(_ key: String) -> [String: Any]? {
    guard !key.isEmpty else { return nil }
    lock.lock()
    defer { lock.unlock() }
    guard let p = props[key] else { return nil }
    touch(key)
    return p
  }

  var count: Int {
    lock.lock()
    defer { lock.unlock() }
    return props.count
  }

  private func touch(_ key: String) {
    if let i = order.lastIndex(of: key) { order.remove(at: i) }
    order.append(key)
    while order.count > limit { props[order.removeFirst()] = nil }
  }
}

/// Escapes a query component as Go's url.QueryEscape does.
private func queryEscape(_ s: String) -> String {
  var out = ""
  for byte in s.utf8 {
    switch byte {
    case UInt8(ascii: "a")...UInt8(ascii: "z"), UInt8(ascii: "A")...UInt8(ascii: "Z"),
      UInt8(ascii: "0")...UInt8(ascii: "9"), UInt8(ascii: "-"), UInt8(ascii: "_"),
      UInt8(ascii: "."), UInt8(ascii: "~"):
      out.unicodeScalars.append(Unicode.Scalar(byte))
    case UInt8(ascii: " "): out += "+"
    default: out += String(format: "%%%02X", byte)
    }
  }
  return out
}

/// `url` with `params` added to its query, the names sorted, as the Go provider builds it.
private func withQuery(_ url: URL, _ params: [(String, String)]) throws -> URL {
  guard var c = URLComponents(url: url, resolvingAgainstBaseURL: false) else {
    throw GA4Error.invalidConfiguration("invalid URL")
  }
  var pairs: [String: String] = [:]
  for part in (c.percentEncodedQuery ?? "").split(separator: "&") where !part.isEmpty {
    let kv = part.split(separator: "=", maxSplits: 1, omittingEmptySubsequences: false)
    pairs[String(kv[0])] = kv.count > 1 ? String(kv[1]) : ""
  }
  for (k, v) in params { pairs[queryEscape(k)] = queryEscape(v) }
  c.percentEncodedQuery = pairs.keys.sorted().map { "\($0)=\(pairs[$0]!)" }.joined(separator: "&")
  guard let out = c.url else { throw GA4Error.invalidConfiguration("invalid URL") }
  return out
}

/// Sends batches. Shared by the provider and its queue, so the queue's flush handler doesn't
/// retain the provider.
private struct Sender: Sendable {
  let host: String
  let url: URL
  let debug: Bool
  let web: Bool
  let maxValue: Int
  let batchSize: Int
  let users: Users
  let http: HTTPSender

  /// Sends the queued calls. Identify calls update their user's user properties in call order, so
  /// an event gets the traits identified before it. Events are grouped by request head (the IDs,
  /// IP and user properties), each group in call order, and each group is sent in requests of up
  /// to `batchSize` events within `GA4Config.maxRequestBytes`. Every request is attempted; a
  /// failure is thrown, and several are thrown as one `GA4Error.multiple`.
  func send(_ calls: [GA4Call]) async throws {
    var errors: [GA4Error] = []
    var order: [String] = []
    var groups: [String: (head: GA4Head, events: [String])] = [:]
    for call in calls {
      let userID: String
      let anonymousID: String
      switch call {
      case .identify(let key, let traits):
        users.merge(key, traits)
        continue
      case .track(let m): (userID, anonymousID) = (m.userId, m.anonymousId)
      case .page(let m): (userID, anonymousID) = (m.userId, m.anonymousId)
      }
      do {
        var (head, event) = try GA4Mapper.map(call, web: web, maxValue: maxValue)
        head.userProperties = users.get(userKey(userID, anonymousID))
        let key = try head.body([])
        if groups[key] == nil {
          groups[key] = (head, [])
          order.append(key)
        }
        groups[key]!.events.append(event)
      } catch let error as GA4Error {
        errors.append(error)
      }
    }
    for key in order {
      let (head, events) = groups[key]!
      // The head with "events":[] once, then each event and its comma.
      let overhead = key.utf8.count
      var chunk: [String] = []
      var size = overhead
      for event in events {
        var add = event.utf8.count + (chunk.isEmpty ? 0 : 1)
        if !chunk.isEmpty, chunk.count == batchSize || size + add > GA4Config.maxRequestBytes {
          await post(head, chunk, &errors)
          chunk = []
          size = overhead
          add = event.utf8.count
        }
        chunk.append(event)
        size += add
      }
      if !chunk.isEmpty { await post(head, chunk, &errors) }
    }
    switch errors.count {
    case 0: return
    case 1: throw errors[0]
    default: throw GA4Error.multiple(errors)
    }
  }

  private func post(_ head: GA4Head, _ events: [String], _ errors: inout [GA4Error]) async {
    do {
      try await post(head, events)
    } catch let error as GA4Error {
      errors.append(error)
    } catch {
      errors.append(.requestFailed(label: label(events.count)))
    }
  }

  private func label(_ count: Int) -> String {
    count == 1 ? "1 event to \(host)" : "\(count) events to \(host)"
  }

  /// Posts one request with the transport's retries.
  private func post(_ head: GA4Head, _ events: [String]) async throws {
    let label = label(events.count)
    let body = Data(try head.body(events).utf8)
    let response: HTTPResponse
    do {
      response = try await http.send(
        HTTPRequest(url: url, headers: ["Content-Type": "application/json"], body: body))
    } catch let error as HTTPDeliveryError {
      if case .unexpectedStatus(let status) = error {
        throw GA4Error.unexpectedStatus(status, label: label)
      }
      throw GA4Error.requestFailed(label: label)
    }
    guard (200..<300).contains(response.statusCode) else {
      throw GA4Error.unexpectedStatus(response.statusCode, label: label)
    }
    if debug { try validationError(label, response.body) }
  }

  /// Throws the validation server's messages, if any.
  private func validationError(_ label: String, _ body: Data) throws {
    guard let object = (try? JSONSerialization.jsonObject(with: body)) as? [String: Any] else {
      throw GA4Error.validation(label: label, messages: "a response that is not JSON")
    }
    let messages = object["validationMessages"] as? [[String: Any]] ?? []
    guard !messages.isEmpty else { return }
    let text = messages.map { m -> String in
      func str(_ k: String) -> String { m[k] as? String ?? "" }
      let s = "\(str("validationCode")): \(str("description"))"
      return str("fieldPath").isEmpty ? s : "\(str("fieldPath")): \(s)"
    }
    throw GA4Error.validation(label: label, messages: text.joined(separator: "; "))
  }
}
