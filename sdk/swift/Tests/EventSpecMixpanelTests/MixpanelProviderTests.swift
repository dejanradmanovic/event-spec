import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecMixpanel

/// Replies in order, each a status and a raw body; without one, Mixpanel's answer on success.
private final class Replies: @unchecked Sendable {
  struct Reply {
    var status = 200
    var body: String?
  }

  private let lock = NSLock()
  private var pending: [Reply]

  init(_ replies: [Reply] = []) { pending = replies }

  func handle(_ request: TestServer.Request) -> TestServer.Reply {
    lock.lock()
    let reply = pending.isEmpty ? Reply() : pending.removeFirst()
    lock.unlock()
    var headers: [String: String] = [:]
    if (300..<400).contains(reply.status) { headers["Location"] = "/elsewhere" }
    let body =
      reply.body
      ?? (reply.status != 200
        ? ""
        : request.path.hasSuffix("/import")
          ? #"{"code":200,"status":"OK"}"# : #"{"status":1,"error":null}"#)
    return .init(status: reply.status, body: body, headers: headers)
  }
}

private let token = "token-secret-1"

/// The events or updates a request carries.
private func items(_ request: TestServer.Request) -> [[String: Any]] {
  let text = payload(request.bodyText, contentType: request.headers["content-type"])
  return (try? JSONSerialization.jsonObject(with: Data(text.utf8))) as? [[String: Any]] ?? []
}

private func track(_ name: String) -> TrackMessage {
  TrackMessage(messageId: "m-\(name)", timestamp: wireTime, eventName: name, userId: "u1")
}

private let identify = IdentifyMessage(messageId: "m-i", timestamp: wireTime, userId: "u1")

private func config(_ url: String, retries: Int = 3) -> MixpanelConfig {
  MixpanelConfig(
    apiKey: token, host: url,
    providerConfig: ProviderConfig(
      flushInterval: 0,
      retry: RetryConfig(maxRetries: retries, initialBackoff: 0.001, maxBackoff: 0.001)))
}

/// Runs `body` against a server answering with `replies`, and returns what it received.
private func serve(
  _ replies: [Replies.Reply] = [],
  _ body: (TestServer) async throws -> Void
) async throws -> [TestServer.Request] {
  let scripted = Replies(replies)
  let server = try TestServer { scripted.handle($0) }
  defer { server.stop() }
  try await body(server)
  return server.requests
}

/// The error `flush` throws, as text.
private func flushError(_ p: MixpanelProvider) async -> String {
  do {
    try await p.flush()
    return ""
  } catch {
    return "\(error)"
  }
}

@Suite(.serialized)
struct MixpanelProviderTests {
  // MARK: configuration

  @Test func rejectsAnInvalidConfiguration() {
    let account = MixpanelServiceAccount(username: "u", secret: "s", projectID: "1")
    let cases: [((inout MixpanelConfig) -> Void, String)] = [
      ({ $0.apiKey = "" }, "apiKey is required"),
      ({ $0.host = "api.mixpanel.com" }, "host: want an http or https URL"),
      ({ $0.host = "https://mp.example?x=1" }, "host: want a URL without a query"),
      ({ $0.host = "https://u:p@mp.example" }, "credentials don't go in the host"),
      ({ $0.serviceAccount = account.with(username: "") }, "the username is required"),
      ({ $0.serviceAccount = account.with(secret: "") }, "the secret is required"),
      ({ $0.serviceAccount = account.with(projectID: "") }, "the project ID is required"),
      (
        {
          $0.api = .track
          $0.serviceAccount = account
        }, "service account: it authenticates /import; set api to .import"
      ),
    ]
    for (edit, message) in cases {
      var cfg = MixpanelConfig(apiKey: "k")
      edit(&cfg)
      #expect {
        _ = try MixpanelProvider(config: cfg)
      } throws: { error in
        let text = "\(error)"
        return text.contains(message) && !text.contains("u:p")
      }
    }
  }

  @Test func reportsItsCapabilities() throws {
    let provider = try MixpanelProvider(config: MixpanelConfig(apiKey: "k"))
    #expect(provider.metadata.name == "mixpanel")
    let c = provider.metadata.capabilities
    #expect(c.track && c.identify && c.group && !c.page && !c.alias)
  }

  @Test func redactsTheSecrets() throws {
    var cfg = MixpanelConfig(apiKey: token)
    cfg.api = .import
    cfg.serviceAccount = MixpanelServiceAccount(
      username: "sa", secret: "sa-secret-1", projectID: "1")
    cfg.providerConfig.proxyURL = "https://user:proxy-pass@proxy.example"
    cfg.providerConfig.proxyMode = .reverseProxy
    let provider = try MixpanelProvider(config: cfg)
    for text in [
      "\(cfg)", String(reflecting: cfg), "\(provider)", "\(cfg.serviceAccount!)",
      String(reflecting: cfg.serviceAccount!),
    ] {
      for secret in [token, "sa-secret-1", "proxy-pass"] {
        #expect(!text.contains(secret), "\(text)")
      }
      #expect(text.contains("<redacted>"))
    }
  }

  // MARK: sending

  @Test func pageAndAliasAreUnsupported() async throws {
    let requests = try await serve { server in
      let p = try MixpanelProvider(config: config(server.url))
      await #expect(throws: ProviderError.unsupportedOperation(.page)) {
        try await p.page(
          PageMessage(messageId: "m", timestamp: wireTime, userId: "u1", name: "Home"))
      }
      await #expect(throws: ProviderError.unsupportedOperation(.alias)) {
        try await p.alias(
          AliasMessage(messageId: "m", timestamp: wireTime, userId: "u1", previousId: "a"))
      }
      try await p.flush()
    }
    #expect(requests.isEmpty)
  }

  @Test func rejectsACallMixpanelWouldReject() async throws {
    let p = try MixpanelProvider(config: MixpanelConfig(apiKey: "k"))
    await #expect(throws: MixpanelError.invalidCall("identify needs a user ID")) {
      try await p.identify(IdentifyMessage(messageId: "m", timestamp: wireTime, userId: ""))
    }
    await #expect(throws: MixpanelError.invalidCall("group needs a group ID")) {
      try await p.group(
        GroupMessage(messageId: "m", timestamp: wireTime, userId: "u1", groupId: ""))
    }
  }

  @Test func trackAPISendsWhatAnAppCanSend() async throws {
    let requests = try await serve { server in
      let p = try MixpanelProvider(config: config(server.url))
      try await p.track(track("A"))
      try await p.identify(identify)
      try await p.flush()
    }
    #expect(requests.map(\.target) == ["/track?ip=1&verbose=1", "/engage?ip=1&verbose=1"])
    for request in requests {
      #expect(request.headers["authorization"] == nil)
      #expect(request.headers["content-type"] == "application/x-www-form-urlencoded")
    }
    let props = try #require(items(requests[0]).first?["properties"] as? [String: Any])
    #expect(props["token"] as? String == token)
    // /track places the event at the request's address.
    #expect(props["ip"] == nil)
  }

  @Test func aServiceAccountMeansTheImportAPI() async throws {
    let requests = try await serve { server in
      var cfg = config(server.url)
      cfg.serviceAccount = MixpanelServiceAccount(
        username: "sa", secret: "sa-secret-1", projectID: "7")
      let p = try MixpanelProvider(config: cfg)
      try await p.track(track("A"))
      try await p.flush()
    }
    #expect(requests.map(\.target) == ["/import?strict=1&project_id=7"])
    #expect(
      requests.first?.headers["authorization"] == "Basic "
        + Data("sa:sa-secret-1".utf8).base64EncodedString())
    let props = try #require(items(requests[0]).first?["properties"] as? [String: Any])
    #expect(props["token"] == nil)
    // /import would place the event at the server's address.
    #expect(props["ip"] as? String == "0")
  }

  @Test func sendsThroughAReverseProxy() async throws {
    let requests = try await serve { server in
      var cfg = config(MixpanelConfig.euHost)
      cfg.providerConfig.proxyURL = server.url + "/mp"
      cfg.providerConfig.proxyMode = .reverseProxy
      let p = try MixpanelProvider(config: cfg)
      try await p.track(track("A"))
      try await p.flush()
    }
    #expect(requests.map(\.target) == ["/mp/track?ip=1&verbose=1"])
  }

  @Test func sendsEveryRequestToACustomProxy() async throws {
    let requests = try await serve { server in
      var cfg = config(MixpanelConfig.usHost)
      cfg.providerConfig.proxyURL = server.url + "/collect"
      cfg.providerConfig.proxyMode = .custom
      let p = try MixpanelProvider(config: cfg)
      try await p.track(track("A"))
      try await p.identify(identify)
      try await p.flush()
    }
    #expect(requests.map(\.path) == ["/collect", "/collect"])
  }

  @Test func capsBatchesAtMixpanelsLimit() async throws {
    let requests = try await serve { server in
      var cfg = config(server.url)
      cfg.providerConfig.batchSize = 5000
      let p = try MixpanelProvider(config: cfg)
      for i in 0..<2001 { try await p.track(track("\(i)")) }
      try await p.flush()
    }
    #expect(requests.map { items($0).count } == [2000, 1])
  }

  @Test func retriesRateLimitsAndServerErrorsWithTheSameBody() async throws {
    let requests = try await serve([.init(status: 429), .init(status: 503)]) { server in
      let p = try MixpanelProvider(config: config(server.url))
      try await p.track(track("A"))
      try await p.flush()
    }
    #expect(requests.count == 3)
    #expect(Set(requests.map(\.body)).count == 1)
  }

  @Test(arguments: [
    (401, "HTTP 401: Mixpanel rejected the credentials"),
    (403, "HTTP 403: Mixpanel refused the request; check that host is the project's region"),
    (413, "HTTP 413: the request is too large; lower batchSize"),
    (302, "HTTP 302: redirects are not followed"),
    (400, "HTTP 400"),
  ])
  func clientErrorsFailWithoutARetry(status: Int, message: String) async throws {
    let requests = try await serve([.init(status: status)]) { server in
      let p = try MixpanelProvider(config: config(server.url))
      try await p.track(track("A"))
      let error = await flushError(p)
      #expect(error.contains("events to \(server.url): \(message)"), "\(error)")
      #expect(!error.contains(token))
    }
    #expect(requests.count == 1)
  }

  @Test func reportsTheEventsTheImportAPIRejected() async throws {
    let body = """
      {"code":400,"error":"some data points in the request failed validation",\
      "failed_records":[{"index":0,"$insert_id":"m-A","field":"properties.time",\
      "message":"'properties.time' is invalid"},{"index":2,"$insert_id":"m-C",\
      "field":"properties.time","message":"'properties.time' is invalid"}],\
      "num_records_imported":1,"status":"Bad Request"}
      """
    let requests = try await serve([.init(status: 400, body: body)]) { server in
      var cfg = config(server.url)
      cfg.api = .import
      let p = try MixpanelProvider(config: cfg)
      for name in ["A", "B", "C"] { try await p.track(track(name)) }
      #expect(
        await flushError(p)
          == "mixpanel: Mixpanel rejected 2 of 3 events: properties.time: 'properties.time' is invalid"
      )
    }
    #expect(requests.count == 1)
  }

  @Test(arguments: [
    (
      #"{"status":0,"error":"$set must be an object"}"#,
      "Mixpanel rejected the updates: $set must be an object"
    ),
    ("0", "unexpected response; check that host is a Mixpanel API host"),
    ("<html>", "unexpected response; check that host is a Mixpanel API host"),
  ])
  func reportsWhatTheProfileAPIRejected(body: String, message: String) async throws {
    _ = try await serve([.init(body: body)]) { server in
      let p = try MixpanelProvider(config: config(server.url))
      try await p.identify(identify)
      let error = await flushError(p)
      #expect(error == "mixpanel: user profiles to \(server.url): \(message)")
    }
  }

  @Test func reportsWhatTheTrackAndGroupAPIsRejected() async throws {
    _ = try await serve([
      .init(body: #"{"status":0,"error":"event name is required"}"#),
      .init(body: #"{"status":0,"error":"bad"}"#),
    ]) { server in
      let p = try MixpanelProvider(config: config(server.url))
      try await p.track(track("A"))
      #expect(
        await flushError(p)
          == "mixpanel: events to \(server.url): Mixpanel rejected the events: event name is required"
      )
      try await p.group(GroupMessage(messageId: "m", timestamp: wireTime, groupId: "g1"))
      #expect(
        await flushError(p)
          == "mixpanel: group profiles to \(server.url): Mixpanel rejected the updates: bad")
    }
  }

  @Test func sendsEveryRequestAndJoinsTheErrors() async throws {
    let requests = try await serve([
      .init(status: 401), .init(body: #"{"status":0,"error":"bad"}"#),
    ]) { server in
      let p = try MixpanelProvider(config: config(server.url))
      try await p.track(track("A"))
      try await p.group(GroupMessage(messageId: "m", timestamp: wireTime, groupId: "g1"))
      try await p.identify(identify)
      let error = await flushError(p)
      #expect(error.hasPrefix("mixpanel: 2 requests failed: "), "\(error)")
      #expect(error.contains("HTTP 401"))
      #expect(error.contains("rejected the updates: bad"))
    }
    #expect(requests.map(\.path) == ["/track", "/engage", "/groups"])
  }

  @Test func flushesOnShutdown() async throws {
    let requests = try await serve { server in
      var cfg = config(server.url)
      cfg.providerConfig.flushInterval = 60
      let p = try MixpanelProvider(config: cfg)
      try await p.track(track("A"))
      try await Task.sleep(nanoseconds: 10_000_000)
      #expect(server.requests.isEmpty)
      try await p.shutdown()
    }
    #expect(requests.count == 1)
  }

  @Test func derivesInsertIDsAsTheOtherSDKsDo() {
    #expect(insertID("abc-123") == "abc-123")
    #expect(insertID("NULL") != "NULL")
    #expect(insertID("order:1") == insertID("order:1"))
    #expect(insertID("").count == 36)
    #expect(insertID("") != insertID(""))
  }
}

extension MixpanelServiceAccount {
  fileprivate func with(
    username: String? = nil, secret: String? = nil, projectID: String? = nil
  ) -> MixpanelServiceAccount {
    MixpanelServiceAccount(
      username: username ?? self.username, secret: secret ?? self.secret,
      projectID: projectID ?? self.projectID)
  }
}
