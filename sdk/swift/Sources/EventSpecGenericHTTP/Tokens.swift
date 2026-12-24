import EventSpecAnalytics
import EventSpecHTTP
import Foundation

/// How long before a token expires it is refreshed, unless a tenth of its lifetime is shorter.
private let maxRefreshMargin: TimeInterval = 60

/// When a token obtained at `start` and expiring at `expiresAt` is refreshed; nil: never.
func refreshTime(start: Date, expiresAt: Date?) -> Date? {
  guard let expiresAt else { return nil }
  let lifetime = expiresAt.timeIntervalSince(start)
  return expiresAt.addingTimeInterval(-min(maxRefreshMargin, lifetime / 10))
}

/// Holds one access token and refreshes it: before it expires, and when an endpoint rejects it.
/// Only one fetch runs at a time; callers that need a token meanwhile wait for it. The fetch runs
/// in its own task, so a caller that is cancelled doesn't cancel it for the others.
actor TokenCache {
  typealias Fetch = @Sendable () async throws -> GenericHTTPToken

  private let fetch: Fetch
  private let now: @Sendable () -> Date
  private var token: String?
  private var refreshAt: Date?
  private var inflight: Task<String, any Error>?

  init(fetch: @escaping Fetch, now: @escaping @Sendable () -> Date = Date.init) {
    self.fetch = fetch
    self.now = now
  }

  func get() async throws -> String {
    if let token, refreshAt.map({ now() < $0 }) ?? true { return token }
    if let inflight { return try await inflight.value }
    let task = Task { () throws -> String in
      let start = now()
      let token = try await fetch()
      guard !token.accessToken.isEmpty else {
        throw GenericHTTPError.tokenFailed("the token source returned an empty access token")
      }
      // The task inherits the actor, so this stores the token once, for every waiter.
      store(token.accessToken, refreshTime(start: start, expiresAt: token.expiresAt))
      return token.accessToken
    }
    inflight = task
    // Only this fetch's own entry: a later fetch may have started while this caller waited.
    defer { if inflight == task { inflight = nil } }
    return try await task.value
  }

  private func store(_ token: String, _ refreshAt: Date?) {
    self.token = token
    self.refreshAt = refreshAt
  }

  /// Drops the token if it is still the one an endpoint rejected, so concurrent rejections of the
  /// same token cause one refresh.
  func invalidate(_ rejected: String) {
    if token == rejected { token = nil }
  }
}

/// Fetches tokens from an OAuth 2.0 token endpoint.
actor OAuth2Source {
  private let config: OAuth2Config
  private let tokenURL: URL
  private let sender: HTTPSender
  private let label: String
  private let urlBasicAuth: String?
  private var refreshToken: String?

  /// `urlBasicAuth` is the Basic value made from credentials in the token URL, used when the
  /// client doesn't authenticate with Basic itself.
  init(config: OAuth2Config, tokenURL: URL, urlBasicAuth: String?, sender: HTTPSender) {
    self.config = config
    self.tokenURL = tokenURL
    self.urlBasicAuth = urlBasicAuth
    self.sender = sender
    self.label = "token endpoint \(redactURL(config.tokenURL))"
    self.refreshToken = config.refreshToken
  }

  func token() async throws -> GenericHTTPToken {
    var form = ["grant_type": config.grantType.rawValue]
    if config.grantType == .refreshToken, let refreshToken { form["refresh_token"] = refreshToken }
    if !config.scopes.isEmpty { form["scope"] = config.scopes.joined(separator: " ") }
    form.merge(config.params) { _, new in new }
    var headers = [
      "Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json",
    ]
    if let secret = config.clientSecret, config.clientAuth == .basic {
      // RFC 6749 section 2.3.1: the credentials are form-encoded before Basic encoding.
      let credentials = "\(formEscape(config.clientId)):\(formEscape(secret))"
      headers["Authorization"] = "Basic " + Data(credentials.utf8).base64EncodedString()
    } else {
      form["client_id"] = config.clientId
      if let secret = config.clientSecret { form["client_secret"] = secret }
      if let urlBasicAuth { headers["Authorization"] = urlBasicAuth }
    }

    let start = Date()
    let response: HTTPResponse
    do {
      response = try await sender.send(
        HTTPRequest(url: tokenURL, headers: headers, body: Data(formEncode(form).utf8)))
    } catch let error as HTTPDeliveryError {
      throw GenericHTTPError.tokenFailed("\(label): \(describe(error))")
    }
    guard (200..<300).contains(response.statusCode) else {
      throw GenericHTTPError.tokenFailed(
        "\(label): \(tokenError(response.statusCode, response.body))")
    }
    guard let body = (try? JSONSerialization.jsonObject(with: response.body)) as? [String: Any]
    else {
      throw GenericHTTPError.tokenFailed("\(label): the response is not a JSON token response")
    }
    guard let accessToken = string(body["access_token"]) else {
      throw GenericHTTPError.tokenFailed("\(label): the response has no access_token")
    }
    if let type = string(body["token_type"]), type.lowercased() != "bearer" {
      throw GenericHTTPError.tokenFailed(
        "\(label): token_type \"\(type)\" is not supported; want Bearer")
    }
    var expiresAt: Date?
    if let seconds = number(body["expires_in"]), seconds > 0 {
      expiresAt = start.addingTimeInterval(seconds)
    }
    if let rotated = string(body["refresh_token"]) {
      let changed = rotated != refreshToken
      refreshToken = rotated
      if changed { config.onRefreshToken?(rotated) }
    }
    return GenericHTTPToken(accessToken: accessToken, expiresAt: expiresAt)
  }
}

private func string(_ value: Any?) -> String? {
  guard let s = value as? String, !s.isEmpty else { return nil }
  return s
}

private func number(_ value: Any?) -> Double? {
  if let s = value as? String { return Double(s) }
  if let n = value as? NSNumber { return n.doubleValue }
  return nil
}

/// Describes a failed token response by its status and its RFC 6749 error code and description,
/// which carry no secrets.
private func tokenError(_ status: Int, _ body: Data) -> String {
  guard let error = (try? JSONSerialization.jsonObject(with: body)) as? [String: Any],
    let code = string(error["error"])
  else { return "HTTP \(status)" }
  return "HTTP \(status): \(code)" + (string(error["error_description"]).map { " (\($0))" } ?? "")
}

/// Describes a shared-HTTP failure without the underlying error's text, which can quote the URL.
func describe(_ error: HTTPDeliveryError) -> String {
  switch error {
  case .unexpectedStatus(let status): return "HTTP \(status)"
  case .requestFailed: return "request failed"
  case .invalidURL: return "invalid URL"
  case .unencodableValue(let path, let type): return "\(path) holds \(type)"
  }
}
