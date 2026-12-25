import EventSpecAnalytics
import Foundation

/// The Mixpanel API that track calls go to.
public enum MixpanelAPI: String, Sendable {
  /// `/track`, the API Mixpanel's own client SDKs use: the project token in each event and no
  /// `Authorization` header, as a form post. Mixpanel drops `/track` events more than 5 days old.
  case track
  /// `/import`, for servers: authenticated with the project token or a service account. It takes
  /// events of any age, and reports the ones it rejects.
  case `import`
}

/// A Mixpanel service account with access to the project.
public struct MixpanelServiceAccount: Sendable, Equatable, CustomStringConvertible,
  CustomDebugStringConvertible
{
  public var username: String
  public var secret: String
  /// The Mixpanel project's ID, which `/import` needs with a service account.
  public var projectID: String

  public init(username: String, secret: String, projectID: String) {
    self.username = username
    self.secret = secret
    self.projectID = projectID
  }

  /// The service account with the secret redacted.
  public var description: String {
    "MixpanelServiceAccount(username: \(username), secret: <redacted>, projectID: \(projectID))"
  }

  public var debugDescription: String { description }
}

/// The Mixpanel provider's settings. Batching, retry, proxy, rate limit and timeout come from
/// `providerConfig`; its rate limit defaults to 30 requests per second.
public struct MixpanelConfig: Sendable, CustomStringConvertible, CustomDebugStringConvertible {
  /// Mixpanel's US API host.
  public static let usHost = "https://api.mixpanel.com"
  /// Mixpanel's EU API host.
  public static let euHost = "https://api-eu.mixpanel.com"
  /// Mixpanel's India API host.
  public static let inHost = "https://api-in.mixpanel.com"
  /// The group key group calls identify by default.
  public static let defaultGroupKey = "company"

  /// The project token.
  public var apiKey: String
  /// The API host for the project's data residency region: `usHost`, `euHost` or `inHost`. A path
  /// in it is kept, so a reverse proxy at `https://example.com/mixpanel` works too.
  public var host: String
  /// Where track calls go. Defaults to `.track`, or to `.import` with a service account.
  public var api: MixpanelAPI?
  /// A service account that authenticates `/import` instead of the project token. It needs
  /// `.import`: never ship it in an app. The profile APIs always use the project token.
  public var serviceAccount: MixpanelServiceAccount?
  /// The Mixpanel group key a group call identifies, such as `company`. The group call carries
  /// only the group's ID, so it is set here.
  public var groupKey: String
  public var providerConfig: ProviderConfig

  public init(
    apiKey: String,
    host: String = MixpanelConfig.usHost,
    api: MixpanelAPI? = nil,
    serviceAccount: MixpanelServiceAccount? = nil,
    groupKey: String = MixpanelConfig.defaultGroupKey,
    providerConfig: ProviderConfig = ProviderConfig()
  ) {
    self.apiKey = apiKey
    self.host = host
    self.api = api
    self.serviceAccount = serviceAccount
    self.groupKey = groupKey
    self.providerConfig = providerConfig
  }

  /// The configuration with the token, the service account's secret and the proxy URL redacted.
  public var description: String {
    var parts = ["host: \(host.contains("@") ? "<redacted>" : host)"]
    if let api { parts.append("api: \(api.rawValue)") }
    parts.append("groupKey: \(groupKey)")
    parts.append("apiKey: <redacted>")
    if let serviceAccount { parts.append("serviceAccount: \(serviceAccount)") }
    if providerConfig.proxyURL != nil {
      parts.append("proxyURL: <redacted>")
      parts.append("proxyMode: \(providerConfig.proxyMode)")
    }
    return "MixpanelConfig(\(parts.joined(separator: ", ")))"
  }

  public var debugDescription: String { description }
}

/// Errors `MixpanelProvider` reports. None of them carries the token, the service account's
/// secret or the proxy URL.
public enum MixpanelError: Error, Equatable, CustomStringConvertible {
  /// The configuration is invalid; the message names the setting.
  case invalidConfiguration(String)
  /// The call lacks an ID Mixpanel needs, so it was not queued.
  case invalidCall(String)
  /// Mixpanel (or the proxy) answered with a status the provider doesn't treat as success, after
  /// any retries. `label` names the request, such as `events to https://api.mixpanel.com`.
  case unexpectedStatus(Int, label: String)
  /// The request could not be completed, after any retries.
  case requestFailed(label: String)
  /// A response that isn't Mixpanel's: the host is likely not a Mixpanel API host.
  case unexpectedResponse(label: String)
  /// Mixpanel answered but did not take the events or updates, for the reason it gave.
  case rejected(label: String, what: String, reason: String)
  /// The import API stored the valid events of a request and rejected the others, for the
  /// reasons it gave.
  case rejectedEvents(count: Int, total: Int, reasons: [String])
  /// A value has no JSON representation, such as `NaN` or an arbitrary object.
  case unencodableValue(path: String, type: String)
  /// Several failed requests in one flush.
  case multiple([MixpanelError])

  public var description: String {
    switch self {
    case .invalidConfiguration(let message), .invalidCall(let message):
      return "mixpanel: \(message)"
    case .unexpectedStatus(let status, let label):
      return "mixpanel: \(label): HTTP \(status)\(Self.reason(status))"
    case .requestFailed(let label):
      return "mixpanel: \(label): request failed"
    case .unexpectedResponse(let label):
      return "mixpanel: \(label): unexpected response; check that host is a Mixpanel API host"
    case .rejected(let label, let what, let reason):
      return "mixpanel: \(label): Mixpanel rejected the \(what): \(reason)"
    case .rejectedEvents(let count, let total, let reasons):
      return "mixpanel: Mixpanel rejected \(count) of \(total) events: "
        + reasons.joined(separator: "; ")
    case .unencodableValue(let path, let type):
      return "mixpanel: \(path) holds \(type), which cannot be encoded as JSON"
    case .multiple(let errors):
      return "mixpanel: \(errors.count) requests failed: "
        + errors.map(\.description).joined(separator: "; ")
    }
  }

  private static func reason(_ status: Int) -> String {
    switch status {
    case 300..<400: return ": redirects are not followed"
    case 401:
      return ": Mixpanel rejected the credentials; check the project token or service account"
    case 403:
      return ": Mixpanel refused the request; check that host is the project's region "
        + "and that the service account can reach the project"
    case 413: return ": the request is too large; lower batchSize"
    default: return ""
    }
  }
}
