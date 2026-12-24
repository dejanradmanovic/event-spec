import EventSpecAnalytics
import EventSpecHTTP
import Foundation

/// Maps messages to the HTTP contract's event objects. Fields an operation doesn't have are left
/// out, as are empty ids; `properties` and `traits` are always present.
enum GenericHTTPMapper {
  static func event(_ m: TrackMessage) throws -> [String: Any] {
    var e = try common(.track, m.messageId, m.timestamp, m.userId, m.anonymousId, m.context)
    put(&e, "event_name", m.eventName)
    e["properties"] = try coerce(m.properties, path: "properties")
    return e
  }

  static func event(_ m: IdentifyMessage) throws -> [String: Any] {
    var e = try common(.identify, m.messageId, m.timestamp, m.userId, m.anonymousId, m.context)
    e["traits"] = try coerce(m.traits, path: "traits")
    return e
  }

  static func event(_ m: GroupMessage) throws -> [String: Any] {
    var e = try common(.group, m.messageId, m.timestamp, m.userId, m.anonymousId, m.context)
    put(&e, "group_id", m.groupId)
    e["traits"] = try coerce(m.traits, path: "traits")
    return e
  }

  static func event(_ m: PageMessage) throws -> [String: Any] {
    var e = try common(.page, m.messageId, m.timestamp, m.userId, m.anonymousId, m.context)
    e["name"] = m.name
    e["properties"] = try coerce(m.properties, path: "properties")
    return e
  }

  static func event(_ m: AliasMessage) throws -> [String: Any] {
    var e = try common(.alias, m.messageId, m.timestamp, m.userId, "", m.context)
    put(&e, "previous_id", m.previousId)
    return e
  }

  private static func common(
    _ operation: GenericHTTPOperation, _ messageId: String, _ timestamp: Date, _ userId: String,
    _ anonymousId: String, _ context: MessageContext
  ) throws -> [String: Any] {
    var e: [String: Any] = ["type": operation.rawValue, "timestamp": try self.timestamp(timestamp)]
    put(&e, "message_id", messageId)
    put(&e, "user_id", userId)
    put(&e, "anonymous_id", anonymousId)
    e["context"] = try self.context(context)
    return e
  }

  /// Flattens the message context into one object. Its standard fields keep their usual names
  /// (library, app, device, os, network, screen, locale, timezone, user_agent, ip); any other
  /// context property sits beside them under its own key, and a standard field wins over a
  /// property of the same name.
  static func context(_ mc: MessageContext) throws -> [String: Any] {
    var out = try coerce(mc.extra ?? [:], path: "context")
    let objects: [(String, [String: Any?]?)] = [
      ("library", mc.library), ("app", mc.app), ("device", mc.device), ("os", mc.os),
      ("network", mc.network), ("screen", mc.screen),
    ]
    for (key, value) in objects {
      if let value, !value.isEmpty { out[key] = try coerce(value, path: "context.\(key)") }
    }
    let strings: [(String, String?)] = [
      ("locale", mc.locale), ("timezone", mc.timezone), ("user_agent", mc.userAgent),
      ("ip", mc.ipAddress),
    ]
    for (key, value) in strings {
      if let value, !value.isEmpty { out[key] = value }
    }
    return out
  }

  /// RFC 3339 in UTC with millisecond precision, such as `2026-01-01T12:00:00.123Z`.
  static func timestamp(_ date: Date) throws -> String {
    let seconds = date.timeIntervalSince1970
    // 0000-01-01T00:00:00Z and 10000-01-01T00:00:00Z.
    guard seconds.isFinite, seconds >= -62_167_219_200, seconds < 253_402_300_800 else {
      throw GenericHTTPError.unencodableValue(path: "timestamp", type: "Date")
    }
    let formatter = ISO8601DateFormatter()
    formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    return formatter.string(from: date)
  }

  /// Compact JSON with sorted keys and unescaped slashes, as Go writes it, with U+2028 and U+2029
  /// escaped as Go escapes them.
  static func encode(_ payload: Any) throws -> Data {
    let data = try JSONSerialization.data(
      withJSONObject: payload, options: [.sortedKeys, .withoutEscapingSlashes])
    let text = String(decoding: data, as: UTF8.self)
      .replacingOccurrences(of: "\u{2028}", with: "\\u2028")
      .replacingOccurrences(of: "\u{2029}", with: "\\u2029")
    return Data(text.utf8)
  }

  private static func put(_ e: inout [String: Any], _ key: String, _ value: String) {
    if !value.isEmpty { e[key] = value }
  }

  private static func coerce(_ values: [String: Any?], path: String) throws -> [String: Any] {
    do {
      return try JSONValues.coerce(values, path: path)
    } catch HTTPDeliveryError.unencodableValue(let path, let type) {
      throw GenericHTTPError.unencodableValue(path: path, type: type)
    }
  }
}
