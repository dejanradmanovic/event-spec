import Foundation

public enum PropertyType: String, Sendable {
  case string, number, integer, boolean, object, array
}

public struct PropertySchema: Sendable {
  public var type: PropertyType
  public var required: Bool
  public var enumValues: [String]?
  public var pattern: String?
  public var minimum: Double?
  public var maximum: Double?

  public init(
    type: PropertyType,
    required: Bool = false,
    enumValues: [String]? = nil,
    pattern: String? = nil,
    minimum: Double? = nil,
    maximum: Double? = nil
  ) {
    self.type = type
    self.required = required
    self.enumValues = enumValues
    self.pattern = pattern
    self.minimum = minimum
    self.maximum = maximum
  }
}

/// How the validation hook treats an event that fails validation. An event spec sets it with
/// `hooks.validation.mode`.
public enum ValidationMode: String, Sendable {
  /// Drop the event with a `ValidationError` (the default).
  case strict
  /// Report the violations to the hook's `onWarn` handler and send the event anyway.
  case warn
}

/// The registered definition of an event, as the validation hook needs it.
public struct EventSchema: Sendable {
  public var eventName: String
  public var status: EventStatus
  public var properties: [String: PropertySchema]
  public var mode: ValidationMode
  /// The spec's `context_properties`: context properties the call's context must carry. A
  /// missing one is a violation. `user_id` and `anonymous_id` are the context's `userId` and
  /// `anonymousId`; any other name is a key of its `attributes`.
  public var contextProperties: [String]

  public init(
    eventName: String,
    status: EventStatus = .active,
    properties: [String: PropertySchema] = [:],
    mode: ValidationMode = .strict,
    contextProperties: [String] = []
  ) {
    self.eventName = eventName
    self.status = status
    self.properties = properties
    self.mode = mode
    self.contextProperties = contextProperties
  }
}

public struct ValidationViolation: Sendable, Equatable {
  public var field: String
  public var message: String
}

/// Thrown by `ValidationHook` when an event's properties do not match its schema.
public struct ValidationError: Error, CustomStringConvertible {
  public let eventName: String
  public let violations: [ValidationViolation]

  public var description: String {
    let msgs = violations.map { $0.field.isEmpty ? $0.message : "\($0.field): \($0.message)" }
    return "event \"\(eventName)\" failed schema validation: \(msgs.joined(separator: "; "))"
  }
}

/// Thrown by `ValidationHook` when the event's status is `deleted`. Dispatch is blocked so a
/// retired event still called somewhere fails loudly instead of losing data.
public struct DeletedEventError: Error, Equatable, CustomStringConvertible {
  public let eventName: String

  public var description: String { "event \"\(eventName)\" is deleted and cannot be dispatched" }
}

/// Validates event properties against the registered schema in the `before` stage, and gates
/// dispatch on lifecycle status:
///
/// - `deleted`: throws `DeletedEventError`
/// - `deprecated`: calls `onDeprecated`, then validates as normal
/// - `draft`, `active`: validates as normal
///
/// Events with no registered schema pass through unchanged. Properties are additional-allowed:
/// keys the schema does not declare are not violations.
public struct ValidationHook: Hook {
  public typealias Lookup = @Sendable (_ eventName: String) -> EventSchema?
  public typealias DeprecationHandler = @Sendable (_ eventName: String) -> Void
  public typealias WarningHandler =
    @Sendable (_ eventName: String, _ violations: [ValidationViolation]) -> Void

  private let lookup: Lookup
  private let onDeprecated: DeprecationHandler?
  private let onWarn: WarningHandler?

  /// `onDeprecated` is optional; without it, deprecation is not reported. `onWarn` receives the
  /// violations of an event whose schema has `mode: .warn`, which is sent anyway; without it,
  /// they are not reported.
  public init(
    lookup: @escaping Lookup,
    onDeprecated: DeprecationHandler? = nil,
    onWarn: WarningHandler? = nil
  ) {
    self.lookup = lookup
    self.onDeprecated = onDeprecated
    self.onWarn = onWarn
  }

  public func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
    guard let schema = lookup(hc.eventName) else { return nil }
    switch schema.status {
    case .deleted: throw DeletedEventError(eventName: hc.eventName)
    case .deprecated: onDeprecated?(hc.eventName)
    case .draft, .active: break
    }
    let violations =
      Self.validate(hc.message.properties, against: schema)
      + Self.missingContext(schema.contextProperties, in: hc.context)
    if violations.isEmpty { return nil }
    if schema.mode == .warn {
      onWarn?(hc.eventName, violations)
      return nil
    }
    throw ValidationError(eventName: hc.eventName, violations: violations)
  }

  /// A violation for each name in `contextProperties`, an event spec's `context_properties`,
  /// that `context` doesn't carry. `user_id` and `anonymous_id` are the context's identity
  /// fields; any other name is a key of its attributes.
  public static func missingContext(_ contextProperties: [String], in context: AnalyticsContext)
    -> [ValidationViolation]
  {
    contextProperties.filter { name in
      switch name {
      case "user_id": return context.userId.isEmpty
      case "anonymous_id": return context.anonymousId.isEmpty
      default:
        guard let entry = context.attributes[name], entry != nil else { return true }
        return false
      }
    }.map {
      ValidationViolation(field: "context.\($0)", message: "required context property is missing")
    }
  }

  static func validate(_ properties: [String: Any?], against schema: EventSchema)
    -> [ValidationViolation]
  {
    var violations: [ValidationViolation] = []
    for (name, prop) in schema.properties.sorted(by: { $0.key < $1.key }) {
      guard let entry = properties[name], let value = entry else {
        if prop.required {
          violations.append(ValidationViolation(field: name, message: "is required"))
        }
        continue
      }
      violations.append(
        contentsOf: check(value, prop).map { ValidationViolation(field: name, message: $0) })
    }
    return violations
  }

  private static func check(_ value: Any, _ prop: PropertySchema) -> [String] {
    guard matches(value, prop.type) else { return ["must be of type \(prop.type.rawValue)"] }
    var errors: [String] = []
    if let allowed = prop.enumValues, !allowed.isEmpty {
      if let s = value as? String, !allowed.contains(s) {
        errors.append("must be one of: \(allowed.joined(separator: ", "))")
      }
    }
    if let pattern = prop.pattern, let s = value as? String {
      if let regex = try? NSRegularExpression(pattern: pattern) {
        let range = NSRange(s.startIndex..., in: s)
        if regex.firstMatch(in: s, range: range) == nil {
          errors.append("must match pattern \(pattern)")
        }
      } else {
        errors.append("schema pattern \(pattern) is not a valid regular expression")
      }
    }
    if let n = number(value) {
      if let min = prop.minimum, n < min { errors.append("must be >= \(min)") }
      if let max = prop.maximum, n > max { errors.append("must be <= \(max)") }
    }
    return errors
  }

  private static func matches(_ value: Any, _ type: PropertyType) -> Bool {
    switch type {
    case .string: return value is String
    case .boolean: return isBoolean(value)
    case .number: return number(value) != nil
    case .integer:
      guard let n = number(value) else { return false }
      return n.rounded() == n
    case .object: return value is [String: Any?] || value is [String: Any]
    case .array: return value is [Any?] || value is [Any]
    }
  }

  /// `value` as an `NSNumber`, only when it actually is one (as `JSONSerialization` produces),
  /// never by bridging a native Swift value.
  private static func nsNumber(_ value: Any) -> NSNumber? {
    Swift.type(of: value) is NSNumber.Type ? value as? NSNumber : nil
  }

  /// Representation-aware: a native `Bool`, or an `NSNumber` that is a boolean (`kCFBoolean*`),
  /// but not an `NSNumber` holding 0 or 1. Plain `value is Bool` cannot tell these apart on
  /// Apple platforms, where every `NSNumber` 0 or 1 bridges to `Bool`.
  private static func isBoolean(_ value: Any) -> Bool {
    if Swift.type(of: value) == Bool.self { return true }
    guard let n = nsNumber(value) else { return false }
    #if canImport(Darwin)
      return CFGetTypeID(n) == CFBooleanGetTypeID()
    #else
      return String(cString: n.objCType) == "c"
    #endif
  }

  /// The numeric value of `value`, or `nil` when it is not a finite number. Booleans are never
  /// numbers; `NaN` and infinities are rejected so they cannot slip past `minimum`/`maximum`.
  private static func number(_ value: Any) -> Double? {
    guard let n = rawNumber(value), n.isFinite else { return nil }
    return n
  }

  private static func rawNumber(_ value: Any) -> Double? {
    if isBoolean(value) { return nil }
    if let n = nsNumber(value) { return n.doubleValue }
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
}
