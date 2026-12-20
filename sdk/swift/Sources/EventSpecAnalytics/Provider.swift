import Foundation

/// The analytics operations a provider natively supports.
public struct ProviderCapabilities: Sendable, Equatable {
  public var track: Bool
  public var identify: Bool
  public var group: Bool
  public var page: Bool
  public var alias: Bool

  public init(
    track: Bool = true,
    identify: Bool = true,
    group: Bool = true,
    page: Bool = true,
    alias: Bool = true
  ) {
    self.track = track
    self.identify = identify
    self.group = group
    self.page = page
    self.alias = alias
  }
}

public struct ProviderMetadata: Sendable, Equatable {
  public var name: String
  public var version: String
  public var capabilities: ProviderCapabilities

  public init(
    name: String,
    version: String,
    capabilities: ProviderCapabilities = ProviderCapabilities()
  ) {
    self.name = name
    self.version = version
    self.capabilities = capabilities
  }
}

/// Errors a provider reports to the runtime.
public enum ProviderError: Error, Equatable {
  /// The vendor API has no equivalent for this operation. Throw this instead of returning
  /// silently, so the caller knows the call was not delivered.
  case unsupportedOperation(AnalyticsOperation)
}

/// Device, app and network context promoted from the merged analytics context's attributes.
///
/// String keys (`ip_address` or `ip`, `user_agent`, `locale`, `timezone`) fill the scalar fields;
/// dictionary keys (`library`, `app`, `device`, `os`, `network`, `screen`) fill the structured
/// fields. Any other key, or a known key holding the wrong type, lands in `extra`.
public struct MessageContext: @unchecked Sendable {
  public var ipAddress: String?
  public var userAgent: String?
  public var locale: String?
  public var timezone: String?
  public var library: [String: Any?]?
  public var app: [String: Any?]?
  public var device: [String: Any?]?
  public var os: [String: Any?]?
  public var network: [String: Any?]?
  public var screen: [String: Any?]?
  public var extra: [String: Any?]?

  public init(
    ipAddress: String? = nil,
    userAgent: String? = nil,
    locale: String? = nil,
    timezone: String? = nil,
    library: [String: Any?]? = nil,
    app: [String: Any?]? = nil,
    device: [String: Any?]? = nil,
    os: [String: Any?]? = nil,
    network: [String: Any?]? = nil,
    screen: [String: Any?]? = nil,
    extra: [String: Any?]? = nil
  ) {
    self.ipAddress = ipAddress
    self.userAgent = userAgent
    self.locale = locale
    self.timezone = timezone
    self.library = library
    self.app = app
    self.device = device
    self.os = os
    self.network = network
    self.screen = screen
    self.extra = extra
  }

  init(attributes: [String: Any?]) {
    var extra: [String: Any?] = [:]
    for (key, value) in attributes {
      switch key {
      case "ip_address":
        if let s = value as? String { ipAddress = s } else { extra[key] = value }
      case "ip":
        // `ip_address` wins when both are present, independent of dictionary order.
        if attributes["ip_address"] != nil {
          extra[key] = value
        } else if let s = value as? String {
          ipAddress = s
        } else {
          extra[key] = value
        }
      case "user_agent":
        if let s = value as? String { userAgent = s } else { extra[key] = value }
      case "locale":
        if let s = value as? String { locale = s } else { extra[key] = value }
      case "timezone":
        if let s = value as? String { timezone = s } else { extra[key] = value }
      case "library":
        if let m = Self.dictionary(value) { library = m } else { extra[key] = value }
      case "app":
        if let m = Self.dictionary(value) { app = m } else { extra[key] = value }
      case "device":
        if let m = Self.dictionary(value) { device = m } else { extra[key] = value }
      case "os":
        if let m = Self.dictionary(value) { os = m } else { extra[key] = value }
      case "network":
        if let m = Self.dictionary(value) { network = m } else { extra[key] = value }
      case "screen":
        if let m = Self.dictionary(value) { screen = m } else { extra[key] = value }
      default:
        extra[key] = value
      }
    }
    if !extra.isEmpty { self.extra = extra }
  }

  private static func dictionary(_ value: Any?) -> [String: Any?]? {
    guard let value else { return nil }
    if let m = value as? [String: Any?] { return m }
    if let m = value as? [String: Any] { return m.mapValues { $0 } }
    return nil
  }
}

/// The fully resolved track payload: context merged and `before` hooks applied.
public struct TrackMessage: @unchecked Sendable {
  public var messageId: String
  public var timestamp: Date
  public var eventName: String
  public var properties: [String: Any?]
  public var userId: String
  public var anonymousId: String
  public var context: MessageContext

  public init(
    messageId: String,
    timestamp: Date,
    eventName: String,
    properties: [String: Any?] = [:],
    userId: String = "",
    anonymousId: String = "",
    context: MessageContext = MessageContext()
  ) {
    self.messageId = messageId
    self.timestamp = timestamp
    self.eventName = eventName
    self.properties = properties
    self.userId = userId
    self.anonymousId = anonymousId
    self.context = context
  }
}

public struct IdentifyMessage: @unchecked Sendable {
  public var messageId: String
  public var timestamp: Date
  public var userId: String
  public var anonymousId: String
  public var traits: [String: Any?]
  public var context: MessageContext

  public init(
    messageId: String,
    timestamp: Date,
    userId: String,
    anonymousId: String = "",
    traits: [String: Any?] = [:],
    context: MessageContext = MessageContext()
  ) {
    self.messageId = messageId
    self.timestamp = timestamp
    self.userId = userId
    self.anonymousId = anonymousId
    self.traits = traits
    self.context = context
  }
}

public struct GroupMessage: @unchecked Sendable {
  public var messageId: String
  public var timestamp: Date
  public var userId: String
  public var anonymousId: String
  public var groupId: String
  public var traits: [String: Any?]
  public var context: MessageContext

  public init(
    messageId: String,
    timestamp: Date,
    userId: String = "",
    anonymousId: String = "",
    groupId: String,
    traits: [String: Any?] = [:],
    context: MessageContext = MessageContext()
  ) {
    self.messageId = messageId
    self.timestamp = timestamp
    self.userId = userId
    self.anonymousId = anonymousId
    self.groupId = groupId
    self.traits = traits
    self.context = context
  }
}

public struct PageMessage: @unchecked Sendable {
  public var messageId: String
  public var timestamp: Date
  public var userId: String
  public var anonymousId: String
  public var name: String
  public var properties: [String: Any?]
  public var context: MessageContext

  public init(
    messageId: String,
    timestamp: Date,
    userId: String = "",
    anonymousId: String = "",
    name: String,
    properties: [String: Any?] = [:],
    context: MessageContext = MessageContext()
  ) {
    self.messageId = messageId
    self.timestamp = timestamp
    self.userId = userId
    self.anonymousId = anonymousId
    self.name = name
    self.properties = properties
    self.context = context
  }
}

public struct AliasMessage: Sendable {
  public var messageId: String
  public var timestamp: Date
  public var userId: String
  public var previousId: String
  public var context: MessageContext

  public init(
    messageId: String,
    timestamp: Date,
    userId: String,
    previousId: String,
    context: MessageContext = MessageContext()
  ) {
    self.messageId = messageId
    self.timestamp = timestamp
    self.userId = userId
    self.previousId = previousId
    self.context = context
  }
}

/// The stable contract between the runtime and a vendor adapter.
///
/// Operations the vendor cannot perform throw `ProviderError.unsupportedOperation` rather than
/// returning silently; the runtime records that as a failed result for the provider.
public protocol Provider: Sendable {
  var metadata: ProviderMetadata { get }

  /// Provider-level hooks, appended after global and client hooks.
  var hooks: [any Hook] { get }

  func track(_ message: TrackMessage) async throws
  func identify(_ message: IdentifyMessage) async throws
  func group(_ message: GroupMessage) async throws
  func page(_ message: PageMessage) async throws
  func alias(_ message: AliasMessage) async throws

  func flush() async throws
  func shutdown() async throws
}

extension Provider {
  public var hooks: [any Hook] { [] }
}
