import EventSpecAnalytics
import Foundation

/// A PostHog ingestion API.
public enum PostHogAPI: String, Sendable {
  /// `/i/v1/analytics/events`, with the project API key in the `Authorization` header. PostHog
  /// reports a result for every event: an event it asks to be retried is sent again, and a dropped
  /// one is reported.
  case captureV1 = "capture_v1"
  /// The legacy `/batch/` endpoint, with the key in the body, for an older self-hosted PostHog.
  case batch
}

/// The PostHog provider's settings. Batching, retry, proxy, rate limit and timeout come from
/// `providerConfig`; its rate limit defaults to 30 requests per second.
public struct PostHogConfig: Sendable, CustomStringConvertible, CustomDebugStringConvertible {
  /// PostHog Cloud's US ingestion host.
  public static let usHost = "https://us.i.posthog.com"
  /// PostHog Cloud's EU ingestion host.
  public static let euHost = "https://eu.i.posthog.com"
  /// The group type group calls identify by default.
  public static let defaultGroupType = "company"

  /// The project API key, which starts with `phc_`.
  public var apiKey: String
  /// The ingestion host: `usHost`, `euHost` or a self-hosted PostHog's URL. A path in it is kept,
  /// so a reverse proxy at `https://example.com/ingest` works too.
  public var host: String
  public var api: PostHogAPI
  /// The PostHog group type a group call identifies, such as `company` or `team`. The group call
  /// carries only the group's ID, so it is set here.
  public var groupType: String
  public var providerConfig: ProviderConfig

  public init(
    apiKey: String,
    host: String = PostHogConfig.usHost,
    api: PostHogAPI = .captureV1,
    groupType: String = PostHogConfig.defaultGroupType,
    providerConfig: ProviderConfig = ProviderConfig()
  ) {
    self.apiKey = apiKey
    self.host = host
    self.api = api
    self.groupType = groupType
    self.providerConfig = providerConfig
  }

  /// The configuration with the API key and the proxy URL redacted.
  public var description: String {
    var parts = [
      "host: \(host.contains("@") ? "<redacted>" : host)", "api: \(api.rawValue)",
      "groupType: \(groupType)", "apiKey: <redacted>",
    ]
    if providerConfig.proxyURL != nil {
      parts.append("proxyURL: <redacted>")
      parts.append("proxyMode: \(providerConfig.proxyMode)")
    }
    return "PostHogConfig(\(parts.joined(separator: ", ")))"
  }

  public var debugDescription: String { description }
}

/// Errors `PostHogProvider` reports. None of them carries the API key or the proxy URL.
public enum PostHogError: Error, Equatable, CustomStringConvertible {
  /// The configuration is invalid; the message names the setting.
  case invalidConfiguration(String)
  /// The call lacks an ID PostHog needs, so it was not queued.
  case invalidCall(String)
  /// PostHog (or the proxy) answered with a status the provider doesn't treat as success, after
  /// any retries.
  case unexpectedStatus(Int, host: String)
  /// The request could not be completed, after any retries.
  case requestFailed(host: String)
  /// A capture v1 response without per-event results: the host is likely not a PostHog ingestion
  /// host.
  case missingResults(host: String)
  /// PostHog dropped events, for the reasons it gave.
  case dropped(count: Int, total: Int, reasons: [String])
  /// Events PostHog kept asking to retry were still not stored after every attempt.
  case notStored(count: Int, attempts: Int)
  /// A value has no JSON representation, such as `NaN` or an arbitrary object.
  case unencodableValue(path: String, type: String)
  /// Several failures in one flush.
  case multiple([PostHogError])

  public var description: String {
    switch self {
    case .invalidConfiguration(let message), .invalidCall(let message):
      return "posthog: \(message)"
    case .unexpectedStatus(let status, let host):
      return "posthog: capture to \(host): HTTP \(status)\(Self.reason(status))"
    case .requestFailed(let host):
      return "posthog: capture to \(host): request failed"
    case .missingResults(let host):
      return "posthog: capture to \(host): the response has no per-event results; "
        + "check that host is a PostHog ingestion host"
    case .dropped(let count, let total, let reasons):
      let why = reasons.isEmpty ? "" : ": " + reasons.joined(separator: ", ")
      return "posthog: PostHog dropped \(count) of \(total) events\(why)"
    case .notStored(let count, let attempts):
      return "posthog: \(count) events were still not stored after \(attempts) attempts"
    case .unencodableValue(let path, let type):
      return "posthog: \(path) holds \(type), which cannot be encoded as JSON"
    case .multiple(let errors):
      return "posthog: \(errors.count) failures: "
        + errors.map(\.description).joined(separator: "; ")
    }
  }

  private static func reason(_ status: Int) -> String {
    switch status {
    case 300..<400: return ": redirects are not followed"
    case 401: return ": PostHog rejected the project API key"
    case 402: return ": the PostHog project is over its billing quota"
    case 413: return ": the request is too large; lower batchSize"
    default: return ""
    }
  }
}
