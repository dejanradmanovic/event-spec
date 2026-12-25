import EventSpecAnalytics
import EventSpecHTTP
import Foundation

/// One call, encoded when it was made as the JSON of its RudderStack message around its `sentAt`,
/// which is set when the message is sent: `head` ends with `"sentAt":` and `tail` starts with the
/// comma after it. `bytes` is the message's size once `sentAt` is in.
struct RudderStackMessage: Sendable {
  let head: Data
  let tail: Data

  /// The size of a sentAt value as JSON: an ISO 8601 time in quotes.
  static let sentAtBytes = #""2006-01-02T15:04:05.000Z""#.utf8.count

  var bytes: Int { head.count + Self.sentAtBytes + tail.count }

  /// The message's JSON with its sentAt set.
  func json(sentAt: String) -> Data {
    var out = head
    out.append(Data("\"\(sentAt)\"".utf8))
    out.append(tail)
    return out
  }
}

/// Maps messages to RudderStack messages. As RudderStack's own SDKs do, a message carries the
/// call's time as `originalTimestamp` and the send time as `sentAt`, from which RudderStack
/// corrects the time for the sender's clock skew; it sets no `timestamp`, which RudderStack would
/// keep as sent. `properties` and `traits` are set, to an object, only for the calls that carry
/// them; the other optional fields are left out when empty.
enum RudderStackMapper {
  private static let noID = "the call has neither a user ID nor an anonymous ID"

  static func message(_ m: TrackMessage, channel: String) throws -> RudderStackMessage {
    guard !(m.userId.isEmpty && m.anonymousId.isEmpty) else {
      throw RudderStackError.invalidCall(noID)
    }
    var out = try base("track", m.messageId, m.timestamp, m.userId, m.context, channel)
    set(&out, "anonymousId", m.anonymousId)
    set(&out, "event", m.eventName)
    out["properties"] = try coerce(m.properties, path: "properties")
    return try encodeMessage("track", out)
  }

  static func message(_ m: IdentifyMessage, channel: String) throws -> RudderStackMessage {
    guard !(m.userId.isEmpty && m.anonymousId.isEmpty) else {
      throw RudderStackError.invalidCall(noID)
    }
    var out = try base("identify", m.messageId, m.timestamp, m.userId, m.context, channel)
    set(&out, "anonymousId", m.anonymousId)
    out["traits"] = try coerce(m.traits, path: "traits")
    return try encodeMessage("identify", out)
  }

  static func message(_ m: GroupMessage, channel: String) throws -> RudderStackMessage {
    guard !m.groupId.isEmpty else { throw RudderStackError.invalidCall("group needs a group ID") }
    guard !(m.userId.isEmpty && m.anonymousId.isEmpty) else {
      throw RudderStackError.invalidCall(noID)
    }
    var out = try base("group", m.messageId, m.timestamp, m.userId, m.context, channel)
    set(&out, "anonymousId", m.anonymousId)
    set(&out, "groupId", m.groupId)
    out["traits"] = try coerce(m.traits, path: "traits")
    return try encodeMessage("group", out)
  }

  static func message(_ m: PageMessage, channel: String) throws -> RudderStackMessage {
    guard !(m.userId.isEmpty && m.anonymousId.isEmpty) else {
      throw RudderStackError.invalidCall(noID)
    }
    var out = try base("page", m.messageId, m.timestamp, m.userId, m.context, channel)
    set(&out, "anonymousId", m.anonymousId)
    set(&out, "name", m.name)
    out["properties"] = try coerce(m.properties, path: "properties")
    return try encodeMessage("page", out)
  }

  static func message(_ m: AliasMessage, channel: String) throws -> RudderStackMessage {
    guard !m.userId.isEmpty, !m.previousId.isEmpty else {
      throw RudderStackError.invalidCall("alias needs a user ID and a previous ID")
    }
    var out = try base("alias", m.messageId, m.timestamp, m.userId, m.context, channel)
    set(&out, "previousId", m.previousId)
    return try encodeMessage("alias", out)
  }

  private static func base(
    _ type: String, _ messageId: String, _ time: Date, _ userId: String, _ mc: MessageContext,
    _ channel: String
  ) throws -> [String: Any] {
    var out: [String: Any] = [
      "type": type,
      "messageId": messageId.isEmpty ? UUID().uuidString.lowercased() : messageId,
      "channel": channel,
      "originalTimestamp": try timestamp(time),
      "context": try context(mc),
    ]
    set(&out, "userId", userId)
    return out
  }

  private static func set(_ out: inout [String: Any], _ key: String, _ value: String) {
    if !value.isEmpty { out[key] = value }
  }

  /// The call's context in RudderStack's context object, whose keys and sub-keys are the ones the
  /// runtime collects: library, app, device, os, network and screen as they are, then locale,
  /// timezone, userAgent and ip, then the call's extra attributes, which don't replace a key
  /// already set.
  static func context(_ mc: MessageContext) throws -> [String: Any] {
    var out: [String: Any] = [:]
    let maps: [(String, [String: Any?]?)] = [
      ("library", mc.library), ("app", mc.app), ("device", mc.device),
      ("os", mc.os), ("network", mc.network), ("screen", mc.screen),
    ]
    for (key, value) in maps {
      guard let value, !value.isEmpty else { continue }
      out[key] = try coerce(value, path: "context.\(key)")
    }
    let strings: [(String, String?)] = [
      ("locale", mc.locale), ("timezone", mc.timezone),
      ("userAgent", mc.userAgent), ("ip", mc.ipAddress),
    ]
    for (key, value) in strings {
      if let value, !value.isEmpty { out[key] = value }
    }
    for (key, value) in try coerce(mc.extra ?? [:], path: "context") where out[key] == nil {
      out[key] = value
    }
    return out
  }

  /// ISO 8601 in UTC with milliseconds, as 2026-01-01T12:00:00.123Z.
  static func timestamp(_ date: Date) throws -> String {
    let seconds = date.timeIntervalSince1970
    // 0000-01-01T00:00:00Z and 10000-01-01T00:00:00Z.
    guard seconds.isFinite, seconds >= -62_167_219_200, seconds < 253_402_300_800 else {
      throw RudderStackError.unencodableValue(path: "timestamp", type: "Date")
    }
    let formatter = ISO8601DateFormatter()
    formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    return formatter.string(from: date)
  }

  /// Encodes a message around its sentAt and rejects one larger than a message may be. Keys are
  /// written sorted, so the keys before "sentAt" and the keys after it are encoded apart; a
  /// message always has keys on both sides (channel before, type after).
  private static func encodeMessage(_ type: String, _ message: [String: Any]) throws
    -> RudderStackMessage
  {
    let before = message.filter { $0.key < "sentAt" }
    let after = message.filter { $0.key > "sentAt" }
    var head = try encode(before)
    head.removeLast()
    head.append(Data(#","sentAt":"#.utf8))
    var tail = Data(",".utf8)
    tail.append(try encode(after).dropFirst())
    let encoded = RudderStackMessage(head: head, tail: tail)
    guard encoded.bytes <= RudderStackConfig.maxMessageBytes else {
      throw RudderStackError.invalidCall(
        "the \(type) call is \(encoded.bytes) bytes as JSON; "
          + "the most a message may be is \(RudderStackConfig.maxMessageBytes)")
    }
    return encoded
  }

  /// Compact JSON with unescaped slashes, with U+2028 and U+2029 escaped as Go escapes them.
  static func encode(_ payload: Any) throws -> Data {
    let data: Data
    do {
      data = try JSONSerialization.data(
        withJSONObject: payload, options: [.sortedKeys, .withoutEscapingSlashes])
    } catch {
      throw RudderStackError.unencodableValue(path: "message", type: "\(type(of: payload))")
    }
    let text = String(decoding: data, as: UTF8.self)
      .replacingOccurrences(of: "\u{2028}", with: "\\u2028")
      .replacingOccurrences(of: "\u{2029}", with: "\\u2029")
    return Data(text.utf8)
  }

  private static func coerce(_ values: [String: Any?], path: String) throws -> [String: Any] {
    do {
      return try JSONValues.coerce(values, path: path)
    } catch HTTPDeliveryError.unencodableValue(let path, let type) {
      throw RudderStackError.unencodableValue(path: path, type: type)
    }
  }
}
