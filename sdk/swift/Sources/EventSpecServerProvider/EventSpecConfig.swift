import EventSpecAnalytics

/// Settings for `EventSpecProvider`. Batching, retry, proxy, rate limiting and the request timeout live in
/// the shared `providerConfig`; the server URL, API key and source name are the only fields of
/// this provider's own.
///
/// `description` and `debugDescription` redact the API key, so printing or logging a config does
/// not leak it.
public struct EventSpecConfig: Sendable, CustomStringConvertible, CustomDebugStringConvertible {
  /// The event-spec server root, such as `https://events.internal`. Requests go to
  /// `baseURL + "/v1/batch"`.
  public var baseURL: String
  /// Sent as `Authorization: Bearer <apiKey>`.
  public var apiKey: String
  /// Names the calling application (the server's "source"), such as `ios-app`.
  public var source: String
  /// A request never holds more than 500 events, whatever the batch size.
  public var providerConfig: ProviderConfig
  /// Keeps the events that couldn't be sent, to send them later. Without one, which is right for a
  /// server, they are lost. An app gets it from `AppleDevice` in the `EventSpecApple` library.
  public var eventStore: (any EventStore)?

  public init(
    baseURL: String,
    apiKey: String,
    source: String,
    providerConfig: ProviderConfig = ProviderConfig(),
    eventStore: (any EventStore)? = nil
  ) {
    self.baseURL = baseURL
    self.apiKey = apiKey
    self.source = source
    self.providerConfig = providerConfig
    self.eventStore = eventStore
  }

  public var description: String {
    "EventSpecConfig(baseURL: \(baseURL), apiKey: <redacted>, source: \(source))"
  }

  public var debugDescription: String { description }
}
