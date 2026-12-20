import Foundation

/// Turns `[String: Any?]` payloads into values `JSONSerialization` accepts, keeping each JSON
/// type: a number stays a number, a nested map stays an object. Values JSON cannot represent
/// (non-finite numbers, arbitrary objects) throw `HTTPDeliveryError.unencodableValue` instead of
/// letting `JSONSerialization` trap on them. `Date` becomes an ISO 8601 string.
package enum JSONValues {
  /// `maxStringLength`, when set, truncates every string to that many Unicode code points,
  /// recursively. Amplitude needs it; the event-spec server does not.
  package static func coerce(
    _ properties: [String: Any?], path: String, maxStringLength: Int? = nil
  ) throws -> [String: Any] {
    var out: [String: Any] = [:]
    for (key, value) in properties {
      out[key] = try coerce(value, path: "\(path).\(key)", maxStringLength: maxStringLength)
    }
    return out
  }

  package static func coerce(_ value: Any?, path: String, maxStringLength: Int? = nil) throws
    -> Any
  {
    guard let value else { return NSNull() }
    if value is NSNull { return value }
    if let s = value as? String { return maxStringLength.map { truncate(s, to: $0) } ?? s }
    if isBoolean(value) { return value }
    if let n = number(value) {
      guard n.isFinite else {
        throw HTTPDeliveryError.unencodableValue(path: path, type: "\(n)")
      }
      return value
    }
    if let d = value as? Date { return iso8601(d) }
    if let m = value as? [String: Any?] {
      return try coerce(m, path: path, maxStringLength: maxStringLength)
    }
    if let m = value as? [String: Any] {
      return try coerce(m.mapValues { $0 }, path: path, maxStringLength: maxStringLength)
    }
    if let a = value as? [Any?] {
      return try a.enumerated().map {
        try coerce($0.element, path: "\(path)[\($0.offset)]", maxStringLength: maxStringLength)
      }
    }
    if let a = value as? [Any] {
      return try a.enumerated().map {
        try coerce($0.element, path: "\(path)[\($0.offset)]", maxStringLength: maxStringLength)
      }
    }
    throw HTTPDeliveryError.unencodableValue(path: path, type: "\(Swift.type(of: value))")
  }

  package static func truncate(_ s: String, to limit: Int) -> String {
    let scalars = s.unicodeScalars
    guard scalars.count > limit else { return s }
    return String(String.UnicodeScalarView(scalars.prefix(max(0, limit))))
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
