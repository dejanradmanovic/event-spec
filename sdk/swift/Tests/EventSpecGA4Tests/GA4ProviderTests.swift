import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecGA4

/// Answers with the queued replies in order, then with 204.
private final class Replies: @unchecked Sendable {
  private let lock = NSLock()
  private var pending: [TestServer.Reply]

  init(_ replies: [TestServer.Reply] = []) { pending = replies }

  func handle(_ request: TestServer.Request) -> TestServer.Reply {
    lock.lock()
    defer { lock.unlock() }
    var reply = pending.isEmpty ? TestServer.Reply(status: 204) : pending.removeFirst()
    if (300..<400).contains(reply.status) { reply.headers["Location"] = "/elsewhere" }
    return reply
  }
}

private let secret = "api-secret-1"

private func server(_ replies: [TestServer.Reply] = []) throws -> TestServer {
  let r = Replies(replies)
  return try TestServer { r.handle($0) }
}

private func config(_ url: String, _ edit: (inout GA4Config) -> Void = { _ in }) -> GA4Config {
  var c = GA4Config(
    apiKey: secret, measurementID: "G-TEST",
    providerConfig: ProviderConfig(
      proxyURL: url, proxyMode: .reverseProxy, flushInterval: 0,
      retry: RetryConfig(initialBackoff: 0.001, maxBackoff: 0.001, jitter: false)))
  edit(&c)
  return c
}

private func track(
  _ name: String, _ props: [String: Any?] = [:], anonymousID: String = "client-1"
) -> TrackMessage {
  TrackMessage(
    messageId: "m", timestamp: wireTime, eventName: name, properties: props,
    anonymousId: anonymousID)
}

private func body(_ r: TestServer.Request) -> [String: Any] {
  (try? JSONSerialization.jsonObject(with: r.body)) as? [String: Any] ?? [:]
}

private func params(_ r: TestServer.Request) -> [String: Any] {
  ((body(r)["events"] as? [[String: Any]])?.first?["params"] as? [String: Any]) ?? [:]
}

private func message(_ error: any Error) -> String { "\(error)" }

@Suite struct GA4ProviderTests {
  @Test func rejectsAnInvalidConfiguration() {
    let cases: [((inout GA4Config) -> Void, String)] = [
      ({ $0.apiKey = "" }, "apiKey is required"),
      ({ $0.measurementID = "" }, "measurementID (a web data stream) or firebaseAppID"),
      ({ $0.firebaseAppID = "1:2:android:3" }, "not both"),
    ]
    for (edit, want) in cases {
      #expect {
        _ = try GA4Provider(config: config("http://127.0.0.1:1", edit))
      } throws: { message($0).contains(want) }
    }
  }

  @Test func redactsTheSecretAndTheProxyURL() throws {
    let p = try GA4Provider(config: config("https://u:pw@proxy.example"))
    for s in [p.description, p.debugDescription, "\(config("https://u:pw@proxy.example"))"] {
      #expect(s.contains("measurementID: G-TEST"))
      #expect(!s.contains(secret))
      #expect(!s.contains("pw@"))
    }
  }

  @Test func reportsItsCapabilities() throws {
    let caps = try GA4Provider(config: config("http://x")).metadata.capabilities
    #expect(caps.track && caps.identify && caps.page && !caps.group && !caps.alias)
    let off = try GA4Provider(
      config: config("http://x") { $0.disableIdentifyUserProperties = true })
    #expect(!off.metadata.capabilities.identify)
  }

  @Test func sendsToTheStreamAndAProxyQuery() async throws {
    let s = try server()
    defer { s.stop() }
    let p = try GA4Provider(config: config(s.url))
    try await p.track(track("ok"))
    try await p.flush()
    let custom = try GA4Provider(
      config: config(s.url) {
        $0.region = .eu
        $0.providerConfig.proxyMode = .custom
        $0.providerConfig.proxyURL = "\(s.url)/collect?k=v"
      })
    try await custom.track(track("ok"))
    try await custom.flush()
    #expect(
      s.requests.map(\.target) == [
        "/mp/collect?api_secret=api-secret-1&measurement_id=G-TEST",
        "/collect?api_secret=api-secret-1&k=v&measurement_id=G-TEST",
      ])
  }

  @Test func throwsForUnsupportedOperations() async throws {
    let p = try GA4Provider(config: config("http://x"))
    await #expect(throws: ProviderError.self) {
      try await p.group(
        GroupMessage(messageId: "m", timestamp: wireTime, userId: "u", groupId: "g"))
    }
    await #expect(throws: ProviderError.self) {
      try await p.alias(
        AliasMessage(messageId: "m", timestamp: wireTime, userId: "u", previousId: "p"))
    }
    let off = try GA4Provider(
      config: config("http://x") { $0.disableIdentifyUserProperties = true })
    await #expect(throws: ProviderError.self) {
      try await off.identify(
        IdentifyMessage(messageId: "m", timestamp: wireTime, userId: "u", traits: ["a": 1]))
    }
  }

  @Test func rejectsWhatGA4Drops() async throws {
    let p = try GA4Provider(config: config("http://x"))
    var many: [String: Any?] = [:]
    for i in 0..<26 { many["p\(i)"] = i }
    var huge: [String: Any?] = [:]
    for i in 0..<25 {
      huge["p\(i)"] = String(repeating: "x", count: GA4Config.maxRequestBytes / 25)
    }
    let cases: [(TrackMessage, String)] = [
      (track(String(repeating: "a", count: 41)), "is 41 characters; GA4 takes at most 40"),
      (track("1abc"), "must start with a letter"),
      (track("session_start"), "is reserved by GA4"),
      (track("screen_view"), "only allowed for app data streams"),
      (track("ok", ["ga_x": 1]), "\"ga_x\" is reserved"),
      (track("ok", ["firebase_conversion": 1]), "is reserved"),
      (track("ok", many), "has 26 parameters; GA4 takes at most 25"),
      (track("ok", ["n": Double.nan]), "is not a finite number"),
      (track("ok", ["d": wireTime]), "GA4 takes strings, numbers and booleans"),
      (
        track("ok", ["o": ["a": String(repeating: "x", count: 100)] as [String: Any]]),
        "parameter \"o\" is 108 characters as JSON; GA4 takes at most 100"
      ),
      (track("ok", ["o": ["n": Double.infinity] as [String: Any]]), "can't be sent as JSON"),
      (track("ok", ["items": ["a": 1] as [String: Any]]), "items parameter is an object"),
      (track("ok", ["items": [1.5] as [Any]]), "items[0] is a number"),
      (
        track("ok", ["items": [["a": [String(repeating: "x", count: 100)]]] as [Any]]),
        "items[0].a is 104 characters as JSON"
      ),
      (track("ok", anonymousID: ""), "needs one as the client_id"),
      (track("ok", huge), "a GA4 request must be under 130 kB"),
    ]
    for (msg, want) in cases {
      await #expect {
        try await p.track(msg)
      } throws: { message($0).contains(want) }
    }
    let app = try GA4Provider(
      config: config("http://x") {
        $0.measurementID = ""
        $0.firebaseAppID = "1:2:android:3"
      })
    await #expect {
      try await app.track(track("ok", anonymousID: ""))
    } throws: { message($0).contains("needs one as the app_instance_id") }
  }

  @Test func rejectsTraitsGA4Drops() async throws {
    let p = try GA4Provider(config: config("http://x"))
    var many: [String: Any?] = [:]
    for i in 0..<26 { many["t\(i)"] = i }
    let cases: [([String: Any?], String)] = [
      ([String(repeating: "a", count: 25): 1], "is 25 characters; GA4 takes at most 24"),
      (["user_id": "x"], "is reserved by GA4"),
      (["google_x": "x"], "is reserved by GA4"),
      (
        ["plan": String(repeating: "x", count: 37)],
        "\"plan\" is 37 characters; GA4 takes at most 36"
      ),
      (
        ["address": ["city": String(repeating: "x", count: 30)] as [String: Any]],
        "\"address\" is 41 characters"
      ),
      (many, "has 26 user properties"),
    ]
    for (traits, want) in cases {
      await #expect {
        try await p.identify(
          IdentifyMessage(messageId: "m", timestamp: wireTime, userId: "u", traits: traits))
      } throws: { message($0).contains(want) }
    }
    await #expect {
      try await p.identify(
        IdentifyMessage(messageId: "m", timestamp: wireTime, userId: "", traits: [:]))
    } throws: { message($0).contains("neither a user ID nor an anonymous ID") }
  }

  @Test func sendsNestedValuesAsJSON() async throws {
    let s = try server()
    defer { s.stop() }
    let p = try GA4Provider(config: config(s.url))
    try await p.identify(
      IdentifyMessage(
        messageId: "m", timestamp: wireTime, userId: "", anonymousId: "client-1",
        traits: ["opt_in": true, "tags": ["a", "b"], "plan": "pro"]))
    try await p.track(
      track(
        "checkout",
        [
          "address": ["zip": "11000", "city": "Belgrade", "html": "<&>"] as [String: Any],
          "when": ["at": Date(timeIntervalSince1970: 1_767_225_600)] as [String: Any],
          "optional": ["x": Int?.none as Any, "y": Int?(2) as Any] as [String: Any],
          "items": [["item_id": "a", "dims": ["w": 2, "h": 1] as [String: Any]]] as [Any],
        ]))
    try await p.flush()
    let got = params(try #require(s.requests.first))
    #expect(got["address"] as? String == #"{"city":"Belgrade","html":"<&>","zip":"11000"}"#)
    #expect(got["when"] as? String == #"{"at":"2026-01-01T00:00:00.000Z"}"#)
    #expect(got["optional"] as? String == #"{"x":null,"y":2}"#)
    let item = (got["items"] as? [[String: Any]])?.first
    #expect(item?["dims"] as? String == #"{"h":1,"w":2}"#)
    let props = body(try #require(s.requests.first))["user_properties"] as? [String: [String: Any]]
    #expect(props?["opt_in"]?["value"] as? String == "true")
    #expect(props?["tags"]?["value"] as? String == #"["a","b"]"#)
    #expect(props?["plan"]?["value"] as? String == "pro")
  }

  @Test func allowsLongerJSONFor360() async throws {
    let long: [String: Any?] = ["o": ["a": String(repeating: "x", count: 200)] as [String: Any]]
    await #expect(throws: GA4Error.self) {
      try await GA4Provider(config: config("http://x")).track(track("ok", long))
    }
    let p360 = try GA4Provider(config: config("http://x") { $0.analytics360 = true })
    try await p360.track(track("ok", long))
    await #expect {
      try await p360.track(
        track("ok", ["o": ["a": String(repeating: "x", count: 500)] as [String: Any]]))
    } throws: { message($0).contains("at most 500") }
  }

  @Test func writesNumbersAsGoDoes() throws {
    let cases: [(Any, String)] = [
      (3.0, "3"), (1e21, "1e+21"), (1e20, "100000000000000000000"), (1e-7, "1e-7"),
      (1.5e-7, "1.5e-7"), (1e-6, "0.000001"), (-2.5e22, "-2.5e+22"), (0.1, "0.1"), (-0.0, "-0"),
      (Float(0.1), "0.1"), (Int64(9_007_199_254_740_993), "9007199254740993"), (123.456, "123.456"),
    ]
    for (v, want) in cases { #expect(try GA4JSON.encode(v) == want, "\(v)") }
    #expect(try GA4JSON.encode("a\u{2028}\u{01}\u{08}\u{0C}") == #""a\u2028\u0001\b\f""#)
  }

  @Test func retriesThrottlingAndServerErrors() async throws {
    let s = try server([.init(status: 429), .init(status: 500), .init(status: 503)])
    defer { s.stop() }
    let p = try GA4Provider(config: config(s.url))
    try await p.track(track("ok"))
    try await p.flush()
    #expect(s.requests.count == 4)
    #expect(Set(s.requests.map(\.body)).count == 1)
  }

  @Test func failsOther4xxWithoutRetrying() async throws {
    let s = try server([.init(status: 400)])
    defer { s.stop() }
    let p = try GA4Provider(config: config(s.url))
    try await p.track(track("ok"))
    await #expect(
      throws: GA4Error.unexpectedStatus(400, label: "1 event to www.google-analytics.com")
    ) {
      try await p.flush()
    }
    #expect(s.requests.count == 1)
  }

  @Test func doesNotFollowRedirects() async throws {
    let s = try server([.init(status: 302)])
    defer { s.stop() }
    let p = try GA4Provider(config: config(s.url))
    try await p.track(track("ok"))
    await #expect {
      try await p.flush()
    } throws: { message($0).contains("HTTP 302: redirects are not followed") }
    #expect(s.requests.count == 1)
  }

  @Test func keepsTheSecretOutOfANetworkError() async throws {
    let p = try GA4Provider(
      config: config("http://127.0.0.1:1") { $0.providerConfig.retry.maxRetries = 0 })
    try await p.track(track("ok"))
    await #expect {
      try await p.flush()
    } throws: { message($0).contains("request failed") && !message($0).contains(secret) }
  }

  @Test func failsOnValidationMessagesInDebugMode() async throws {
    let s = try server([
      .init(
        status: 200,
        body:
          #"{"validationMessages":[{"fieldPath":"events[0].name","description":"bad","validationCode":"NAME_INVALID"}]}"#
      )
    ])
    defer { s.stop() }
    let p = try GA4Provider(config: config(s.url) { $0.debug = true })
    try await p.track(track("ok"))
    await #expect {
      try await p.flush()
    } throws: {
      message($0).contains("the validation server reports events[0].name: NAME_INVALID: bad")
    }
    #expect(s.requests.first?.path == "/debug/mp/collect")
  }

  @Test func attemptsEveryRequestOfAFlush() async throws {
    let s = try server([.init(status: 400), .init(status: 400)])
    defer { s.stop() }
    let p = try GA4Provider(config: config(s.url))
    try await p.track(track("a", anonymousID: "c1"))
    try await p.track(track("b", anonymousID: "c2"))
    await #expect {
      try await p.flush()
    } throws: { message($0).contains("ga4: 2 requests failed") }
    #expect(s.requests.count == 2)
  }

  @Test func sendsTheIPAddressAsIPOverride() async throws {
    let s = try server()
    defer { s.stop() }
    let p = try GA4Provider(config: config(s.url))
    var msg = track("ok")
    msg.context = MessageContext(ipAddress: "9.9.9.9")
    try await p.track(msg)
    try await p.flush()
    #expect(body(try #require(s.requests.first))["ip_override"] as? String == "9.9.9.9")
  }

  @Test func forgetsTheUserSeenLongestAgo() {
    let u = Users(limit: 2)
    u.merge("a", ["x": 1])
    u.merge("b", ["x": 2])
    _ = u.get("a")
    u.merge("c", ["x": 3])
    #expect(u.get("b") == nil)
    #expect(u.get("a")?["x"] as? Int == 1)
    #expect(u.count == 2)
  }
}
