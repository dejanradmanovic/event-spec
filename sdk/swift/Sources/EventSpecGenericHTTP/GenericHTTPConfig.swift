import EventSpecAnalytics
import Foundation

/// The operations, each sent to its own endpoint, in the order a flush sends them.
public enum GenericHTTPOperation: String, Sendable, CaseIterable {
  case track, identify, group, page, alias

  /// The endpoint an operation goes to when its own is not set, such as `/track`.
  public var defaultEndpoint: String { "/" + rawValue }
}

/// Where each operation is sent. Each is a path, joined to the base URL with the base URL's own
/// path kept, or an absolute `http` or `https` URL used as is. An unset one keeps its default,
/// such as `/track`.
public struct GenericHTTPEndpoints: Sendable, Equatable {
  public var track: String?
  public var identify: String?
  public var group: String?
  public var page: String?
  public var alias: String?

  public init(
    track: String? = nil, identify: String? = nil, group: String? = nil, page: String? = nil,
    alias: String? = nil
  ) {
    self.track = track
    self.identify = identify
    self.group = group
    self.page = page
    self.alias = alias
  }

  public subscript(operation: GenericHTTPOperation) -> String? {
    switch operation {
    case .track: return track
    case .identify: return identify
    case .group: return group
    case .page: return page
    case .alias: return alias
    }
  }
}

/// An access token and when it expires. Without `expiresAt` it is used until an endpoint rejects
/// it.
public struct GenericHTTPToken: Sendable, Equatable, CustomStringConvertible,
  CustomDebugStringConvertible
{
  public var accessToken: String
  public var expiresAt: Date?

  public init(accessToken: String, expiresAt: Date? = nil) {
    self.accessToken = accessToken
    self.expiresAt = expiresAt
  }

  public var description: String {
    "GenericHTTPToken(accessToken: <redacted>, expiresAt: \(expiresAt.map { "\($0)" } ?? "nil"))"
  }

  public var debugDescription: String { description }
}

/// The OAuth 2.0 grants the provider can use without a user.
public enum OAuth2GrantType: String, Sendable {
  case clientCredentials = "client_credentials"
  case refreshToken = "refresh_token"
}

/// How the client authenticates to the token endpoint.
public enum OAuth2ClientAuth: String, Sendable {
  /// HTTP Basic credentials (client_secret_basic, the RFC 6749 default).
  case basic
  /// Form fields (client_secret_post).
  case post
}

/// Access tokens fetched from an OAuth 2.0 token endpoint (RFC 6749).
public struct OAuth2Config: Sendable, CustomStringConvertible, CustomDebugStringConvertible {
  public var tokenURL: String
  public var clientId: String
  public var grantType: OAuth2GrantType
  /// Optional: without one, the client id is sent as a form field.
  public var clientSecret: String?
  /// Required for `.refreshToken`.
  public var refreshToken: String?
  public var scopes: [String]
  /// Extra form fields for the token request, such as `audience`.
  public var params: [String: String]
  public var clientAuth: OAuth2ClientAuth
  /// Receives each new refresh token the token endpoint returns, so the app can store it.
  public var onRefreshToken: (@Sendable (String) -> Void)?

  public init(
    tokenURL: String,
    clientId: String,
    grantType: OAuth2GrantType = .clientCredentials,
    clientSecret: String? = nil,
    refreshToken: String? = nil,
    scopes: [String] = [],
    params: [String: String] = [:],
    clientAuth: OAuth2ClientAuth = .basic,
    onRefreshToken: (@Sendable (String) -> Void)? = nil
  ) {
    self.tokenURL = tokenURL
    self.clientId = clientId
    self.grantType = grantType
    self.clientSecret = clientSecret
    self.refreshToken = refreshToken
    self.scopes = scopes
    self.params = params
    self.clientAuth = clientAuth
    self.onRefreshToken = onRefreshToken
  }

  public var description: String {
    var parts = [
      "tokenURL: \(redactURL(tokenURL))", "clientId: \(clientId)",
      "grantType: \(grantType.rawValue)",
    ]
    if clientSecret != nil { parts.append("clientSecret: <redacted>") }
    if refreshToken != nil { parts.append("refreshToken: <redacted>") }
    if !scopes.isEmpty { parts.append("scopes: \(scopes)") }
    if !params.isEmpty { parts.append("params: \(params.keys.sorted()) (values redacted)") }
    parts.append("clientAuth: \(clientAuth.rawValue)")
    return "OAuth2Config(\(parts.joined(separator: ", ")))"
  }

  public var debugDescription: String { description }
}

/// Settings for `GenericHTTPProvider`. Batching, retry, proxy, rate limit and timeout come from
/// `providerConfig`; its rate limit defaults to 30 requests per second.
///
/// `description` and `debugDescription` redact every secret: the API key, header values, the
/// client secret and refresh token, and credentials and query values in a URL.
public struct GenericHTTPConfig: Sendable, CustomStringConvertible, CustomDebugStringConvertible {
  /// The absolute `http` or `https` URL the endpoints are resolved against.
  public var baseURL: String
  public var endpoints: GenericHTTPEndpoints
  /// `POST` or `PUT`, for every endpoint.
  public var method: String
  /// Extra request headers. `Content-Type` is always `application/json`, and `Authorization`
  /// comes from `apiKey`, `auth` or `tokenSource` when one is set.
  public var headers: [String: String]
  /// Send each event in its own request, as a bare JSON object, instead of a batch.
  public var singleEvent: Bool
  /// The `Authorization` header's whole value, sent as is: include a scheme such as `Bearer ` if
  /// the receiver expects one.
  public var apiKey: String?
  public var auth: OAuth2Config?
  /// Your own access tokens, for any other refresh mechanism.
  public var tokenSource: (@Sendable () async throws -> GenericHTTPToken)?
  public var providerConfig: ProviderConfig

  public init(
    baseURL: String,
    endpoints: GenericHTTPEndpoints = GenericHTTPEndpoints(),
    method: String = "POST",
    headers: [String: String] = [:],
    singleEvent: Bool = false,
    apiKey: String? = nil,
    auth: OAuth2Config? = nil,
    tokenSource: (@Sendable () async throws -> GenericHTTPToken)? = nil,
    providerConfig: ProviderConfig = ProviderConfig()
  ) {
    self.baseURL = baseURL
    self.endpoints = endpoints
    self.method = method
    self.headers = headers
    self.singleEvent = singleEvent
    self.apiKey = apiKey
    self.auth = auth
    self.tokenSource = tokenSource
    self.providerConfig = providerConfig
  }

  public var description: String {
    var parts = ["baseURL: \(redactURL(baseURL))"]
    for operation in GenericHTTPOperation.allCases {
      if let endpoint = endpoints[operation] {
        parts.append("endpoints.\(operation.rawValue): \(redactURL(endpoint, relative: true))")
      }
    }
    parts.append("method: \(method)")
    if !headers.isEmpty { parts.append("headers: \(headers.keys.sorted()) (values redacted)") }
    if singleEvent { parts.append("singleEvent: true") }
    if apiKey != nil { parts.append("apiKey: <redacted>") }
    if let auth { parts.append("auth: \(auth)") }
    if tokenSource != nil { parts.append("tokenSource: set") }
    return "GenericHTTPConfig(\(parts.joined(separator: ", ")))"
  }

  public var debugDescription: String { description }
}

/// Errors `GenericHTTPProvider` reports. None of them carries a secret: URLs are redacted, and a
/// token endpoint's error is reported by its RFC 6749 code and description only.
public enum GenericHTTPError: Error, Equatable, CustomStringConvertible {
  /// The configuration is invalid; the message names the setting.
  case invalidConfiguration(String)
  /// A request got a status the provider doesn't treat as success, after any retries. `request`
  /// names the operation and its redacted URL.
  case unexpectedStatus(Int, request: String)
  /// A request could not be completed, after any retries.
  case requestFailed(String)
  /// An access token could not be obtained.
  case tokenFailed(String)
  /// A value has no JSON representation, such as `NaN` or an arbitrary object.
  case unencodableValue(path: String, type: String)
  /// Several requests of one flush failed.
  case multiple([GenericHTTPError])

  public var description: String {
    switch self {
    case .invalidConfiguration(let message): return "generic-http: \(message)"
    case .unexpectedStatus(let status, let request):
      let redirect = (300..<400).contains(status) ? ": redirects are not followed" : ""
      return "generic-http: \(request): HTTP \(status)\(redirect)"
    case .requestFailed(let message): return "generic-http: \(message)"
    case .tokenFailed(let message): return "generic-http: access token: \(message)"
    case .unencodableValue(let path, let type):
      return "generic-http: \(path) holds \(type), which cannot be encoded as JSON"
    case .multiple(let errors):
      return "generic-http: \(errors.count) requests failed: "
        + errors.map(\.description).joined(separator: "; ")
    }
  }
}
