import EventSpecAnalytics
import EventSpecHTTP
import Foundation

/// One call, mapped when it was made: an event, or a user or group profile update, or both for a
/// group call with a user. The payloads hold only strings, numbers, booleans, `NSNull`, and fresh
/// arrays and dictionaries of those, none of which is shared or mutated afterwards.
struct MixpanelCall: @unchecked Sendable {
  var event: [String: Any]?
  var profile: [String: Any]?
  var group: [String: Any]?
}

/// Maps messages to Mixpanel events and profile updates. For `/track`, each event carries the
/// token.
struct MixpanelMapper: Sendable {
  let token: String
  let groupKey: String
  let api: MixpanelAPI

  func call(_ m: TrackMessage) throws -> MixpanelCall {
    var props = try properties(m.properties, m.context)
    props["time"] = milliseconds(m.timestamp)
    props["distinct_id"] = m.userId.isEmpty ? m.anonymousId : m.userId
    props["$insert_id"] = insertID(m.messageId)
    // Simplified ID Merge links the anonymous and the identified user through these.
    if !m.userId.isEmpty { props["$user_id"] = m.userId }
    if !m.anonymousId.isEmpty { props["$device_id"] = m.anonymousId }
    if api == .track { props["token"] = token }
    return MixpanelCall(event: ["event": m.eventName, "properties": props])
  }

  func call(_ m: IdentifyMessage) throws -> MixpanelCall {
    guard !m.userId.isEmpty else { throw MixpanelError.invalidCall("identify needs a user ID") }
    return MixpanelCall(profile: [
      "$token": token, "$distinct_id": m.userId, "$set": try coerce(m.traits, path: "traits"),
    ])
  }

  func call(_ m: GroupMessage) throws -> MixpanelCall {
    guard !m.groupId.isEmpty else { throw MixpanelError.invalidCall("group needs a group ID") }
    var call = MixpanelCall(group: [
      "$token": token, "$group_key": groupKey, "$group_id": m.groupId,
      "$set": try coerce(m.traits, path: "traits"),
    ])
    if !m.userId.isEmpty {
      // Makes the user a member of the group, as Mixpanel's own SDKs do.
      call.profile = [
        "$token": token, "$distinct_id": m.userId, "$union": [groupKey: [m.groupId]],
      ]
    }
    return call
  }

  /// The call's properties, then its context as Mixpanel's default properties, then its extra
  /// attributes as they are. A property the call sets keeps its value: the client has already
  /// resolved it by the event's property priority.
  private func properties(_ props: [String: Any?], _ mc: MessageContext) throws -> [String: Any] {
    var out = try coerce(props, path: "properties")
    // Without one, /import would place the event at the sender's address: a server's. /track
    // places it at the request's address, which in an app is the user's.
    var ip: String? = mc.ipAddress
    if ip?.isEmpty ?? true { ip = api == .import ? "0" : nil }
    let standard: [(String, Any?)] = [
      ("mp_lib", mc.library?["name"] ?? nil),
      ("$lib_version", mc.library?["version"] ?? nil),
      ("$app_version_string", mc.app?["version"] ?? nil),
      ("$app_build_number", mc.app?["build"] ?? nil),
      ("$manufacturer", mc.device?["manufacturer"] ?? nil),
      ("$model", mc.device?["model"] ?? nil),
      ("$device", mc.device?["name"] ?? nil),
      ("$os", mc.os?["name"] ?? nil),
      ("$os_version", mc.os?["version"] ?? nil),
      ("$screen_width", mc.screen?["width"] ?? nil),
      ("$screen_height", mc.screen?["height"] ?? nil),
      ("$wifi", mc.network?["wifi"] ?? nil),
      ("$carrier", mc.network?["carrier"] ?? nil),
      ("$mp_user_agent", mc.userAgent),
      ("ip", ip),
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

  /// Milliseconds since the Unix epoch, rounded: a `Date` is a binary fraction of a second, so
  /// 12:00:00.123 may be stored as a hair under it.
  private func milliseconds(_ date: Date) -> Int64 {
    let ms = (date.timeIntervalSince1970 * 1000).rounded()
    guard ms.isFinite, abs(ms) < 9.2e18 else { return 0 }
    return Int64(ms)
  }

  /// Compact JSON with unescaped slashes, with U+2028 and U+2029 escaped as Go escapes them.
  static func encode(_ payload: Any) throws -> Data {
    let data: Data
    do {
      data = try JSONSerialization.data(
        withJSONObject: payload, options: [.sortedKeys, .withoutEscapingSlashes])
    } catch {
      throw MixpanelError.unencodableValue(path: "batch", type: "\(type(of: payload))")
    }
    let text = String(decoding: data, as: UTF8.self)
      .replacingOccurrences(of: "\u{2028}", with: "\\u2028")
      .replacingOccurrences(of: "\u{2029}", with: "\\u2029")
    return Data(text.utf8)
  }

  private func coerce(_ values: [String: Any?], path: String) throws -> [String: Any] {
    do {
      return try JSONValues.coerce(values, path: path)
    } catch HTTPDeliveryError.unencodableValue(let path, let type) {
      throw MixpanelError.unencodableValue(path: path, type: type)
    }
  }

  private func coerce(_ value: Any, path: String) throws -> Any {
    do {
      return try JSONValues.coerce(value, path: path)
    } catch HTTPDeliveryError.unencodableValue(let path, let type) {
      throw MixpanelError.unencodableValue(path: path, type: type)
    }
  }
}
