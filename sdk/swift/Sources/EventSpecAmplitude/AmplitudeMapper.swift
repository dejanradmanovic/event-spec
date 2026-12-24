import EventSpecAnalytics
import EventSpecHTTP
import Foundation

/// Translates runtime messages into Amplitude's HTTP batch payload. The output matches the Go
/// provider (`provider/amplitude/mapper.go`) field for field:
///
/// - empty strings and empty property maps are omitted, as Go's `omitempty` does
/// - strings are truncated to 1024 Unicode code points, recursively through arrays and maps
/// - `MessageContext` fills `ip`, `language`, `os_name` and `platform`, and its `extra` keys are
///   merged into `event_properties` without overriding a property of the same name, whose value
///   the client has already resolved by the event's `property_priority`
enum AmplitudeMapper {
  static let maxStringChars = 1024

  static func event(_ m: TrackMessage) throws -> [String: Any] {
    var ev = try base(
      type: m.eventName, time: m.timestamp, userId: m.userId, deviceId: m.anonymousId)
    put(&ev, "event_properties", try coerce(m.properties, path: "event_properties"))
    put(&ev, "insert_id", m.messageId)
    try apply(m.context, to: &ev)
    return ev
  }

  static func event(_ m: IdentifyMessage) throws -> [String: Any] {
    var ev = try base(
      type: "$identify", time: m.timestamp, userId: m.userId, deviceId: m.anonymousId)
    ev["user_properties"] = ["$set": try coerce(m.traits, path: "user_properties.$set")]
    put(&ev, "insert_id", m.messageId)
    try apply(m.context, to: &ev)
    return ev
  }

  static func event(_ m: GroupMessage) throws -> [String: Any] {
    var ev = try base(
      type: "$groupidentify", time: m.timestamp, userId: m.userId, deviceId: m.anonymousId)
    ev["group_type"] = "group"
    put(&ev, "group_value", m.groupId)
    ev["group_properties"] = ["$set": try coerce(m.traits, path: "group_properties.$set")]
    put(&ev, "insert_id", m.messageId)
    try apply(m.context, to: &ev)
    return ev
  }

  /// An alias is an `$identify` that links `previousId` (as `device_id`) to `userId`.
  static func event(_ m: AliasMessage) throws -> [String: Any] {
    var ev = try base(
      type: "$identify", time: m.timestamp, userId: m.userId, deviceId: m.previousId)
    put(&ev, "insert_id", m.messageId)
    try apply(m.context, to: &ev)
    return ev
  }

  static func body(apiKey: String, events: [[String: Any]]) throws -> Data {
    try JSONSerialization.data(
      withJSONObject: ["api_key": apiKey, "events": events] as [String: Any],
      options: [.sortedKeys, .withoutEscapingSlashes]
    )
  }

  // MARK: - Fields

  private static func base(type: String, time: Date, userId: String, deviceId: String)
    throws -> [String: Any]
  {
    var ev: [String: Any] = [
      "event_type": type,
      "time": try milliseconds(time),
    ]
    put(&ev, "user_id", userId)
    put(&ev, "device_id", deviceId)
    return ev
  }

  /// Epoch milliseconds, rounded down. A date too far out to fit `Int64` would trap in the
  /// conversion, so it is rejected instead.
  static func milliseconds(_ time: Date) throws -> Int64 {
    let ms = (time.timeIntervalSince1970 * 1000).rounded(.down)
    // Double(Int64.max) rounds up to 2^63, which is itself out of range: hence `<`.
    guard ms.isFinite, ms >= Double(Int64.min), ms < Double(Int64.max) else {
      throw AmplitudeError.unencodableValue(path: "time", type: "Date")
    }
    return Int64(ms)
  }

  private static func put(_ ev: inout [String: Any], _ key: String, _ value: String?) {
    if let value, !value.isEmpty { ev[key] = value }
  }

  private static func put(_ ev: inout [String: Any], _ key: String, _ value: [String: Any]) {
    if !value.isEmpty { ev[key] = value }
  }

  private static func apply(_ mc: MessageContext, to ev: inout [String: Any]) throws {
    put(&ev, "ip", mc.ipAddress)
    put(&ev, "language", mc.locale)
    put(&ev, "os_name", mc.os?["name"].flatMap { $0 } as? String)
    put(&ev, "platform", mc.app?["platform"].flatMap { $0 } as? String)
    guard let extra = mc.extra, !extra.isEmpty else { return }
    var props = ev["event_properties"] as? [String: Any] ?? [:]
    for (key, value) in extra where props[key] == nil {
      props[key] = try coerce(value, path: "context.\(key)")
    }
    put(&ev, "event_properties", props)
  }

  // MARK: - Coercion

  static func coerce(_ properties: [String: Any?], path: String) throws -> [String: Any] {
    try translatingErrors {
      try JSONValues.coerce(properties, path: path, maxStringLength: maxStringChars)
    }
  }

  static func coerce(_ value: Any?, path: String) throws -> Any {
    try translatingErrors {
      try JSONValues.coerce(value, path: path, maxStringLength: maxStringChars)
    }
  }
}
