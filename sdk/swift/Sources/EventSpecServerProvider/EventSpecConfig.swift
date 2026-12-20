import EventSpecAnalytics

/// Settings for `EventSpecProvider`. Retry, proxy, rate limiting and the request timeout live in
/// the shared `providerConfig`; the server URL, API key and source name are the only fields of
/// this provider's own.
///
/// `description` and `debugDescription` redact the API key, so printing or logging a config does
/// not leak it.
public struct EventSpecConfig: Sendable, CustomStringConvertible, CustomDebugStringConvertible {
  /// The event-spec server root, such as `https://events.internal`. Requests go to
  /// `baseURL + "/v1/track"` and so on.
  public var baseURL: String
  /// Sent as `Authorization: Bearer <apiKey>`.
  public var apiKey: String
  /// Names the calling application (the server's "source"), such as `ios-app`.
  public var source: String
  /// Batching settings are unused: like the Go provider, each call is one request.
  public var providerConfig: ProviderConfig

  public init(
    baseURL: String,
    apiKey: String,
    source: String,
    providerConfig: ProviderConfig = ProviderConfig()
  ) {
    self.baseURL = baseURL
    self.apiKey = apiKey
    self.source = source
    self.providerConfig = providerConfig
  }

  public var description: String {
    "EventSpecConfig(baseURL: \(baseURL), apiKey: <redacted>, source: \(source))"
  }

  public var debugDescription: String { description }
}
