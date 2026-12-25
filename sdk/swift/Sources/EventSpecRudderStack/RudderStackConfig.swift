import EventSpecAnalytics
import Foundation

/// The RudderStack provider's settings. Batching, retry, proxy, rate limit and timeout come from
/// `providerConfig`; its rate limit defaults to 30 requests per second.
public struct RudderStackConfig: Sendable, CustomStringConvertible, CustomDebugStringConvertible {
  /// The channel every message carries by default: the value RudderStack's server SDKs send.
  public static let defaultChannel = "server"
  /// The largest message the provider sends, encoded as JSON, in bytes: the limit RudderStack's
  /// own SDKs keep to. A larger call is rejected when it is made.
  public static let maxMessageBytes = 32 * 1024
  /// The largest request body the provider sends, in bytes: the limit RudderStack's own SDKs keep
  /// to. A batch that would exceed it is split.
  public static let maxRequestBytes = 500 * 1024

  /// The source's write key.
  public var apiKey: String
  /// The URL of the workspace's data plane, which RudderStack shows on the Connections page, or of
  /// a self-hosted rudder-server. Required. A path in it is kept, so a reverse proxy at
  /// `https://example.com/rudderstack` works too.
  public var dataPlaneURL: String
  /// The channel every message carries, such as `server`, `web` or `mobile`.
  public var channel: String
  public var providerConfig: ProviderConfig

  public init(
    apiKey: String,
    dataPlaneURL: String,
    channel: String = RudderStackConfig.defaultChannel,
    providerConfig: ProviderConfig = ProviderConfig()
  ) {
    self.apiKey = apiKey
    self.dataPlaneURL = dataPlaneURL
    self.channel = channel
    self.providerConfig = providerConfig
  }

  /// The configuration with the write key and the proxy URL redacted.
  public var description: String {
    var parts = [
      "dataPlaneURL: \(dataPlaneURL.contains("@") ? "<redacted>" : dataPlaneURL)",
      "channel: \(channel)", "apiKey: <redacted>",
    ]
    if providerConfig.proxyURL != nil {
      parts.append("proxyURL: <redacted>")
      parts.append("proxyMode: \(providerConfig.proxyMode)")
    }
    return "RudderStackConfig(\(parts.joined(separator: ", ")))"
  }

  public var debugDescription: String { description }
}

/// Errors `RudderStackProvider` reports. None of them carries the write key or the proxy URL.
public enum RudderStackError: Error, Equatable, CustomStringConvertible {
  /// The configuration is invalid; the message names the setting.
  case invalidConfiguration(String)
  /// The call lacks an ID RudderStack needs, or is larger than a message may be, so it was not
  /// queued.
  case invalidCall(String)
  /// The data plane (or the proxy) answered with a status the provider doesn't treat as success,
  /// after any retries. `label` names the request, such as
  /// `batch to https://example.dataplane.rudderstack.com`.
  case unexpectedStatus(Int, label: String)
  /// The request could not be completed, after any retries.
  case requestFailed(label: String)
  /// A value has no JSON representation, such as `NaN` or an arbitrary object.
  case unencodableValue(path: String, type: String)
  /// Several failed requests in one flush.
  case multiple([RudderStackError])

  public var description: String {
    switch self {
    case .invalidConfiguration(let message), .invalidCall(let message):
      return "rudderstack: \(message)"
    case .unexpectedStatus(let status, let label):
      return "rudderstack: \(label): HTTP \(status)\(Self.reason(status))"
    case .requestFailed(let label):
      return "rudderstack: \(label): request failed"
    case .unencodableValue(let path, let type):
      return "rudderstack: \(path) holds \(type), which cannot be encoded as JSON"
    case .multiple(let errors):
      return "rudderstack: \(errors.count) requests failed: "
        + errors.map(\.description).joined(separator: "; ")
    }
  }

  private static func reason(_ status: Int) -> String {
    switch status {
    case 300..<400: return ": redirects are not followed"
    case 400: return ": RudderStack rejected the batch as malformed"
    case 401:
      return
        ": RudderStack rejected the write key; check apiKey and that it belongs to this data plane's workspace"
    case 404: return ": the source is disabled, or the URL is not a RudderStack data plane"
    case 413: return ": the request is too large; lower batchSize"
    default: return ""
    }
  }
}
