import EventSpecAnalytics

/// Settings for `AmplitudeProvider`. Batching, retry, proxy and rate limiting live in the shared
/// `providerConfig`; the API key and endpoint are the only Amplitude-specific fields.
///
/// `description` and `debugDescription` redact the API key, so printing or logging a config does
/// not leak it.
public struct AmplitudeConfig: Sendable, CustomStringConvertible, CustomDebugStringConvertible {
  public static let defaultEndpoint = "https://api2.amplitude.com/batch"

  public var apiKey: String
  public var endpoint: String
  public var providerConfig: ProviderConfig

  public init(
    apiKey: String,
    endpoint: String = AmplitudeConfig.defaultEndpoint,
    providerConfig: ProviderConfig = ProviderConfig()
  ) {
    self.apiKey = apiKey
    self.endpoint = endpoint
    self.providerConfig = providerConfig
  }

  public var description: String {
    "AmplitudeConfig(apiKey: <redacted>, endpoint: \(endpoint))"
  }

  public var debugDescription: String { description }
}
