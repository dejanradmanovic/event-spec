import Foundation

/// A value JSON can't hold, such as a number that isn't finite or an arbitrary object.
struct UnencodableValue: Error {
  let reason: String
}

/// Writes values as compact JSON the way the Go provider does, so a value sent as JSON is the same
/// string in every SDK: object keys sorted, numbers as Go writes them (3.0 as 3, 1e21 as 1e+21),
/// `<`, `>` and `&` as they are, and U+2028 and U+2029 escaped. A `Date` is its ISO 8601 time.
enum GA4JSON {
  static func encode(_ value: Any?) throws -> String {
    var out = ""
    try write(&out, value)
    return out
  }

  /// `value` without an `Optional` wrapper, so `nil` inside an `Any` reads as `nil`.
  static func unwrap(_ value: Any?) -> Any? {
    guard let value else { return nil }
    let mirror = Mirror(reflecting: value)
    guard mirror.displayStyle == .optional else { return value }
    guard let inner = mirror.children.first?.value else { return nil }
    return unwrap(inner)
  }

  /// `value` as a map when it is a dictionary with string keys.
  static func object(_ value: Any) -> [String: Any?]? {
    if let m = value as? [String: Any?] { return m }
    if let m = value as? [String: Any] { return m.mapValues { $0 } }
    if let m = value as? NSDictionary {
      var out: [String: Any?] = [:]
      for (k, v) in m { out["\(k)"] = v }
      return out
    }
    return nil
  }

  /// `value` as a list when it is an array.
  static func array(_ value: Any) -> [Any?]? {
    if value is String { return nil }
    if let a = value as? [Any?] { return a }
    if let a = value as? [Any] { return a.map { $0 } }
    if let a = value as? NSArray { return a.map { $0 } }
    return nil
  }

  /// Whether `value` is a native `Bool`, or an `NSNumber` that is a boolean.
  static func isBoolean(_ value: Any) -> Bool {
    if type(of: value) == Bool.self { return true }
    guard type(of: value) is NSNumber.Type, let n = value as? NSNumber else { return false }
    #if canImport(Darwin)
      return CFGetTypeID(n) == CFBooleanGetTypeID()
    #else
      return String(cString: n.objCType) == "c"
    #endif
  }

  /// The number as Go writes it, or nil when `value` isn't a number. Throws for one that isn't
  /// finite.
  static func number(_ value: Any) throws -> String? {
    if isBoolean(value) { return nil }
    switch value {
    case let v as Double: return try float(v)
    case let v as Float: return try float(v)
    case let v as Int: return String(v)
    case let v as Int8: return String(v)
    case let v as Int16: return String(v)
    case let v as Int32: return String(v)
    case let v as Int64: return String(v)
    case let v as UInt: return String(v)
    case let v as UInt8: return String(v)
    case let v as UInt16: return String(v)
    case let v as UInt32: return String(v)
    case let v as UInt64: return String(v)
    case let v as Decimal: return v.isFinite ? "\(v)" : nil
    default: break
    }
    if type(of: value) is NSNumber.Type, let n = value as? NSNumber {
      let kind = String(cString: n.objCType)
      if kind == "d" || kind == "f" { return try float(n.doubleValue) }
      return n.stringValue
    }
    return nil
  }

  private static func write(_ out: inout String, _ raw: Any?) throws {
    guard let value = unwrap(raw), !(value is NSNull) else {
      out += "null"
      return
    }
    if let s = value as? String {
      writeString(&out, s)
    } else if isBoolean(value) {
      out += (value as? Bool ?? (value as? NSNumber)?.boolValue ?? false) ? "true" : "false"
    } else if let n = try number(value) {
      out += n
    } else if let d = value as? Date {
      let formatter = ISO8601DateFormatter()
      formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
      writeString(&out, formatter.string(from: d))
    } else if let m = object(value) {
      out += "{"
      for (i, key) in m.keys.sorted().enumerated() {
        if i > 0 { out += "," }
        writeString(&out, key)
        out += ":"
        try write(&out, m[key] ?? nil)
      }
      out += "}"
    } else if let a = array(value) {
      out += "["
      for (i, e) in a.enumerated() {
        if i > 0 { out += "," }
        try write(&out, e)
      }
      out += "]"
    } else {
      throw UnencodableValue(reason: "unsupported value: \(type(of: value))")
    }
  }

  /// Formats a float as Go's encoding/json does: plain digits from 1e-6 up to 1e21, otherwise the
  /// shortest mantissa with an exponent such as 1e+21 or 1.5e-7. Swift's description gives the
  /// shortest digits that read back as the same value.
  private static func float<F: BinaryFloatingPoint & CustomStringConvertible>(_ v: F) throws
    -> String
  {
    guard v.isFinite else { throw UnencodableValue(reason: "unsupported value: \(v)") }
    if v == 0 { return v.sign == .minus ? "-0" : "0" }
    let text = "\(v.magnitude)"
    let parts = text.lowercased().split(separator: "e", maxSplits: 1)
    let exponent = parts.count > 1 ? Int(parts[1]) ?? 0 : 0
    let mantissa = parts[0].split(separator: ".", maxSplits: 1)
    let whole = String(mantissa[0])
    let all = whole + (mantissa.count > 1 ? String(mantissa[1]) : "")
    let leading = all.prefix { $0 == "0" }.count
    var digits = String(all.dropFirst(leading))
    while digits.hasSuffix("0") { digits.removeLast() }
    if digits.isEmpty { return "0" }
    // The value is 0.<digits> × 10^point.
    let point = whole.count + exponent - leading
    let sign = v.sign == .minus ? "-" : ""
    let magnitude = Double(v.magnitude)
    if magnitude >= 1e-6, magnitude < 1e21 {
      if point <= 0 { return sign + "0." + String(repeating: "0", count: -point) + digits }
      if point >= digits.count {
        return sign + digits + String(repeating: "0", count: point - digits.count)
      }
      let i = digits.index(digits.startIndex, offsetBy: point)
      return sign + digits[..<i] + "." + digits[i...]
    }
    let e = point - 1
    let head = digits.count == 1 ? digits : "\(digits.first!).\(digits.dropFirst())"
    return "\(sign)\(head)e\(e < 0 ? "-" : "+")\(abs(e))"
  }

  private static func writeString(_ out: inout String, _ s: String) {
    out += "\""
    for scalar in s.unicodeScalars {
      switch scalar {
      case "\"": out += "\\\""
      case "\\": out += "\\\\"
      case "\n": out += "\\n"
      case "\r": out += "\\r"
      case "\t": out += "\\t"
      case "\u{08}": out += "\\b"
      case "\u{0C}": out += "\\f"
      case "\u{2028}": out += "\\u2028"
      case "\u{2029}": out += "\\u2029"
      default:
        if scalar.value < 0x20 {
          out += "\\u" + String(format: "%04x", scalar.value)
        } else {
          out.unicodeScalars.append(scalar)
        }
      }
    }
    out += "\""
  }
}
