import EventSpecAnalytics
import EventSpecHTTP
import Foundation

/// A PostHog event, mapped when the call was made: only strings, numbers, booleans, `NSNull`, and
/// fresh arrays and dictionaries of those, none of which is shared or mutated afterwards.
struct PostHogEvent: @unchecked Sendable {
  let uuid: String
  let payload: [String: Any]
}

/// Maps messages to PostHog events.
enum PostHogMapper {
  private static let noDistinctID = "the call has neither a user ID nor an anonymous ID"

  static func event(_ m: TrackMessage) throws -> PostHogEvent {
    let id = m.userId.isEmpty ? m.anonymousId : m.userId
    guard !id.isEmpty else { throw PostHogError.invalidCall(noDistinctID) }
    return try event(
      m.messageId, m.timestamp, m.eventName, id, try properties(m.properties, m.context))
  }

  static func event(_ m: IdentifyMessage) throws -> PostHogEvent {
    guard !m.userId.isEmpty else { throw PostHogError.invalidCall("identify needs a user ID") }
    var props = try properties([:], m.context)
    props["$set"] = try coerce(m.traits, path: "traits")
    if !m.anonymousId.isEmpty, m.anonymousId != m.userId {
      // Merges the anonymous person into the identified one.
      props["$anon_distinct_id"] = m.anonymousId
    }
    return try event(m.messageId, m.timestamp, "$identify", m.userId, props)
  }

  static func event(_ m: GroupMessage, groupType: String) throws -> PostHogEvent {
    guard !m.groupId.isEmpty else { throw PostHogError.invalidCall("group needs a group ID") }
    var props = try properties([:], m.context)
    props["$group_type"] = groupType
    props["$group_key"] = m.groupId
    props["$group_set"] = try coerce(m.traits, path: "traits")
    var id = m.userId.isEmpty ? m.anonymousId : m.userId
    if id.isEmpty { id = "$\(groupType)_\(m.groupId)" }
    return try event(m.messageId, m.timestamp, "$groupidentify", id, props)
  }

  static func event(_ m: PageMessage) throws -> PostHogEvent {
    let id = m.userId.isEmpty ? m.anonymousId : m.userId
    guard !id.isEmpty else { throw PostHogError.invalidCall(noDistinctID) }
    var props = try properties(m.properties, m.context)
    if let url = m.properties["url"] as? String, !url.isEmpty, props["$current_url"] == nil {
      props["$current_url"] = url
    }
    if let path = m.properties["path"] as? String, !path.isEmpty, props["$pathname"] == nil {
      props["$pathname"] = path
    }
    if !m.name.isEmpty, props["name"] == nil { props["name"] = m.name }
    return try event(m.messageId, m.timestamp, "$pageview", id, props)
  }

  static func event(_ m: AliasMessage) throws -> PostHogEvent {
    guard !m.userId.isEmpty, !m.previousId.isEmpty else {
      throw PostHogError.invalidCall("alias needs a user ID and a previous ID")
    }
    var props = try properties([:], m.context)
    props["alias"] = m.previousId
    return try event(m.messageId, m.timestamp, "$create_alias", m.userId, props)
  }

  private static func event(
    _ messageID: String, _ time: Date, _ name: String, _ distinctID: String,
    _ properties: [String: Any]
  ) throws -> PostHogEvent {
    let uuid = eventUUID(messageID)
    return PostHogEvent(
      uuid: uuid,
      payload: [
        "event": name, "uuid": uuid, "distinct_id": distinctID,
        "timestamp": try timestamp(time), "properties": properties,
      ])
  }

  /// The call's properties, then its context as PostHog's standard properties, then its extra
  /// attributes as they are. A property the call sets keeps its value: the client has already
  /// resolved it by the event's property priority.
  static func properties(_ props: [String: Any?], _ mc: MessageContext) throws -> [String: Any] {
    var out = try coerce(props, path: "properties")
    let standard: [(String, Any?)] = [
      ("$lib", mc.library?["name"] ?? nil),
      ("$lib_version", mc.library?["version"] ?? nil),
      ("$app_name", mc.app?["name"] ?? nil),
      ("$app_version", mc.app?["version"] ?? nil),
      ("$app_build", mc.app?["build"] ?? nil),
      ("$app_namespace", mc.app?["namespace"] ?? nil),
      ("$device_manufacturer", mc.device?["manufacturer"] ?? nil),
      ("$device_model", mc.device?["model"] ?? nil),
      ("$device_name", mc.device?["name"] ?? nil),
      ("$device_type", mc.device?["type"] ?? nil),
      ("$os_name", mc.os?["name"] ?? nil),
      ("$os_version", mc.os?["version"] ?? nil),
      ("$screen_width", mc.screen?["width"] ?? nil),
      ("$screen_height", mc.screen?["height"] ?? nil),
      ("$network_wifi", mc.network?["wifi"] ?? nil),
      ("$network_cellular", mc.network?["cellular"] ?? nil),
      ("$network_carrier", mc.network?["carrier"] ?? nil),
      ("$locale", mc.locale),
      ("$timezone", mc.timezone),
      ("$raw_user_agent", mc.userAgent),
      ("$ip", mc.ipAddress),
    ]
    for (key, value) in standard where out[key] == nil {
      guard let value, !(value is NSNull), (value as? String) != "" else { continue }
      out[key] = try coerce(value, path: "context.\(key)")
    }
    for (key, value) in try coerce(mc.extra ?? [:], path: "context") where out[key] == nil {
      out[key] = value
    }
    return out
  }

  /// RFC 3339 in UTC with millisecond precision, such as `2026-01-01T12:00:00.123Z`.
  static func timestamp(_ date: Date) throws -> String {
    let seconds = date.timeIntervalSince1970
    // 0000-01-01T00:00:00Z and 10000-01-01T00:00:00Z.
    guard seconds.isFinite, seconds >= -62_167_219_200, seconds < 253_402_300_800 else {
      throw PostHogError.unencodableValue(path: "timestamp", type: "Date")
    }
    let formatter = ISO8601DateFormatter()
    formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    return formatter.string(from: date)
  }

  /// Compact JSON with unescaped slashes, with U+2028 and U+2029 escaped as Go escapes them.
  static func encode(_ payload: Any) throws -> Data {
    let data = try JSONSerialization.data(
      withJSONObject: payload, options: [.sortedKeys, .withoutEscapingSlashes])
    let text = String(decoding: data, as: UTF8.self)
      .replacingOccurrences(of: "\u{2028}", with: "\\u2028")
      .replacingOccurrences(of: "\u{2029}", with: "\\u2029")
    return Data(text.utf8)
  }

  private static func coerce(_ values: [String: Any?], path: String) throws -> [String: Any] {
    do {
      return try JSONValues.coerce(values, path: path)
    } catch HTTPDeliveryError.unencodableValue(let path, let type) {
      throw PostHogError.unencodableValue(path: path, type: type)
    }
  }

  private static func coerce(_ value: Any, path: String) throws -> Any {
    do {
      return try JSONValues.coerce(value, path: path)
    } catch HTTPDeliveryError.unencodableValue(let path, let type) {
      throw PostHogError.unencodableValue(path: path, type: type)
    }
  }
}
