import EventSpecAnalytics
import Foundation

/// The Segment provider's settings. Batching, retry, proxy, rate limit and timeout come from
/// `providerConfig`; its rate limit defaults to 30 requests per second.
public struct SegmentConfig: Sendable, CustomStringConvertible, CustomDebugStringConvertible {
  /// Segment's US API host.
  public static let usHost = "https://api.segment.io"
  /// Segment's EU API host.
  public static let euHost = "https://events.eu1.segmentapis.com"
  /// The largest message Segment takes, encoded as JSON, in bytes. A larger call is rejected when
  /// it is made.
  public static let maxMessageBytes = 32 * 1024
  /// The largest request body the provider sends, in bytes. Segment takes batches of up to
  /// 500 KB; a batch that would exceed this is split.
  public static let maxRequestBytes = 500_000

  /// The source's write key.
  public var apiKey: String
  /// The Segment API host for the workspace's region: `usHost` or `euHost`. A path in it is kept,
  /// so a reverse proxy at `https://example.com/segment` works too.
  public var host: String
  public var providerConfig: ProviderConfig

  public init(
    apiKey: String,
    host: String = SegmentConfig.usHost,
    providerConfig: ProviderConfig = ProviderConfig()
  ) {
    self.apiKey = apiKey
    self.host = host
    self.providerConfig = providerConfig
  }

  /// The configuration with the write key and the proxy URL redacted.
  public var description: String {
    var parts = ["host: \(host.contains("@") ? "<redacted>" : host)", "apiKey: <redacted>"]
    if providerConfig.proxyURL != nil {
      parts.append("proxyURL: <redacted>")
      parts.append("proxyMode: \(providerConfig.proxyMode)")
    }
    return "SegmentConfig(\(parts.joined(separator: ", ")))"
  }

  public var debugDescription: String { description }
}

/// Errors `SegmentProvider` reports. None of them carries the write key or the proxy URL.
public enum SegmentError: Error, Equatable, CustomStringConvertible {
  /// The configuration is invalid; the message names the setting.
  case invalidConfiguration(String)
  /// The call lacks an ID Segment needs, or is larger than Segment takes, so it was not queued.
  case invalidCall(String)
  /// Segment (or the proxy) answered with a status the provider doesn't treat as success, after
  /// any retries. `label` names the request, such as `batch to https://api.segment.io`.
  case unexpectedStatus(Int, label: String)
  /// The request could not be completed, after any retries.
  case requestFailed(label: String)
  /// A value has no JSON representation, such as `NaN` or an arbitrary object.
  case unencodableValue(path: String, type: String)
  /// Several failed requests in one flush.
  case multiple([SegmentError])

  public var description: String {
    switch self {
    case .invalidConfiguration(let message), .invalidCall(let message):
      return "segment: \(message)"
    case .unexpectedStatus(let status, let label):
      return "segment: \(label): HTTP \(status)\(Self.reason(status))"
    case .requestFailed(let label):
      return "segment: \(label): request failed"
    case .unencodableValue(let path, let type):
      return "segment: \(path) holds \(type), which cannot be encoded as JSON"
    case .multiple(let errors):
      return "segment: \(errors.count) requests failed: "
        + errors.map(\.description).joined(separator: "; ")
    }
  }

  private static func reason(_ status: Int) -> String {
    switch status {
    case 300..<400: return ": redirects are not followed"
    case 400: return ": Segment rejected the batch as malformed or too large"
    case 401, 403:
      return
        ": Segment rejected the write key; check apiKey and that host is the workspace's region"
    case 413: return ": the request is too large; lower batchSize"
    default: return ""
    }
  }
}
