import EventSpecAnalytics
// Re-exported so `HTTPTransport`, `HTTPRequest`, `HTTPResponse` and `URLSessionTransport` are
// available to anyone who imports this module, as for the other providers.
@_exported import EventSpecHTTP
import Foundation

private let version = "0.1.0"

/// The most events or profile updates Mixpanel takes in one request.
private let maxBatchSize = 2000

/// Sends analytics calls to Mixpanel.
///
/// Capabilities: track, identify and group. `page` and `alias` throw
/// `ProviderError.unsupportedOperation`: Mixpanel has no page concept, and links an anonymous user
/// to an identified one through the `$device_id` and `$user_id` that every event carries. Every
/// call is queued and sent in batches of up to `providerConfig.batchSize`, at most 2000, one
/// request per Mixpanel API, in the order the calls were made.
///
/// With the track API every request is a form post with the token in its body, as Mixpanel's
/// client SDKs send; with the import API every request is JSON, and events are authenticated.
///
/// The default transport doesn't follow redirects: a 3xx fails the request, so the credentials
/// never go to the address the response names. A transport you pass in decides that for itself.
public final class MixpanelProvider: Provider, CustomStringConvertible,
  CustomDebugStringConvertible
{
  public let metadata = ProviderMetadata(
    name: "mixpanel",
    version: version,
    capabilities: ProviderCapabilities(
      track: true, identify: true, group: true, page: false, alias: false)
  )

  public let description: String
  public var debugDescription: String { description }

  private let mapper: MixpanelMapper
  private let queue: EventQueue<MixpanelCall>

  /// Throws `MixpanelError.invalidConfiguration` when the configuration is invalid.
  public init(config: MixpanelConfig, transport: (any HTTPTransport)? = nil) throws {
    guard !config.apiKey.isEmpty else {
      throw MixpanelError.invalidConfiguration(
        "apiKey is required: the Mixpanel project token")
    }
    let raw = config.host.trimmingCharacters(in: .whitespaces)
    let hostString = raw.isEmpty ? MixpanelConfig.usHost : raw
    guard let parsed = URLComponents(string: hostString),
      parsed.scheme == "http" || parsed.scheme == "https", !(parsed.host ?? "").isEmpty
    else {
      throw MixpanelError.invalidConfiguration(
        "host: want an http or https URL such as \(MixpanelConfig.usHost)")
    }
    // Not quoted: the URL holds credentials.
    guard parsed.user == nil, parsed.password == nil else {
      throw MixpanelError.invalidConfiguration(
        "host: credentials don't go in the host; set apiKey or the service account")
    }
    guard parsed.query == nil else {
      throw MixpanelError.invalidConfiguration("host: want a URL without a query")
    }
    var host = hostString
    while host.hasSuffix("/") { host.removeLast() }

    let account = config.serviceAccount
    let api = config.api ?? (account != nil ? .import : .track)
    // An app would carry the secret, and /track doesn't take it.
    guard api == .import || account == nil else {
      throw MixpanelError.invalidConfiguration(
        "service account: it authenticates /import; set api to .import")
    }
    // /track and the profile APIs take ip=1 to place the update at the request's address: in an
    // app, the user's.
    var query = "?ip=1&verbose=1"
    var events = "\(host)/track\(query)"
    var auth: String?
    if api == .import {
      query = "?verbose=1"
      events = "\(host)/import?strict=1"
      auth = basicAuth(config.apiKey, "")
    }
    if let account {
      guard !account.username.isEmpty else {
        throw MixpanelError.invalidConfiguration("service account: the username is required")
      }
      guard !account.secret.isEmpty else {
        throw MixpanelError.invalidConfiguration("service account: the secret is required")
      }
      guard !account.projectID.isEmpty else {
        throw MixpanelError.invalidConfiguration("service account: the project ID is required")
      }
      events += "&project_id=" + formEscape(account.projectID)
      auth = basicAuth(account.username, account.secret)
    }

    let pc = config.providerConfig
    let urls: (events: URL, engage: URL, groups: URL)
    do {
      urls = (
        try resolveURL(endpoint: events, config: pc),
        try resolveURL(endpoint: "\(host)/engage\(query)", config: pc),
        try resolveURL(endpoint: "\(host)/groups\(query)", config: pc)
      )
    } catch {
      throw MixpanelError.invalidConfiguration("proxyURL: want an http or https URL")
    }

    let groupKey = config.groupKey.trimmingCharacters(in: .whitespaces)
    self.mapper = MixpanelMapper(
      token: config.apiKey,
      groupKey: groupKey.isEmpty ? MixpanelConfig.defaultGroupKey : groupKey, api: api)
    let size = pc.batchSize > 0 ? pc.batchSize : 100
    let sender = Sender(
      api: api, host: host, eventsURL: urls.events, engageURL: urls.engage,
      groupsURL: urls.groups, eventsAuth: auth, batchSize: min(size, maxBatchSize),
      http: HTTPSender(
        transport: transport ?? URLSessionTransport(timeout: pc.timeout, followRedirects: false),
        retry: pc.retry, rateLimit: pc.rateLimit, isSuccess: { (200..<300).contains($0) }))
    self.queue = EventQueue(options: pc.queueOptions) { batch in try await sender.send(batch) }
    self.description = config.description.replacingOccurrences(
      of: "MixpanelConfig(", with: "MixpanelProvider(")
  }

  public var hooks: [any Hook] { [] }

  /// Queues a track call as a Mixpanel event of the same name. Each call is mapped when it is
  /// made, so one that can't be sent is reported for that call instead of failing the batch later.
  public func track(_ message: TrackMessage) async throws {
    try await queue.enqueue(try mapper.call(message))
  }

  /// Queues an identify call, which sets the traits on the user's profile.
  public func identify(_ message: IdentifyMessage) async throws {
    try await queue.enqueue(try mapper.call(message))
  }

  /// Queues a group call, which sets the traits on the group's profile and, with a user ID, adds
  /// the group to the user's profile.
  public func group(_ message: GroupMessage) async throws {
    try await queue.enqueue(try mapper.call(message))
  }

  /// Throws `ProviderError.unsupportedOperation(.page)`: Mixpanel has no page concept.
  public func page(_ message: PageMessage) async throws {
    throw ProviderError.unsupportedOperation(.page)
  }

  /// Throws `ProviderError.unsupportedOperation(.alias)`: Mixpanel links an anonymous user to an
  /// identified one through the `$device_id` and `$user_id` that every event carries.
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
}

/// Sends batches. Shared by the provider and its queue, so the queue's flush handler doesn't
/// retain the provider.
private struct Sender: Sendable {
  let api: MixpanelAPI
  let host: String
  let eventsURL: URL
  let engageURL: URL
  let groupsURL: URL
  let eventsAuth: String?
  let batchSize: Int
  let http: HTTPSender

  /// Sends the calls: events to /track or /import, user profile updates to /engage and group
  /// profile updates to /groups, each in requests of up to `batchSize` and in call order. Every
  /// request is attempted; a failure is thrown, and several are thrown as one
  /// `MixpanelError.multiple`.
  func send(_ calls: [MixpanelCall]) async throws {
    var errors: [MixpanelError] = []
    func each(_ items: [[String: Any]], _ send: ([[String: Any]]) async throws -> Void)
      async throws
    {
      for start in stride(from: 0, to: items.count, by: batchSize) {
        do {
          try await send(Array(items[start..<min(start + batchSize, items.count)]))
        } catch let error as MixpanelError {
          errors.append(error)
        }
      }
    }
    try await each(calls.compactMap(\.event)) { chunk in
      if api == .track {
        try await sendVerbose("events", eventsURL, chunk)
      } else {
        try await sendImport(chunk)
      }
    }
    try await each(calls.compactMap(\.profile)) {
      try await sendVerbose("user profiles", engageURL, $0)
    }
    try await each(calls.compactMap(\.group)) {
      try await sendVerbose("group profiles", groupsURL, $0)
    }
    switch errors.count {
    case 0: return
    case 1: throw errors[0]
    default: throw MixpanelError.multiple(errors)
    }
  }

  /// Sends events to /import. With strict validation Mixpanel stores the valid events of a batch
  /// and reports the others, which are not sent again: they would fail the same way.
  private func sendImport(_ events: [[String: Any]]) async throws {
    let label = "import to \(host)"
    let response = try await post(label, eventsURL, eventsAuth, events)
    if (200..<300).contains(response.statusCode) { return }
    if response.statusCode == 400,
      let object = try? JSONSerialization.jsonObject(with: response.body) as? [String: Any],
      let failed = object["failed_records"] as? [[String: Any]], !failed.isEmpty
    {
      var reasons = Set<String>()
      for record in failed {
        let field = record["field"] as? String ?? ""
        let message = record["message"] as? String ?? ""
        reasons.insert(field.isEmpty ? message : "\(field): \(message)")
      }
      throw MixpanelError.rejectedEvents(
        count: failed.count, total: events.count, reasons: reasons.sorted())
    }
    throw MixpanelError.unexpectedStatus(response.statusCode, label: label)
  }

  /// Sends /track events, or user or group profile updates. Mixpanel answers 200 either way, and
  /// says in the body whether it took them.
  private func sendVerbose(_ what: String, _ url: URL, _ updates: [[String: Any]]) async throws {
    let label = "\(what) to \(host)"
    let response = try await post(label, url, nil, updates)
    guard (200..<300).contains(response.statusCode) else {
      throw MixpanelError.unexpectedStatus(response.statusCode, label: label)
    }
    guard let body = try? JSONSerialization.jsonObject(with: response.body) as? [String: Any]
    else { throw MixpanelError.unexpectedResponse(label: label) }
    if (body["status"] as? NSNumber)?.intValue != 1 {
      let reason = body["error"] as? String ?? ""
      throw MixpanelError.rejected(
        label: label, what: what == "events" ? "events" : "updates", reason: reason)
    }
  }

  private func post(
    _ label: String, _ url: URL, _ auth: String?, _ items: [[String: Any]]
  ) async throws -> HTTPResponse {
    let json = try MixpanelMapper.encode(items)
    var headers: [String: String] = [:]
    let body: Data
    if api == .track {
      // A form with the JSON in its data field, as Mixpanel's client SDKs send.
      headers["Content-Type"] = "application/x-www-form-urlencoded"
      body = Data(("data=" + formEscape(String(decoding: json, as: UTF8.self))).utf8)
    } else {
      headers["Content-Type"] = "application/json"
      body = json
    }
    if let auth { headers["Authorization"] = auth }
    do {
      return try await http.send(HTTPRequest(url: url, headers: headers, body: body))
    } catch let error as HTTPDeliveryError {
      if case .unexpectedStatus(let status) = error {
        throw MixpanelError.unexpectedStatus(status, label: label)
      }
      throw MixpanelError.requestFailed(label: label)
    }
  }
}

/// Percent-encodes everything but letters, digits and `-._~`, for a form field or query value.
private func formEscape(_ s: String) -> String {
  var allowed = CharacterSet(charactersIn: "-._~")
  allowed.formUnion(CharacterSet(charactersIn: "a"..."z"))
  allowed.formUnion(CharacterSet(charactersIn: "A"..."Z"))
  allowed.formUnion(CharacterSet(charactersIn: "0"..."9"))
  return s.addingPercentEncoding(withAllowedCharacters: allowed) ?? s
}

private func basicAuth(_ user: String, _ password: String) -> String {
  "Basic " + Data("\(user):\(password)".utf8).base64EncodedString()
}
