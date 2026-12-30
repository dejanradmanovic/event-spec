import EventSpecAnalytics
import EventSpecHTTP
import Foundation

/// The events of a batch, and the request bodies, for the server's analytics relay (`docs/docs/server/api-reference.md`). They
/// match the Go provider's payload types (`provider/event-spec/provider.go`) field for field:
///
/// - `type` and `timestamp` are always present, and so is `context`, except on alias
/// - empty strings and empty maps are omitted, as Go's `omitempty` does, except `event_name`,
///   `group_id` and `name`, which Go always sends
/// - `context.attributes` holds every `MessageContext` field under the attribute name the client
///   took it from (`user_agent`, `ip_address`, `locale`, `timezone`, `library`, `app`, `device`,
///   `os`, `network`, `screen`), then every `extra` key, which wins on a clash, so the relay's
///   client sees the attributes the app set
/// - values keep their JSON types and strings are never truncated; the server validates the
///   payload against the event's schema
/// - `message_id` stays the same when a request is retried, so the server can tell a repeat
enum Requests {
  static func track(_ m: TrackMessage) throws -> [String: Any] {
    var body: [String: Any] = ["type": "track", "event_name": m.eventName]
    put(&body, "message_id", m.messageId)
    put(&body, "properties", try coerce(m.properties, path: "properties"))
    body["context"] = try context(userId: m.userId, anonymousId: m.anonymousId, m.context)
    body["timestamp"] = try timestamp(m.timestamp)
    return body
  }

  /// Identify carries `user_id` at the top level; its context holds only `anonymous_id`.
  static func identify(_ m: IdentifyMessage) throws -> [String: Any] {
    var body: [String: Any] = ["type": "identify"]
    put(&body, "message_id", m.messageId)
    put(&body, "user_id", m.userId)
    put(&body, "traits", try coerce(m.traits, path: "traits"))
    body["context"] = try context(userId: "", anonymousId: m.anonymousId, m.context)
    body["timestamp"] = try timestamp(m.timestamp)
    return body
  }

  static func group(_ m: GroupMessage) throws -> [String: Any] {
    var body: [String: Any] = ["type": "group", "group_id": m.groupId]
    put(&body, "message_id", m.messageId)
    put(&body, "traits", try coerce(m.traits, path: "traits"))
    body["context"] = try context(userId: m.userId, anonymousId: m.anonymousId, m.context)
    body["timestamp"] = try timestamp(m.timestamp)
    return body
  }

  static func page(_ m: PageMessage) throws -> [String: Any] {
    var body: [String: Any] = ["type": "page", "name": m.name]
    put(&body, "message_id", m.messageId)
    put(&body, "properties", try coerce(m.properties, path: "properties"))
    body["context"] = try context(userId: m.userId, anonymousId: m.anonymousId, m.context)
    body["timestamp"] = try timestamp(m.timestamp)
    return body
  }

  /// Alias sends no context, as in Go.
  static func alias(_ m: AliasMessage) throws -> [String: Any] {
    var body: [String: Any] = ["type": "alias"]
    put(&body, "message_id", m.messageId)
    put(&body, "user_id", m.userId)
    put(&body, "previous_id", m.previousId)
    body["timestamp"] = try timestamp(m.timestamp)
    return body
  }

  static func flush(source: String) throws -> Data {
    try encode(["source": source])
  }

  /// The body of a batch of encoded events.
  static func batch(source: String, events: [Data]) throws -> Data {
    var body = try flush(source: source).dropLast()  // without its "}"
    body.append(contentsOf: #","events":["#.utf8)
    body.append(contentsOf: events.joined(separator: ",".utf8))
    body.append(contentsOf: "]}".utf8)
    return Data(body)
  }

  static func encode(_ body: [String: Any]) throws -> Data {
    try JSONSerialization.data(
      withJSONObject: body, options: [.sortedKeys, .withoutEscapingSlashes])
  }

  // MARK: - Fields

  private static func context(userId: String, anonymousId: String, _ mc: MessageContext) throws
    -> [String: Any]
  {
    var ctx: [String: Any] = [:]
    put(&ctx, "user_id", userId)
    put(&ctx, "anonymous_id", anonymousId)
    var attributes: [String: Any] = [:]
    put(&attributes, "user_agent", mc.userAgent)
    put(&attributes, "ip_address", mc.ipAddress)
    put(&attributes, "locale", mc.locale)
    put(&attributes, "timezone", mc.timezone)
    let maps: [(String, [String: Any?]?)] = [
      ("library", mc.library), ("app", mc.app), ("device", mc.device), ("os", mc.os),
      ("network", mc.network), ("screen", mc.screen),
    ]
    for (key, value) in maps {
      guard let value, !value.isEmpty else { continue }
      attributes[key] = try coerce(value, path: "context.attributes.\(key)")
    }
    for (key, value) in mc.extra ?? [:] {
      attributes[key] = try coerce(value, path: "context.attributes.\(key)")
    }
    put(&ctx, "attributes", attributes)
    return ctx
  }

  /// RFC 3339 in UTC with millisecond precision and trailing zeros trimmed, the way Go's
  /// `time.Time` marshals (`2026-01-01T12:00:00Z`, `2026-01-01T12:00:00.12Z`). Go refuses years
  /// outside 0...9999, so this does too.
  static func timestamp(_ date: Date) throws -> String {
    let seconds = date.timeIntervalSince1970
    // 0000-01-01T00:00:00Z and 10000-01-01T00:00:00Z.
    guard seconds.isFinite, seconds >= -62_167_219_200, seconds < 253_402_300_800 else {
      throw EventSpecError.unencodableValue(path: "timestamp", type: "Date")
    }
    let formatter = ISO8601DateFormatter()
    formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    var text = formatter.string(from: date)  // always ".SSSZ"
    guard text.hasSuffix("Z"), let dot = text.lastIndex(of: ".") else { return text }
    text.removeLast()  // "Z"
    while text.hasSuffix("0") { text.removeLast() }
    if text.index(before: text.endIndex) == dot { text.removeLast() }
    return text + "Z"
  }

  private static func put(_ body: inout [String: Any], _ key: String, _ value: String?) {
    if let value, !value.isEmpty { body[key] = value }
  }

  private static func put(_ body: inout [String: Any], _ key: String, _ value: [String: Any]) {
    if !value.isEmpty { body[key] = value }
  }

  private static func coerce(_ properties: [String: Any?], path: String) throws -> [String: Any] {
    try translatingErrors { try JSONValues.coerce(properties, path: path) }
  }

  private static func coerce(_ value: Any?, path: String) throws -> Any {
    try translatingErrors { try JSONValues.coerce(value, path: path) }
  }
}
