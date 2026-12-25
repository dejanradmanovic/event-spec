import EventSpecAnalytics
import Foundation

/// A call waiting in the queue.
enum GA4Call: @unchecked Sendable {
  case track(TrackMessage)
  case page(PageMessage)
  /// The user's key and the traits as GA4 gets them.
  case identify(key: String, traits: [String: Any])
}

/// The part of a request that is the same for every event in it, so events are batched by it.
struct GA4Head: @unchecked Sendable {
  var clientID: String?
  var appInstanceID: String?
  var userID: String?
  var ipOverride: String?
  var userProperties: [String: Any]?

  /// The request's JSON with `events`, each already encoded, in the Go provider's key order.
  func body(_ events: [String]) throws -> String {
    var out = "{"
    func field(_ key: String, _ value: Any?) throws {
      guard let value else { return }
      out += "\"\(key)\":" + (try GA4JSON.encode(value)) + ","
    }
    try field("client_id", clientID)
    try field("app_instance_id", appInstanceID)
    try field("user_id", userID)
    try field("ip_override", ipOverride)
    try field("user_properties", userProperties?.mapValues { ["value": $0] as [String: Any] })
    out += "\"events\":[" + events.joined(separator: ",") + "]}"
    return out
  }
}

/// Maps calls to Measurement Protocol events and checks what GA4 would drop.
enum GA4Mapper {
  private static let maxNameLength = 40
  private static let maxUserPropertyNameLength = 24
  private static let maxUserPropertyValueLength = 36

  /// The event names GA4 reserves.
  private static let reservedEvents: Set<String> = [
    "ad_activeview", "ad_click", "ad_exposure", "ad_query", "ad_reward", "adunit_exposure",
    "app_clear_data", "app_exception", "app_install", "app_remove", "app_store_refund",
    "app_update", "app_upgrade", "dynamic_link_app_open", "dynamic_link_app_update",
    "dynamic_link_first_open", "error", "firebase_campaign", "firebase_in_app_message_action",
    "firebase_in_app_message_dismiss", "firebase_in_app_message_impression", "first_open",
    "first_visit", "notification_dismiss", "notification_foreground", "notification_open",
    "notification_receive", "notification_send", "os_update", "session_start", "user_engagement",
  ]

  /// Event names allowed only for app data streams.
  private static let appOnlyEvents: Set<String> = [
    "ad_impression", "in_app_purchase", "screen_view",
  ]

  /// The prefixes GA4 reserves. A leading underscore is reserved too, which the name check already
  /// rules out.
  private static let reservedPrefixes = ["firebase_", "ga_", "google_"]

  private static let reservedUserProperties: Set<String> = [
    "first_open_time", "first_visit_time", "last_deep_link_referrer", "user_id",
    "first_open_after_install",
  ]

  /// Converts a track or page call to its request head and encoded event, and throws
  /// `GA4Error.invalidCall` for one GA4 would drop. `web` is whether the stream is a web data
  /// stream; `maxValue` is the longest a nested value's JSON may be.
  static func map(_ call: GA4Call, web: Bool, maxValue: Int) throws -> (GA4Head, String) {
    let op: String
    let name: String
    let props: [String: Any?]
    let userID: String
    let anonymousID: String
    let context: MessageContext
    let time: Date
    switch call {
    case .page(let m):
      op = "page"
      name = "page_view"
      userID = m.userId
      anonymousID = m.anonymousId
      context = m.context
      time = m.timestamp
      // url, referrer and title are renamed, replacing a property of the new name.
      let renames = ["url": "page_location", "referrer": "page_referrer", "title": "page_title"]
      var params: [String: Any?] = [:]
      for (k, v) in m.properties where renames[k] == nil { params[k] = v }
      for (from, to) in renames {
        if let v = m.properties[from] { params[to] = v }
      }
      if !m.name.isEmpty { params["page_title"] = m.name }
      props = params
    case .track(let m):
      op = "track"
      name = m.eventName
      userID = m.userId
      anonymousID = m.anonymousId
      context = m.context
      time = m.timestamp
      props = m.properties
      try checkEventName(name, web: web)
    case .identify:
      throw GA4Error.invalidCall("an identify call has no event")
    }
    guard !anonymousID.isEmpty else {
      throw GA4Error.invalidCall(
        "the \(op) call has no anonymous ID; GA4 needs one as the \(web ? "client_id" : "app_instance_id")"
      )
    }
    var head = GA4Head()
    if web { head.clientID = anonymousID } else { head.appInstanceID = anonymousID }
    if !userID.isEmpty { head.userID = userID }
    if let ip = context.ipAddress, !ip.isEmpty { head.ipOverride = ip }
    var event: [String: Any] = ["name": name, "timestamp_micros": micros(time)]
    if let params = try checkParams(op, props, maxValue: maxValue) { event["params"] = params }
    return (head, try encode(event))
  }

  private static func micros(_ date: Date) -> Int64 {
    let us = (date.timeIntervalSince1970 * 1_000_000).rounded()
    guard us.isFinite, abs(us) < 9e18 else { return 0 }
    return Int64(us)
  }

  static func encode(_ value: Any) throws -> String {
    do {
      return try GA4JSON.encode(value)
    } catch let e as UnencodableValue {
      throw GA4Error.invalidCall("encode: \(e.reason)")
    }
  }

  private static func checkEventName(_ name: String, web: Bool) throws {
    try checkName("event name", name, maxNameLength)
    if reservedEvents.contains(name) {
      throw GA4Error.invalidCall("the event name \"\(name)\" is reserved by GA4")
    }
    if web, appOnlyEvents.contains(name) {
      throw GA4Error.invalidCall("the event \"\(name)\" is only allowed for app data streams")
    }
  }

  /// Throws for a name GA4 would drop: too long, or not a letter followed by letters, digits and
  /// underscores.
  private static func checkName(_ what: String, _ name: String, _ maxLength: Int) throws {
    let length = name.unicodeScalars.count
    guard length <= maxLength else {
      throw GA4Error.invalidCall(
        "the \(what) \"\(name)\" is \(length) characters; GA4 takes at most \(maxLength)")
    }
    let scalars = Array(name.unicodeScalars)
    func letter(_ c: Unicode.Scalar) -> Bool { ("a"..."z").contains(c) || ("A"..."Z").contains(c) }
    func rest(_ c: Unicode.Scalar) -> Bool { letter(c) || ("0"..."9").contains(c) || c == "_" }
    guard let first = scalars.first, letter(first), scalars.dropFirst().allSatisfy(rest) else {
      throw GA4Error.invalidCall(
        "the \(what) \"\(name)\" must start with a letter and hold only letters, digits and underscores"
      )
    }
  }

  private static func reservedPrefix(_ name: String) -> Bool {
    reservedPrefixes.contains { name.hasPrefix($0) }
  }

  /// Checks an event's parameters and returns them as GA4 gets them: without the nil ones, which
  /// carry nothing, and with each object or array other than items as its JSON, a string of at
  /// most `maxValue` characters. Returns nil when none are left.
  private static func checkParams(_ op: String, _ params: [String: Any?], maxValue: Int) throws
    -> [String: Any]?
  {
    var out: [String: Any] = [:]
    for key in params.keys.sorted() {
      guard let v = GA4JSON.unwrap(params[key] ?? nil), !(v is NSNull) else { continue }
      try checkName("parameter name", key, maxNameLength)
      if reservedPrefix(key) || key == "firebase_conversion" {
        throw GA4Error.invalidCall("the parameter name \"\(key)\" is reserved by GA4")
      }
      out[key] =
        key == "items"
        ? try checkItems(op, v, maxValue: maxValue)
        : try paramValue("the \(op) call's parameter \"\(key)\"", v, maxValue: maxValue)
    }
    guard out.count <= GA4Config.maxParams else {
      throw GA4Error.invalidCall(
        "the \(op) call has \(out.count) parameters; GA4 takes at most \(GA4Config.maxParams)")
    }
    return out.isEmpty ? nil : out
  }

  /// Checks an ecommerce items array: objects whose values are strings, numbers and booleans, or
  /// nested values sent as their JSON.
  private static func checkItems(_ op: String, _ v: Any, maxValue: Int) throws -> [[String: Any]] {
    guard let list = GA4JSON.array(v) else {
      throw GA4Error.invalidCall(
        "the \(op) call's items parameter is \(kind(v)); GA4 takes an array of objects")
    }
    return try list.enumerated().map { i, raw in
      guard let unwrapped = GA4JSON.unwrap(raw), let item = GA4JSON.object(unwrapped) else {
        throw GA4Error.invalidCall(
          "the \(op) call's items[\(i)] is \(kind(GA4JSON.unwrap(raw))); GA4 takes an object")
      }
      var clean: [String: Any] = [:]
      for key in item.keys.sorted() {
        guard let iv = GA4JSON.unwrap(item[key] ?? nil), !(iv is NSNull) else { continue }
        try checkName("item parameter name", key, maxNameLength)
        clean[key] = try paramValue("the \(op) call's items[\(i)].\(key)", iv, maxValue: maxValue)
      }
      return clean
    }
  }

  /// Checks identify traits as GA4 user properties and returns them as GA4 gets them: without the
  /// nil ones, a boolean as "true" or "false", and an object or array as its JSON. GA4 takes only
  /// strings and numbers, a string of at most 36 characters.
  static func userProperties(_ traits: [String: Any?]) throws -> [String: Any] {
    var out: [String: Any] = [:]
    for key in traits.keys.sorted() {
      guard var v = GA4JSON.unwrap(traits[key] ?? nil), !(v is NSNull) else { continue }
      try checkName("user property name", key, maxUserPropertyNameLength)
      if reservedUserProperties.contains(key) || reservedPrefix(key) {
        throw GA4Error.invalidCall("the user property name \"\(key)\" is reserved by GA4")
      }
      if GA4JSON.isBoolean(v) {
        v = (v as? Bool ?? (v as? NSNumber)?.boolValue ?? false) ? "true" : "false"
      } else if nested(v) {
        do {
          v = try GA4JSON.encode(v)
        } catch let e as UnencodableValue {
          throw GA4Error.invalidCall(
            "the user property \"\(key)\" can't be sent as JSON: \(e.reason)")
        }
      } else if !(try scalar(v, "the user property \"\(key)\"")) {
        throw GA4Error.invalidCall(
          "the user property \"\(key)\" is \(kind(v)); GA4 takes a string or a number")
      }
      if let s = v as? String, s.unicodeScalars.count > maxUserPropertyValueLength {
        throw GA4Error.invalidCall(
          "the user property \"\(key)\" is \(s.unicodeScalars.count) characters; GA4 takes at most \(maxUserPropertyValueLength)"
        )
      }
      out[key] = v
    }
    return out
  }

  /// Returns `v` as a parameter value: a string, a boolean or a number as it is, and an object or
  /// array as its JSON, which must be at most `maxValue` characters. `what` names the value in
  /// errors.
  private static func paramValue(_ what: String, _ v: Any, maxValue: Int) throws -> Any {
    if try scalar(v, what) { return v }
    guard nested(v) else {
      throw GA4Error.invalidCall("\(what) is \(kind(v)); GA4 takes strings, numbers and booleans")
    }
    let s: String
    do {
      s = try GA4JSON.encode(v)
    } catch let e as UnencodableValue {
      throw GA4Error.invalidCall("\(what) can't be sent as JSON: \(e.reason)")
    }
    let n = s.unicodeScalars.count
    guard n <= maxValue else {
      throw GA4Error.invalidCall(
        "\(what) is \(n) characters as JSON; GA4 takes at most \(maxValue). "
          + "Send its fields as parameters of their own with dotted paths in provider_overrides")
    }
    return s
  }

  /// Whether `v` is an object or an array, which GA4 gets as its JSON.
  private static func nested(_ v: Any) -> Bool {
    GA4JSON.object(v) != nil || GA4JSON.array(v) != nil
  }

  /// Whether `v` is a string, a boolean or a number. Throws for a number that isn't finite.
  private static func scalar(_ v: Any, _ what: String) throws -> Bool {
    if v is String || GA4JSON.isBoolean(v) { return true }
    do {
      return try GA4JSON.number(v) != nil
    } catch {
      throw GA4Error.invalidCall("\(what) is not a finite number")
    }
  }

  static func kind(_ v: Any?) -> String {
    guard let v else { return "null" }
    if GA4JSON.object(v) != nil { return "an object" }
    if GA4JSON.array(v) != nil { return "an array" }
    if (try? GA4JSON.number(v)) != nil { return "a number" }
    return "a \(type(of: v))"
  }
}
