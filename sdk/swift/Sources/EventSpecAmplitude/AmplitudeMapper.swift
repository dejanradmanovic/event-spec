import EventSpecAnalytics
import Foundation

/// Translates runtime messages into Amplitude's HTTP batch payload. The output matches the Go
/// provider (`provider/amplitude/mapper.go`) field for field:
///
/// - empty strings and empty property maps are omitted, as Go's `omitempty` does
/// - strings are truncated to 1024 Unicode code points, recursively through arrays and maps
/// - `MessageContext` fills `ip`, `language`, `os_name` and `platform`, and its `extra` keys are
///   merged into `event_properties` without overriding a property of the same name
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
    var out: [String: Any] = [:]
    for (key, value) in properties {
      out[key] = try coerce(value, path: "\(path).\(key)")
    }
    return out
  }

  /// A JSON-safe copy of `value`. Throws for values JSON cannot represent (non-finite numbers,
  /// arbitrary objects) instead of letting `JSONSerialization` trap on them.
  static func coerce(_ value: Any?, path: String) throws -> Any {
    guard let value else { return NSNull() }
    if value is NSNull { return value }
    if let s = value as? String { return truncate(s) }
    if isBoolean(value) { return value }
    if let n = number(value) {
      guard n.isFinite else { throw AmplitudeError.unencodableValue(path: path, type: "\(n)") }
      return value
    }
    if let d = value as? Date { return iso8601(d) }
    if let m = value as? [String: Any?] { return try coerce(m, path: path) }
    if let m = value as? [String: Any] { return try coerce(m.mapValues { $0 }, path: path) }
    if let a = value as? [Any?] {
      return try a.enumerated().map { try coerce($0.element, path: "\(path)[\($0.offset)]") }
    }
    if let a = value as? [Any] {
      return try a.enumerated().map { try coerce($0.element, path: "\(path)[\($0.offset)]") }
    }
    throw AmplitudeError.unencodableValue(path: path, type: "\(Swift.type(of: value))")
  }

  static func truncate(_ s: String) -> String {
    let scalars = s.unicodeScalars
    guard scalars.count > maxStringChars else { return s }
    return String(String.UnicodeScalarView(scalars.prefix(maxStringChars)))
  }

  /// A native `Bool`, or an `NSNumber` that is a boolean, but not an `NSNumber` 0 or 1.
  private static func isBoolean(_ value: Any) -> Bool {
    if Swift.type(of: value) == Bool.self { return true }
    guard Swift.type(of: value) is NSNumber.Type, let n = value as? NSNumber else { return false }
    #if canImport(Darwin)
      return CFGetTypeID(n) == CFBooleanGetTypeID()
    #else
      return String(cString: n.objCType) == "c"
    #endif
  }

  private static func number(_ value: Any) -> Double? {
    if Swift.type(of: value) is NSNumber.Type, let n = value as? NSNumber { return n.doubleValue }
    switch value {
    case let v as Double: return v
    case let v as Float: return Double(v)
    case let v as Int: return Double(v)
    case let v as Int8: return Double(v)
    case let v as Int16: return Double(v)
    case let v as Int32: return Double(v)
    case let v as Int64: return Double(v)
    case let v as UInt: return Double(v)
    case let v as UInt8: return Double(v)
    case let v as UInt16: return Double(v)
    case let v as UInt32: return Double(v)
    case let v as UInt64: return Double(v)
    default: return nil
    }
  }

  private static func iso8601(_ date: Date) -> String {
    let formatter = ISO8601DateFormatter()
    formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    return formatter.string(from: date)
  }
}
