import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecGenericHTTP

private func trackMessage(_ name: String = "Signed Up") -> TrackMessage {
  TrackMessage(
    messageId: "m-\(name)", timestamp: wireTime, eventName: name, properties: [:], userId: "u1",
    anonymousId: "")
}

private func identifyMessage() -> IdentifyMessage {
  IdentifyMessage(messageId: "i", timestamp: wireTime, userId: "u1", anonymousId: "", traits: [:])
}

private func aliasMessage() -> AliasMessage {
  AliasMessage(messageId: "a", timestamp: wireTime, userId: "u2", previousId: "u1")
}

private func config(
  _ server: TestServer, retries: Int = 0, _ edit: (inout GenericHTTPConfig) -> Void = { _ in }
) -> GenericHTTPConfig {
  var config = GenericHTTPConfig(
    baseURL: server.url,
    providerConfig: ProviderConfig(
      flushInterval: 0,
      retry: RetryConfig(
        maxRetries: retries, initialBackoff: 0.001, maxBackoff: 0.01, jitter: false)))
  edit(&config)
  return config
}

private func oauth(_ server: TestServer) -> OAuth2Config {
  OAuth2Config(
    tokenURL: "\(server.url)/oauth/token", clientId: "client-1", clientSecret: "secret-1")
}

/// Hands out access-1, access-2, … from the token endpoint.
final class TokenIssuer: @unchecked Sendable {
  private let lock = NSLock()
  private var count = 0

  var issued: Int {
    lock.lock()
    defer { lock.unlock() }
    return count
  }

  func reply(expiresIn: Int = 3600, refreshToken: ((Int) -> String)? = nil) -> TestServer.Reply {
    lock.lock()
    count += 1
    let n = count
    lock.unlock()
    let refresh = refreshToken.map { #","refresh_token":"\#($0(n))""# } ?? ""
    return .init(
      status: 200,
      body:
        #"{"access_token":"access-\#(n)","token_type":"Bearer","expires_in":\#(expiresIn)\#(refresh)}"#,
      headers: ["Content-Type": "application/json"])
  }
}

private final class Counter: @unchecked Sendable {
  private let lock = NSLock()
  private var value = 0

  func next() -> Int {
    lock.lock()
    defer { lock.unlock() }
    value += 1
    return value
  }

  var current: Int {
    lock.lock()
    defer { lock.unlock() }
    return value
  }
}

private func batchSize(_ request: TestServer.Request) throws -> Int {
  let body = try #require(try JSONSerialization.jsonObject(with: request.body) as? [String: Any])
  return try #require(body["batch"] as? [Any]).count
}

@Suite(.serialized)
struct ConfigurationTests {
  let server: TestServer

  init() throws { server = try TestServer() }

  private func expectInvalid(
    _ message: String, _ edit: (inout GenericHTTPConfig) -> Void,
    sourceLocation: SourceLocation = #_sourceLocation
  ) {
    do {
      _ = try GenericHTTPProvider(config: config(server, edit))
      Issue.record("no error for \(message)", sourceLocation: sourceLocation)
    } catch let error as GenericHTTPError {
      guard case .invalidConfiguration = error else {
        Issue.record("\(error)", sourceLocation: sourceLocation)
        return
      }
      #expect(error.description.contains(message), "\(error)", sourceLocation: sourceLocation)
    } catch {
      Issue.record("\(error)", sourceLocation: sourceLocation)
    }
  }

  @Test func rejectsAnInvalidConfiguration() {
    let server = self.server
    expectInvalid("baseURL is required") { $0.baseURL = "" }
    expectInvalid("baseURL: want an absolute http or https URL") { $0.baseURL = "ftp://x/" }
    expectInvalid("baseURL: want an absolute http or https URL") { $0.baseURL = "/relative" }
    expectInvalid("endpoints.track: want a path") { $0.endpoints.track = "mailto:x" }
    expectInvalid("endpoints.page: want a path") { $0.endpoints.page = "//evil/x" }
    expectInvalid("method: want POST or PUT") { $0.method = "PATCH" }
    expectInvalid("only one of") {
      $0.apiKey = "k"
      $0.auth = oauth(server)
    }
    expectInvalid("only one of") {
      $0.apiKey = "k"
      $0.tokenSource = { GenericHTTPToken(accessToken: "t") }
    }
    expectInvalid("Content-Type") { $0.headers = ["content-type": "text/plain"] }
    expectInvalid("Authorization") {
      $0.apiKey = "k"
      $0.headers = ["Authorization": "x"]
    }
    expectInvalid("not a valid header name") { $0.headers = ["Bad Name": "x"] }
    expectInvalid("line break") { $0.headers = ["X-A": "a\r\nX-B: b"] }
    expectInvalid("auth.tokenURL") {
      var auth = oauth(server)
      auth.tokenURL = "not a url"
      $0.auth = auth
    }
    expectInvalid("auth.clientId") {
      var auth = oauth(server)
      auth.clientId = ""
      $0.auth = auth
    }
    expectInvalid("auth.refreshToken is required") {
      var auth = oauth(server)
      auth.grantType = .refreshToken
      $0.auth = auth
    }
  }

  @Test func anAuthorizationHeaderIsAllowedWithoutAnotherAuth() throws {
    _ = try GenericHTTPProvider(
      config: config(server) { $0.headers = ["Authorization": "Token abc"] })
  }

  @Test func resolvesEndpoints() throws {
    let base = try #require(RawURL("https://c.example/api/?tenant=acme&v=1"))
    #expect(
      try resolveEndpoint("e", base: base, endpoint: "/track").string
        == "https://c.example/api/track?tenant=acme&v=1")
    #expect(
      try resolveEndpoint("e", base: base, endpoint: "v1/t").string
        == "https://c.example/api/v1/t?tenant=acme&v=1")
    #expect(
      try resolveEndpoint("e", base: base, endpoint: "/t?v=2&x=a%20b").string
        == "https://c.example/api/t?tenant=acme&v=2&x=a+b")
    #expect(
      try resolveEndpoint("e", base: base, endpoint: "https://other.example/m?k=1").string
        == "https://other.example/m?k=1")
  }

  @Test func encodesFormsAsGoDoes() {
    // Go's url.QueryEscape: a space is '+', '*' is escaped and '~' is not.
    #expect(formEscape("a b*~/\u{e9}") == "a+b%2A~%2F%C3%A9")
    #expect(formEncode(["b": "x y", "a": "1"]) == "a=1&b=x+y")
  }

  @Test func redactsSecretsInDescriptions() throws {
    var auth = oauth(server)
    auth.refreshToken = "refresh-secret"
    auth.params = ["audience": "aud-secret"]
    let provider = try GenericHTTPProvider(
      config: config(server) {
        $0.baseURL = "https://user:pw@c.example/api?sig=s3cret"
        $0.headers = ["X-Api-Token": "header-secret"]
        $0.auth = auth
      })
    let text = "\(provider) \(String(reflecting: provider))"
    for secret in ["pw", "s3cret", "header-secret", "secret-1", "refresh-secret", "aud-secret"] {
      #expect(!text.contains(secret), "\(secret) in \(text)")
    }
    #expect(text.contains("https://redacted@c.example/api?sig=redacted"))
    #expect(
      "\(GenericHTTPToken(accessToken: "t"))"
        == "GenericHTTPToken(accessToken: <redacted>, expiresAt: nil)")
  }

  @Test func reportsEveryOperation() throws {
    let provider = try GenericHTTPProvider(config: config(server))
    #expect(provider.metadata.capabilities == ProviderCapabilities())
    #expect(provider.metadata.name == "generic-http")
  }
}

@Suite(.serialized)
struct SendingTests {
  let server: TestServer

  init() throws { server = try TestServer() }

  @Test func sendsOneRequestPerOperationInOrder() async throws {
    let p = try GenericHTTPProvider(config: config(server))
    try await p.alias(aliasMessage())
    try await p.track(trackMessage())
    try await p.page(
      PageMessage(
        messageId: "p", timestamp: wireTime, userId: "u1", anonymousId: "", name: "Home",
        properties: [:]))
    try await p.group(
      GroupMessage(
        messageId: "g", timestamp: wireTime, userId: "u1", anonymousId: "", groupId: "acme",
        traits: [:]))
    try await p.identify(identifyMessage())
    try await p.flush()
    #expect(server.requests.map(\.path) == ["/track", "/identify", "/group", "/page", "/alias"])
    #expect(server.requests.allSatisfy { $0.headers["content-type"] == "application/json" })
  }

  @Test func splitsBatchesByBatchSize() async throws {
    let p = try GenericHTTPProvider(config: config(server) { $0.providerConfig.batchSize = 2 })
    for i in 0..<5 { try await p.track(trackMessage("e\(i)")) }
    try await p.flush()
    #expect(try server.requests.map(batchSize) == [2, 2, 1])
  }

  @Test func singleEventModeSendsBareObjects() async throws {
    let p = try GenericHTTPProvider(config: config(server) { $0.singleEvent = true })
    try await p.track(trackMessage("a"))
    try await p.track(trackMessage("b"))
    try await p.flush()
    let names = try server.requests.map {
      try #require(try JSONSerialization.jsonObject(with: $0.body) as? [String: Any])["event_name"]
        as? String
    }
    #expect(names == ["a", "b"])
  }

  @Test func sendsTheApiKeyAsIs() async throws {
    let p = try GenericHTTPProvider(config: config(server) { $0.apiKey = "Token abc" })
    try await p.track(trackMessage())
    try await p.flush()
    #expect(server.requests.map { $0.headers["authorization"] } == ["Token abc"])
  }

  @Test func retriesServerErrorsAndRateLimits() async throws {
    let n = Counter()
    server.handle { _ in
      switch n.next() {
      case 1: return .init(status: 503)
      case 2: return .init(status: 429)
      default: return .init(status: 202)
      }
    }
    let p = try GenericHTTPProvider(config: config(server, retries: 3))
    try await p.track(trackMessage())
    try await p.flush()
    #expect(server.requests.count == 3)
    // The same body, so the same message_id, on every attempt.
    #expect(Set(server.requests.map(\.body)).count == 1)
  }

  @Test func doesNotRetryAClientError() async throws {
    server.handle { _ in .init(status: 400) }
    let p = try GenericHTTPProvider(config: config(server, retries: 3))
    try await p.track(trackMessage())
    await #expect { try await p.flush() } throws: { error in
      guard case GenericHTTPError.unexpectedStatus(400, _) = error else { return false }
      return true
    }
    #expect(server.requests.count == 1)
  }

  @Test func doesNotFollowRedirects() async throws {
    let url = server.url
    server.handle { request in
      request.path == "/track"
        ? .init(status: 307, headers: ["Location": "\(url)/elsewhere"]) : .init(status: 200)
    }
    let p = try GenericHTTPProvider(config: config(server) { $0.apiKey = "secret-key" })
    try await p.track(trackMessage())
    await #expect { try await p.flush() } throws: { error in
      "\(error)".contains("redirects are not followed") && !"\(error)".contains("secret-key")
    }
    #expect(server.requests.map(\.path) == ["/track"])
  }

  @Test func sendsEveryOperationAndReportsEachFailure() async throws {
    server.handle {
      $0.path == "/track" || $0.path == "/alias" ? .init(status: 500) : .init(status: 200)
    }
    let p = try GenericHTTPProvider(config: config(server))
    try await p.track(trackMessage())
    try await p.identify(identifyMessage())
    try await p.alias(aliasMessage())
    await #expect { try await p.flush() } throws: { error in
      guard case GenericHTTPError.multiple(let errors) = error else { return false }
      return errors.count == 2 && "\(error)".contains("2 requests failed")
    }
    #expect(server.requests.map(\.path) == ["/track", "/identify", "/alias"])
  }

  @Test func rejectsAValueJSONCannotHold() async throws {
    let p = try GenericHTTPProvider(config: config(server))
    var message = trackMessage()
    message.properties = ["bad": Double.nan]
    await #expect(throws: GenericHTTPError.unencodableValue(path: "properties.bad", type: "nan")) {
      try await p.track(message)
    }
  }

  @Test func movesURLCredentialsToBasicAuth() async throws {
    let p = try GenericHTTPProvider(
      config: config(server) {
        $0.baseURL = $0.baseURL.replacingOccurrences(of: "://", with: "://user:p%40ss@")
      })
    try await p.track(trackMessage())
    try await p.flush()
    #expect(
      server.requests.map { $0.headers["authorization"] }
        == ["Basic " + Data("user:p@ss".utf8).base64EncodedString()])
  }

  @Test func sendsThroughAReverseProxy() async throws {
    let p = try GenericHTTPProvider(
      config: config(server) {
        $0.baseURL = "https://collector.invalid/api"
        $0.providerConfig.proxyURL = "\(server.url)/relay"
        $0.providerConfig.proxyMode = .reverseProxy
      })
    try await p.track(trackMessage())
    try await p.flush()
    #expect(server.requests.map(\.target) == ["/relay/api/track"])
  }

  @Test func rateLimitsWithABurst() async throws {
    let limiter = try #require(RateLimiter(RateLimitConfig(requestsPerSecond: 10, burstSize: 2)))
    let start = Date()
    for _ in 0..<4 { try await limiter.acquire() }
    let elapsed = Date().timeIntervalSince(start)
    #expect((0.15...1).contains(elapsed), "took \(elapsed) s")
    #expect(ProviderConfig().rateLimit.requestsPerSecond == 30)
  }

  @Test func encodesLikeGo() throws {
    let data = try GenericHTTPMapper.encode([
      "s": "<&>/\u{2028}", "t": try GenericHTTPMapper.timestamp(wireTime),
    ])
    #expect(
      String(decoding: data, as: UTF8.self) == #"{"s":"<&>/\u2028","t":"2026-01-01T12:00:00.123Z"}"#
    )
  }
}

@Suite(.serialized)
struct TokenTests {
  let server: TestServer
  let issuer = TokenIssuer()

  init() throws { server = try TestServer() }

  private var eventRequests: [TestServer.Request] {
    server.requests.filter { $0.path != "/oauth/token" }
  }

  @Test func fetchesATokenOnceAndReusesIt() async throws {
    let issuer = self.issuer
    server.handle { $0.path == "/oauth/token" ? issuer.reply() : .init(status: 200) }
    let p = try GenericHTTPProvider(config: config(server) { $0.auth = oauth(server) })
    try await p.track(trackMessage("a"))
    try await p.flush()
    try await p.track(trackMessage("b"))
    try await p.flush()
    #expect(server.requests.map(\.path) == ["/oauth/token", "/track", "/track"])
    #expect(eventRequests.allSatisfy { $0.headers["authorization"] == "Bearer access-1" })
  }

  @Test func refreshesAndResendsOnceOn401() async throws {
    let issuer = self.issuer
    server.handle { request in
      if request.path == "/oauth/token" { return issuer.reply() }
      return request.headers["authorization"] == "Bearer access-1"
        ? .init(status: 401, headers: ["WWW-Authenticate": "Bearer"]) : .init(status: 200)
    }
    let p = try GenericHTTPProvider(config: config(server) { $0.auth = oauth(server) })
    try await p.track(trackMessage())
    try await p.flush()
    #expect(server.requests.map(\.path) == ["/oauth/token", "/track", "/oauth/token", "/track"])
    #expect(server.requests.last?.headers["authorization"] == "Bearer access-2")
  }

  @Test func aSecond401FailsAndDropsTheToken() async throws {
    let issuer = self.issuer
    server.handle { $0.path == "/oauth/token" ? issuer.reply() : .init(status: 401) }
    let p = try GenericHTTPProvider(config: config(server) { $0.auth = oauth(server) })
    try await p.track(trackMessage("a"))
    await #expect { try await p.flush() } throws: { error in
      guard case GenericHTTPError.unexpectedStatus(401, _) = error else { return false }
      return true
    }
    server.handle { $0.path == "/oauth/token" ? issuer.reply() : .init(status: 200) }
    try await p.track(trackMessage("b"))
    try await p.flush()
    #expect(server.requests.last?.headers["authorization"] == "Bearer access-3")
  }

  @Test func refreshesBeforeTheTokenExpires() async throws {
    let start = Date(timeIntervalSince1970: 1_767_225_600)
    #expect(refreshTime(start: start, expiresAt: start + 3600) == start + 3540)
    #expect(refreshTime(start: start, expiresAt: start + 100) == start + 90)
    #expect(refreshTime(start: start, expiresAt: nil) == nil)

    let clock = Clock(start)
    let fetches = Counter()
    let cache = TokenCache(
      fetch: { GenericHTTPToken(accessToken: "t\(fetches.next())", expiresAt: start + 100) },
      now: { clock.now })
    #expect(try await cache.get() == "t1")
    clock.now = start + 89
    #expect(try await cache.get() == "t1")
    clock.now = start + 90
    #expect(try await cache.get() == "t2")
  }

  @Test func concurrentCallersShareOneRefresh() async throws {
    let fetches = Counter()
    let cache = TokenCache(fetch: {
      try await Task.sleep(nanoseconds: 50_000_000)
      return GenericHTTPToken(accessToken: "t\(fetches.next())")
    })
    let tokens = try await withThrowingTaskGroup(of: String.self) { group in
      for _ in 0..<10 { group.addTask { try await cache.get() } }
      return try await group.reduce(into: Set<String>()) { $0.insert($1) }
    }
    #expect(fetches.current == 1)
    #expect(tokens == ["t1"])
    await cache.invalidate("stale")
    #expect(try await cache.get() == "t1")
    await cache.invalidate("t1")
    #expect(try await cache.get() == "t2")
  }

  @Test func usesARotatedRefreshToken() async throws {
    let issuer = self.issuer
    let seen = Seen()
    server.handle {
      $0.path == "/oauth/token"
        ? issuer.reply(refreshToken: { "refresh-\($0 + 1)" }) : .init(status: 401)
    }
    var auth = oauth(server)
    auth.grantType = .refreshToken
    auth.refreshToken = "refresh-1"
    auth.onRefreshToken = { seen.add($0) }
    let p = try GenericHTTPProvider(config: config(server) { $0.auth = auth })
    try await p.track(trackMessage())
    await #expect(throws: GenericHTTPError.self) { try await p.flush() }
    let forms = server.requests.filter { $0.path == "/oauth/token" }.map(\.bodyText)
    #expect(forms.count == 2)
    #expect(forms.first?.contains("refresh_token=refresh-1") == true)
    #expect(forms.last?.contains("refresh_token=refresh-2") == true)
    #expect(seen.values == ["refresh-2", "refresh-3"])
  }

  @Test func retriesTheTokenEndpoint() async throws {
    let issuer = self.issuer
    let n = Counter()
    server.handle { request in
      guard request.path == "/oauth/token" else { return .init(status: 200) }
      return n.next() == 1 ? .init(status: 503) : issuer.reply()
    }
    let p = try GenericHTTPProvider(config: config(server, retries: 2) { $0.auth = oauth(server) })
    try await p.track(trackMessage())
    try await p.flush()
    #expect(server.requests.map(\.path) == ["/oauth/token", "/oauth/token", "/track"])
  }

  @Test func reportsATokenErrorWithoutSecrets() async throws {
    server.handle { _ in
      .init(
        status: 400, body: #"{"error":"invalid_client","error_description":"bad client"}"#,
        headers: ["Content-Type": "application/json"])
    }
    let p = try GenericHTTPProvider(config: config(server) { $0.auth = oauth(server) })
    try await p.track(trackMessage())
    await #expect { try await p.flush() } throws: { error in
      "\(error)".contains("HTTP 400: invalid_client (bad client)")
        && !"\(error)".contains("secret-1")
    }
    #expect(eventRequests.isEmpty)
  }

  @Test func usesAnAppTokenSource() async throws {
    let calls = Counter()
    server.handle {
      $0.headers["authorization"] == "Bearer mine-1" ? .init(status: 401) : .init(status: 200)
    }
    let p = try GenericHTTPProvider(
      config: config(server) {
        $0.tokenSource = { GenericHTTPToken(accessToken: "mine-\(calls.next())") }
      })
    try await p.track(trackMessage())
    try await p.flush()
    // Called again after the 401.
    #expect(
      server.requests.map { $0.headers["authorization"] } == ["Bearer mine-1", "Bearer mine-2"])
  }
}

private final class Clock: @unchecked Sendable {
  private let lock = NSLock()
  private var value: Date

  init(_ start: Date) { value = start }

  var now: Date {
    get {
      lock.lock()
      defer { lock.unlock() }
      return value
    }
    set {
      lock.lock()
      value = newValue
      lock.unlock()
    }
  }
}

private final class Seen: @unchecked Sendable {
  private let lock = NSLock()
  private var list: [String] = []

  func add(_ value: String) {
    lock.lock()
    list.append(value)
    lock.unlock()
  }

  var values: [String] {
    lock.lock()
    defer { lock.unlock() }
    return list
  }
}
