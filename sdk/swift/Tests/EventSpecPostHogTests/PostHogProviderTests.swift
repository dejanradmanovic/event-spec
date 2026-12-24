import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecPostHog

/// Replies in order. Each is a status and the result for each event of the batch in order
/// ("retry", "drop:events_over_quota", …), events past the list being ok; or a raw body.
private final class Replies: @unchecked Sendable {
  struct Reply {
    var status = 200
    var results: [String] = []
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
    if let body = reply.body { return .init(status: reply.status, body: body, headers: headers) }
    if reply.status != 200 || request.path.hasSuffix("/batch/") {
      return .init(status: reply.status, headers: headers)
    }
    var results: [String: Any] = [:]
    for (i, event) in batch(request).enumerated() {
      let parts = (i < reply.results.count ? reply.results[i] : "ok")
        .split(separator: ":", maxSplits: 1).map(String.init)
      var result: [String: Any] = ["result": parts[0]]
      if parts.count == 2 { result["details"] = parts[1] }
      results[event["uuid"] as? String ?? ""] = result
    }
    let data = (try? JSONSerialization.data(withJSONObject: ["results": results])) ?? Data()
    return .init(status: 200, body: String(decoding: data, as: UTF8.self))
  }
}

private func batch(_ request: TestServer.Request) -> [[String: Any]] {
  let object = try? JSONSerialization.jsonObject(with: request.body) as? [String: Any]
  return object?["batch"] as? [[String: Any]] ?? []
}

private func names(_ request: TestServer.Request) -> String {
  batch(request).map { $0["event"] as? String ?? "" }.joined(separator: " ")
}

private func track(_ name: String) -> TrackMessage {
  TrackMessage(messageId: "m-\(name)", timestamp: wireTime, eventName: name, userId: "u1")
}

private func config(_ url: String, retries: Int = 3) -> PostHogConfig {
  PostHogConfig(
    apiKey: "phc_secret_key", host: url,
    providerConfig: ProviderConfig(
      flushInterval: 0,
      retry: RetryConfig(maxRetries: retries, initialBackoff: 0.001, maxBackoff: 0.001)))
}

private func isUUID(_ s: String) -> Bool {
  s.range(
    of: "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$",
    options: .regularExpression) != nil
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

@Suite(.serialized)
struct PostHogProviderTests {
  // MARK: configuration

  @Test(arguments: [
    ("", "https://ph.example", "apiKey is required"),
    ("k", "us.i.posthog.com", "host: want an http or https URL"),
    ("k", "https://ph.example?x=1", "host: want a URL without a query"),
    ("k", "https://u:p@ph.example", "credentials don't go in the host"),
  ])
  func rejectsAnInvalidConfiguration(apiKey: String, host: String, message: String) {
    #expect {
      _ = try PostHogProvider(config: PostHogConfig(apiKey: apiKey, host: host))
    } throws: { error in
      let text = "\(error)"
      return text.contains(message) && !text.contains("u:p")
    }
  }

  @Test func reportsEveryOperation() throws {
    let provider = try PostHogProvider(config: PostHogConfig(apiKey: "k"))
    #expect(provider.metadata.name == "posthog")
    let c = provider.metadata.capabilities
    #expect(c.track && c.identify && c.group && c.page && c.alias)
  }

  @Test func redactsTheApiKeyAndProxyURL() throws {
    var cfg = PostHogConfig(apiKey: "phc_secret_key")
    cfg.providerConfig.proxyURL = "https://user:proxy-pass@proxy.example"
    cfg.providerConfig.proxyMode = .reverseProxy
    let provider = try PostHogProvider(config: cfg)
    for text in ["\(cfg)", String(reflecting: cfg), "\(provider)"] {
      #expect(!text.contains("phc_secret_key"), "\(text)")
      #expect(!text.contains("proxy-pass"), "\(text)")
      #expect(text.contains("<redacted>"))
    }
  }

  // MARK: sending

  @Test func sendsToTheDefaultHostThroughAReverseProxy() async throws {
    let requests = try await serve { server in
      var cfg = config(PostHogConfig.usHost)
      cfg.providerConfig.proxyURL = server.url + "/ph"
      cfg.providerConfig.proxyMode = .reverseProxy
      let p = try PostHogProvider(config: cfg)
      try await p.track(track("A"))
      try await p.flush()
    }
    #expect(requests.map(\.path) == ["/ph/i/v1/analytics/events"])
    #expect(requests.first?.headers["authorization"] == "Bearer phc_secret_key")
  }

  @Test func sendsCallsInOrderInOneBatch() async throws {
    let requests = try await serve { server in
      let p = try PostHogProvider(config: config(server.url))
      try await p.identify(
        IdentifyMessage(messageId: "", timestamp: wireTime, userId: "u1", traits: ["plan": "pro"]))
      try await p.track(track("A"))
      try await p.group(
        GroupMessage(messageId: "", timestamp: wireTime, userId: "u1", groupId: "acme"))
      try await p.page(PageMessage(messageId: "", timestamp: wireTime, userId: "u1", name: "Home"))
      try await p.alias(
        AliasMessage(messageId: "", timestamp: wireTime, userId: "u1", previousId: "anon"))
      try await p.flush()
    }
    #expect(requests.count == 1)
    #expect(names(requests[0]) == "$identify A $groupidentify $pageview $create_alias")
    for event in batch(requests[0]) { #expect(isUUID(event["uuid"] as? String ?? "")) }
  }

  @Test func rejectsACallPostHogWouldDrop() async throws {
    let p = try PostHogProvider(config: PostHogConfig(apiKey: "k"))
    let calls: [(String, () async throws -> Void)] = [
      (
        "neither a user ID nor an anonymous ID",
        { try await p.track(TrackMessage(messageId: "", timestamp: wireTime, eventName: "A")) }
      ),
      ("neither", { try await p.page(PageMessage(messageId: "", timestamp: wireTime, name: "H")) }),
      (
        "identify needs a user ID",
        {
          try await p.identify(
            IdentifyMessage(messageId: "", timestamp: wireTime, userId: "", anonymousId: "a"))
        }
      ),
      (
        "group needs a group ID",
        {
          try await p.group(
            GroupMessage(messageId: "", timestamp: wireTime, userId: "u1", groupId: ""))
        }
      ),
      (
        "alias needs",
        {
          try await p.alias(
            AliasMessage(messageId: "", timestamp: wireTime, userId: "u1", previousId: ""))
        }
      ),
    ]
    for (message, call) in calls {
      await #expect {
        try await call()
      } throws: { error in
        guard case PostHogError.invalidCall = error else { return false }
        return "\(error)".contains(message)
      }
    }
  }

  @Test func retriesServerErrorsWithTheSameRequestIDAndUUIDs() async throws {
    let requests = try await serve([.init(status: 503), .init(status: 404)]) { server in
      let p = try PostHogProvider(config: config(server.url))
      try await p.track(track("A"))
      try await p.flush()
    }
    #expect(requests.count == 3)
    for (i, r) in requests.enumerated() {
      #expect(r.headers["posthog-attempt"] == "\(i + 1)")
      #expect(r.headers["posthog-request-id"] == requests[0].headers["posthog-request-id"])
      #expect(batch(r).first?["uuid"] as? String == batch(requests[0]).first?["uuid"] as? String)
    }
  }

  @Test func givesEachBatchItsOwnRequestID() async throws {
    let requests = try await serve { server in
      let p = try PostHogProvider(config: config(server.url))
      for name in ["A", "B"] {
        try await p.track(track(name))
        try await p.flush()
      }
    }
    #expect(requests.count == 2)
    #expect(requests[0].headers["posthog-request-id"] != requests[1].headers["posthog-request-id"])
  }

  @Test(arguments: [
    (400, "HTTP 400"),
    (401, "HTTP 401: PostHog rejected the project API key"),
    (402, "HTTP 402: the PostHog project is over its billing quota"),
    (413, "HTTP 413: the request is too large"),
    (302, "HTTP 302: redirects are not followed"),
  ])
  func clientErrorsFailWithoutARetry(status: Int, message: String) async throws {
    let requests = try await serve([.init(status: status)]) { server in
      let p = try PostHogProvider(config: config(server.url))
      try await p.track(track("A"))
      await #expect {
        try await p.flush()
      } throws: { error in
        "\(error)".contains(message) && !"\(error)".contains("phc_secret_key")
      }
    }
    #expect(requests.count == 1)
  }

  @Test func resendsOnlyTheEventsToRetry() async throws {
    let requests = try await serve([.init(results: ["ok", "retry:not_persisted", "ok"])]) {
      server in
      let p = try PostHogProvider(config: config(server.url))
      for name in ["A", "B", "C"] { try await p.track(track(name)) }
      try await p.flush()
    }
    #expect(requests.count == 2)
    #expect(names(requests[1]) == "B")
    #expect(requests[1].headers["posthog-request-id"] == requests[0].headers["posthog-request-id"])
    #expect(requests[1].headers["posthog-attempt"] == "2")
  }

  @Test func reportsDroppedEvents() async throws {
    let requests = try await serve([
      .init(results: ["drop:events_over_quota", "ok", "warning:person_processing_disabled"])
    ]) { server in
      let p = try PostHogProvider(config: config(server.url))
      for name in ["A", "B", "C"] { try await p.track(track(name)) }
      await #expect(
        throws: PostHogError.dropped(count: 1, total: 3, reasons: ["events_over_quota"])
      ) {
        try await p.flush()
      }
    }
    #expect(requests.count == 1)
  }

  @Test func givesUpOnEventsStillToRetry() async throws {
    let replies = Array(repeating: Replies.Reply(results: ["retry"]), count: 5)
    let requests = try await serve(replies) { server in
      let p = try PostHogProvider(config: config(server.url, retries: 2))
      try await p.track(track("A"))
      await #expect(throws: PostHogError.notStored(count: 1, attempts: 3)) {
        try await p.flush()
      }
    }
    #expect(requests.count == 3)
  }

  @Test func aSuccessWithoutResultsFails() async throws {
    let requests = try await serve([.init(body: #"{"status":1}"#)]) { server in
      let p = try PostHogProvider(config: config(server.url))
      try await p.track(track("A"))
      await #expect(throws: PostHogError.missingResults(host: server.url)) {
        try await p.flush()
      }
    }
    #expect(requests.count == 1)
  }

  @Test func legacyBatchSendsTheKeyInTheBody() async throws {
    let requests = try await serve([.init(status: 200), .init(status: 503)]) { server in
      var cfg = config(server.url)
      cfg.api = .batch
      let p = try PostHogProvider(config: cfg)
      try await p.track(track("A"))
      try await p.flush()
      try await p.track(track("B"))
      try await p.flush()
    }
    #expect(requests.count == 3)
    #expect(requests[0].path == "/batch/")
    #expect(requests[0].headers["authorization"] == nil)
    #expect(requests[0].bodyText.contains(#""api_key":"phc_secret_key""#))
  }

  @Test func derivesEventUUIDsAsTheOtherSDKsDo() {
    #expect(
      eventUUID("ABCDEF01-2345-6789-ABCD-EF0123456789") == "abcdef01-2345-6789-abcd-ef0123456789")
    #expect(eventUUID("msg-1") == "688f4877-4ce3-5a23-9833-f56cc57e134a")
    #expect(eventUUID("msg-2") == "06956ed3-54e9-530d-978f-926a5912748f")
    let random = eventUUID("")
    #expect(isUUID(random))
    #expect(random != eventUUID(""))
  }

  @Test func sha1MatchesKnownVectors() {
    func hex(_ s: String) -> String {
      sha1(Array(s.utf8)).map { String(format: "%02x", $0) }.joined()
    }
    #expect(hex("") == "da39a3ee5e6b4b0d3255bfef95601890afd80709")
    #expect(hex("abc") == "a9993e364706816aba3e25717850c26c9cd0d89d")
    #expect(hex(String(repeating: "a", count: 1000)) == "291e9a6c66994949b57ba5e650361e98fc36b1ba")
  }
}
