import EventSpecAnalytics
import Foundation

/// The Measurement Protocol host a provider sends to.
public enum GA4Region: String, Sendable {
  /// www.google-analytics.com.
  case global
  /// region1.google-analytics.com, so the data is collected in the EU.
  case eu
}

/// The GA4 provider's settings. Batching, retry, proxy, rate limit and timeout come from
/// `providerConfig`; its rate limit defaults to 30 requests per second.
///
/// Exactly one of `measurementID` and `firebaseAppID` is required: `measurementID` for a web data
/// stream, `firebaseAppID` for an app data stream.
public struct GA4Config: Sendable, CustomStringConvertible, CustomDebugStringConvertible {
  // Measurement Protocol limits. A call that breaks one fails when it is made, since GA4 accepts
  // such a request and drops the data without saying so.

  /// The most events one request may carry.
  public static let maxEventsPerRequest = 25
  /// The most parameters one event may carry.
  public static let maxParams = 25
  /// The most user properties one request may carry.
  public static let maxUserProperties = 25
  /// The largest request body the provider sends, in bytes: GA4 takes bodies under 130 kB.
  public static let maxRequestBytes = 130_000 - 1
  /// The longest a parameter sent as JSON may be, in characters: GA4's parameter value limit for a
  /// standard property.
  public static let maxValueLength = 100
  /// The limit for a Google Analytics 360 property.
  public static let maxValueLength360 = 500
  /// How many users' identify traits the provider keeps. When a new user would exceed it, the user
  /// identified or seen longest ago is forgotten.
  public static let maxRememberedUsers = 10_000

  /// The data stream's Measurement Protocol API secret.
  public var apiKey: String
  /// A web data stream's measurement ID, such as G-XXXXXXXXXX. Each event's anonymous ID is sent
  /// as its client_id.
  public var measurementID: String
  /// An app data stream's Firebase app ID. Each event's anonymous ID is sent as its
  /// app_instance_id: the ID the Firebase SDK gives the app installation.
  public var firebaseAppID: String
  public var region: GA4Region
  /// Sends every request to the validation server, /debug/mp/collect, which reports what GA4
  /// would reject. A request it finds a problem in fails with GA4's messages. Events sent there
  /// don't appear in reports.
  public var debug: Bool
  /// For a Google Analytics 360 property: a parameter sent as JSON may then be up to
  /// `maxValueLength360` characters instead of `maxValueLength`.
  public var analytics360: Bool
  /// Makes identify throw `ProviderError.unsupportedOperation`. By default identify keeps the
  /// user's traits and sends them as user_properties with that user's later events, since the
  /// Measurement Protocol has no call that only sets user properties.
  public var disableIdentifyUserProperties: Bool
  public var providerConfig: ProviderConfig

  public init(
    apiKey: String,
    measurementID: String = "",
    firebaseAppID: String = "",
    region: GA4Region = .global,
    debug: Bool = false,
    analytics360: Bool = false,
    disableIdentifyUserProperties: Bool = false,
    providerConfig: ProviderConfig = ProviderConfig()
  ) {
    self.apiKey = apiKey
    self.measurementID = measurementID
    self.firebaseAppID = firebaseAppID
    self.region = region
    self.debug = debug
    self.analytics360 = analytics360
    self.disableIdentifyUserProperties = disableIdentifyUserProperties
    self.providerConfig = providerConfig
  }

  /// The configuration with the API secret and the proxy URL redacted.
  public var description: String {
    var parts: [String] = []
    if !measurementID.isEmpty { parts.append("measurementID: \(measurementID)") }
    if !firebaseAppID.isEmpty { parts.append("firebaseAppID: \(firebaseAppID)") }
    parts.append("region: \(region.rawValue)")
    if debug { parts.append("debug: true") }
    if analytics360 { parts.append("analytics360: true") }
    if disableIdentifyUserProperties { parts.append("disableIdentifyUserProperties: true") }
    parts.append("apiKey: <redacted>")
    if providerConfig.proxyURL != nil {
      parts.append("proxyURL: <redacted>")
      parts.append("proxyMode: \(providerConfig.proxyMode)")
    }
    return "GA4Config(\(parts.joined(separator: ", ")))"
  }

  public var debugDescription: String { description }
}

/// Errors `GA4Provider` reports. None of them carries the API secret or the proxy URL.
public enum GA4Error: Error, Equatable, CustomStringConvertible {
  /// The configuration is invalid; the message names the setting.
  case invalidConfiguration(String)
  /// GA4 would drop the call, or it is larger than a request may be, so it was not queued.
  case invalidCall(String)
  /// GA4 (or the proxy) answered with a status the provider doesn't treat as success, after any
  /// retries. `label` names the request, such as `1 event to www.google-analytics.com`.
  case unexpectedStatus(Int, label: String)
  /// The request could not be completed, after any retries.
  case requestFailed(label: String)
  /// The validation server reported problems in the request (debug mode only).
  case validation(label: String, messages: String)
  /// Several failed requests in one flush.
  case multiple([GA4Error])

  public var description: String {
    switch self {
    case .invalidConfiguration(let message), .invalidCall(let message):
      return "ga4: \(message)"
    case .unexpectedStatus(let status, let label):
      let reason = (300..<400).contains(status) ? ": redirects are not followed" : ""
      return "ga4: \(label): HTTP \(status)\(reason)"
    case .requestFailed(let label):
      return "ga4: \(label): request failed"
    case .validation(let label, let messages):
      return "ga4: \(label): the validation server reports \(messages)"
    case .multiple(let errors):
      return "ga4: \(errors.count) requests failed: "
        + errors.map(\.description).joined(separator: "; ")
    }
  }
}
