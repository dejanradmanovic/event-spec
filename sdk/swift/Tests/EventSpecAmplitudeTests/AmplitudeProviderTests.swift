import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecAmplitude

/// Records requests and answers from a script: each entry is a status code or an error, and the
/// last entry repeats once the script runs out.
final class FakeTransport: HTTPTransport, @unchecked Sendable {
  enum Reply {
    case status(Int)
    case failure(any Error)
  }

  private let lock = NSLock()
  private var script: [Reply]
  private var recorded: [HTTPRequest] = []

  init(_ script: [Reply] = [.status(200)]) {
    self.script = script
  }

  var requests: [HTTPRequest] {
    lock.lock()
    defer { lock.unlock() }
    return recorded
  }

  private func record(_ request: HTTPRequest) -> Reply {
    lock.lock()
    defer { lock.unlock() }
    recorded.append(request)
    return script.count > 1 ? script.removeFirst() : script[0]
  }

  func send(_ request: HTTPRequest) async throws -> HTTPResponse {
    switch record(request) {
    case .status(let code): return HTTPResponse(statusCode: code)
    case .failure(let error): throw error
    }
  }
}

struct NetworkDown: Error {}

/// 2026-01-01T12:00:00.123Z, the timestamp the Go fixtures were generated with.
let fixtureTime = Date(timeIntervalSince1970: 1_767_268_800.123)

func makeProvider(
  _ transport: FakeTransport,
  _ configure: (inout ProviderConfig) -> Void = { _ in }
) throws -> AmplitudeProvider {
  var pc = ProviderConfig(batchSize: 1000, flushInterval: 0)
  pc.retry = RetryConfig(initialBackoff: 0.001, maxBackoff: 0.01)
  pc.rateLimit = RateLimitConfig(requestsPerSecond: 0)
  configure(&pc)
  return try AmplitudeProvider(
    config: AmplitudeConfig(
      apiKey: "test-api-key", endpoint: "https://amp.test/batch", providerConfig: pc),
    transport: transport)
}

/// Parses and re-serializes with sorted keys, so payloads compare as JSON values rather than as
/// text that depends on number formatting or key order.
func canonical(_ data: Data) throws -> String {
  let object = try JSONSerialization.jsonObject(with: data)
  let out = try JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
  return String(decoding: out, as: UTF8.self)
}

func canonical(_ json: String) throws -> String {
  try canonical(Data(json.utf8))
}

func body(_ transport: FakeTransport, _ index: Int = 0) throws -> [String: Any] {
  let request = try #require(transport.requests.count > index ? transport.requests[index] : nil)
  return try #require(JSONSerialization.jsonObject(with: request.body) as? [String: Any])
}

struct AmplitudePayloadTests {
  // Expected payloads were produced by the Go provider (provider/amplitude) from the same input,
  // by sending it to an httptest server and capturing the request body.

  @Test func trackBatchMatchesGo() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport)
    let long = String(repeating: "é", count: 1030)
    let emoji = String(repeating: "🚀", count: 1030)

    try await provider.track(
      TrackMessage(
        messageId: "msg-001", timestamp: fixtureTime, eventName: "Button Clicked",
        properties: [
          "button": "signup", "count": 3.0, "qty": 2,
          "nested": ["tags": ["a", long], "ok": true] as [String: Any],
          "long": long, "emoji": emoji,
        ],
        userId: "user-42", anonymousId: "anon-99"))
    try await provider.track(
      TrackMessage(
        messageId: "msg-002", timestamp: fixtureTime.addingTimeInterval(1),
        eventName: "Session Started", anonymousId: "anon-99"))
    try await provider.flush()

    let e1024 = String(repeating: "é", count: 1024)
    let r1024 = String(repeating: "🚀", count: 1024)
    let expected = #"""
      {"api_key":"test-api-key","events":[{"user_id":"user-42","device_id":"anon-99","event_type":"Button Clicked","time":1767268800123,"event_properties":{"button":"signup","count":3,"emoji":"\#(r1024)","long":"\#(e1024)","nested":{"ok":true,"tags":["a","\#(e1024)"]},"qty":2},"insert_id":"msg-001"},{"device_id":"anon-99","event_type":"Session Started","time":1767268801123,"insert_id":"msg-002"}]}
      """#
    #expect(transport.requests.count == 1)
    #expect(try canonical(transport.requests[0].body) == canonical(expected))
  }

  @Test func identifyMatchesGo() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport).identify(
      IdentifyMessage(
        messageId: "msg-010", timestamp: fixtureTime, userId: "user-1", anonymousId: "anon-1",
        traits: ["email": "user@example.com", "plan": "pro"]))

    let expected = #"""
      {"api_key":"test-api-key","events":[{"user_id":"user-1","device_id":"anon-1","event_type":"$identify","time":1767268800123,"user_properties":{"$set":{"email":"user@example.com","plan":"pro"}},"insert_id":"msg-010"}]}
      """#
    #expect(try canonical(transport.requests[0].body) == canonical(expected))
  }

  @Test func groupMatchesGo() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport).group(
      GroupMessage(
        messageId: "msg-020", timestamp: fixtureTime, userId: "user-1", anonymousId: "anon-1",
        groupId: "acme-corp", traits: ["plan": "enterprise", "seats": 50]))

    let expected = #"""
      {"api_key":"test-api-key","events":[{"user_id":"user-1","device_id":"anon-1","event_type":"$groupidentify","time":1767268800123,"group_type":"group","group_value":"acme-corp","group_properties":{"$set":{"plan":"enterprise","seats":50}},"insert_id":"msg-020"}]}
      """#
    #expect(try canonical(transport.requests[0].body) == canonical(expected))
  }

  @Test func aliasMatchesGo() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport).alias(
      AliasMessage(
        messageId: "msg-030", timestamp: fixtureTime, userId: "user-new", previousId: "anon-old"))

    let expected = #"""
      {"api_key":"test-api-key","events":[{"user_id":"user-new","device_id":"anon-old","event_type":"$identify","time":1767268800123,"insert_id":"msg-030"}]}
      """#
    #expect(try canonical(transport.requests[0].body) == canonical(expected))
  }

  @Test func messageContextMatchesGo() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport)
    try await provider.track(
      TrackMessage(
        messageId: "msg-040", timestamp: fixtureTime, eventName: "ctx_test",
        properties: ["button": "kept"], userId: "user-1",
        context: MessageContext(
          ipAddress: "1.2.3.4", userAgent: "UA/1.0", locale: "en-US", timezone: "Europe/Belgrade",
          app: ["platform": "mobile"], os: ["name": "iOS"],
          extra: [
            "session_id": "sess-abc", "button": "from-context",
            "long_ctx": String(repeating: "x", count: 1500),
          ])))
    try await provider.flush()

    let x1024 = String(repeating: "x", count: 1024)
    let expected = #"""
      {"api_key":"test-api-key","events":[{"user_id":"user-1","event_type":"ctx_test","time":1767268800123,"event_properties":{"button":"kept","long_ctx":"\#(x1024)","session_id":"sess-abc"},"insert_id":"msg-040","ip":"1.2.3.4","language":"en-US","os_name":"iOS","platform":"mobile"}]}
      """#
    #expect(try canonical(transport.requests[0].body) == canonical(expected))
  }

  @Test func requestIsAJSONPost() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport).alias(
      AliasMessage(messageId: "m", timestamp: fixtureTime, userId: "u", previousId: "p"))

    let request = try #require(transport.requests.first)
    #expect(request.method == "POST")
    #expect(request.url.absoluteString == "https://amp.test/batch")
    #expect(request.headers["Content-Type"] == "application/json")
    #expect(request.headers["Accept"] == "application/json")
  }

  @Test func nestedNilsDatesAndBooleansEncode() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport)
    try await provider.track(
      TrackMessage(
        messageId: "m", timestamp: fixtureTime, eventName: "E",
        properties: [
          "nested": ["gone": nil, "flag": false] as [String: Any?],
          "when": Date(timeIntervalSince1970: 0),
          "ns_one": NSNumber(value: 1),
          "ns_true": NSNumber(value: true),
        ]))
    try await provider.flush()

    let props = try #require(
      (try body(transport)["events"] as? [[String: Any]])?.first?["event_properties"]
        as? [String: Any])
    let nested = try #require(props["nested"] as? [String: Any])
    #expect(nested["gone"] is NSNull)
    #expect(nested["flag"] as? Bool == false)
    #expect(props["when"] as? String == "1970-01-01T00:00:00.000Z")
    #expect(props["ns_one"] as? Int == 1)
    #expect(props["ns_true"] as? Bool == true)
  }

  @Test func unencodableValuesAreRejectedAtTrackTime() async throws {
    struct Opaque {}
    let transport = FakeTransport()
    let provider = try makeProvider(transport)

    for value in [
      Double.nan as Any, Double.infinity, Opaque(), ["deep": [Float.nan]] as [String: Any],
    ] {
      await #expect(throws: AmplitudeError.self) {
        try await provider.track(
          TrackMessage(
            messageId: "m", timestamp: fixtureTime, eventName: "E", properties: ["v": value]))
      }
    }
    try await provider.track(
      TrackMessage(messageId: "ok", timestamp: fixtureTime, eventName: "Fine"))
    try await provider.flush()

    let events = try #require(try body(transport)["events"] as? [[String: Any]])
    #expect(events.map { $0["event_type"] as? String } == ["Fine"])
  }
}

struct AmplitudeProviderTests {
  @Test func metadataDeclaresCapabilities() throws {
    let provider = try makeProvider(FakeTransport())
    #expect(provider.metadata.name == "amplitude")
    #expect(!provider.metadata.version.isEmpty)
    #expect(
      provider.metadata.capabilities
        == ProviderCapabilities(track: true, identify: true, group: true, page: false, alias: true))
    #expect(provider.hooks.isEmpty)
  }

  @Test func pageIsUnsupported() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport)
    await #expect(throws: ProviderError.unsupportedOperation(.page)) {
      try await provider.page(PageMessage(messageId: "m", timestamp: fixtureTime, name: "Home"))
    }
    #expect(transport.requests.isEmpty)
  }

  @Test func tracksAreBatchedAndFlushed() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport) { $0.batchSize = 2 }
    for i in 1...5 {
      try await provider.track(
        TrackMessage(messageId: "m\(i)", timestamp: fixtureTime, eventName: "E\(i)"))
    }
    #expect(transport.requests.count == 2)
    try await provider.flush()

    let sizes = try (0..<transport.requests.count).map {
      (try body(transport, $0)["events"] as? [Any])?.count
    }
    #expect(sizes == [2, 2, 1])
  }

  @Test func identifyGroupAndAliasBypassTheQueue() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport)
    try await provider.track(
      TrackMessage(messageId: "t", timestamp: fixtureTime, eventName: "Queued"))
    try await provider.identify(
      IdentifyMessage(messageId: "i", timestamp: fixtureTime, userId: "u"))
    try await provider.group(GroupMessage(messageId: "g", timestamp: fixtureTime, groupId: "acme"))
    try await provider.alias(
      AliasMessage(messageId: "a", timestamp: fixtureTime, userId: "u", previousId: "p"))

    #expect(transport.requests.count == 3)
    try await provider.flush()
    #expect(transport.requests.count == 4)
  }

  @Test func shutdownFlushesAndRejectsFurtherTracks() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport)
    try await provider.track(TrackMessage(messageId: "t", timestamp: fixtureTime, eventName: "E"))
    try await provider.shutdown()

    #expect(transport.requests.count == 1)
    await #expect(throws: QueueError.closed) {
      try await provider.track(
        TrackMessage(messageId: "t2", timestamp: fixtureTime, eventName: "E"))
    }
  }

  // MARK: - Retry

  @Test func retryableStatusesAreRetried() async throws {
    let transport = FakeTransport([.status(503), .status(429), .status(200)])
    try await makeProvider(transport).alias(
      AliasMessage(messageId: "a", timestamp: fixtureTime, userId: "u", previousId: "p"))
    #expect(transport.requests.count == 3)
  }

  @Test func networkErrorsAreRetried() async throws {
    let transport = FakeTransport([.failure(NetworkDown()), .status(200)])
    try await makeProvider(transport).alias(
      AliasMessage(messageId: "a", timestamp: fixtureTime, userId: "u", previousId: "p"))
    #expect(transport.requests.count == 2)
  }

  @Test func nonRetryableStatusFailsImmediately() async throws {
    let transport = FakeTransport([.status(400)])
    let provider = try makeProvider(transport)
    await #expect(throws: AmplitudeError.unexpectedStatus(400)) {
      try await provider.alias(
        AliasMessage(messageId: "a", timestamp: fixtureTime, userId: "u", previousId: "p"))
    }
    #expect(transport.requests.count == 1)
  }

  @Test func retriesStopAtMaxRetries() async throws {
    let transport = FakeTransport([.status(500)])
    let provider = try makeProvider(transport) { $0.retry.maxRetries = 2 }
    await #expect(throws: AmplitudeError.unexpectedStatus(500)) {
      try await provider.alias(
        AliasMessage(messageId: "a", timestamp: fixtureTime, userId: "u", previousId: "p"))
    }
    #expect(transport.requests.count == 3)
  }

  @Test func zeroMaxRetriesMakesOneAttempt() async throws {
    let transport = FakeTransport([.failure(NetworkDown())])
    let provider = try makeProvider(transport) { $0.retry.maxRetries = 0 }
    await #expect(throws: AmplitudeError.self) {
      try await provider.alias(
        AliasMessage(messageId: "a", timestamp: fixtureTime, userId: "u", previousId: "p"))
    }
    #expect(transport.requests.count == 1)
  }

  // MARK: - Proxy

  @Test func proxyModesRewriteTheURL() throws {
    let endpoint = AmplitudeConfig.defaultEndpoint
    let cases: [(ProxyMode, String?, String)] = [
      (.direct, "https://proxy.example.com/amp", endpoint),
      (.reverseProxy, nil, endpoint),
      (.reverseProxy, "https://proxy.example.com", "https://proxy.example.com/batch"),
      (.reverseProxy, "https://proxy.example.com/", "https://proxy.example.com/batch"),
      (
        .reverseProxy, "https://proxy.example.com:8443/amp/",
        "https://proxy.example.com:8443/amp/batch"
      ),
      (.custom, "https://collect.example.com/a/b", "https://collect.example.com/a/b"),
    ]
    for (mode, proxy, want) in cases {
      let config = ProviderConfig(proxyURL: proxy, proxyMode: mode)
      #expect(
        try effectiveURL(endpoint: endpoint, config: config).absoluteString == want,
        "\(mode) \(proxy ?? "nil")")
    }
  }

  @Test func requestsGoToTheProxy() async throws {
    let transport = FakeTransport()
    let provider = try AmplitudeProvider(
      config: AmplitudeConfig(
        apiKey: "k",
        providerConfig: ProviderConfig(
          proxyURL: "https://analytics.example.com/amp", proxyMode: .reverseProxy,
          rateLimit: RateLimitConfig(requestsPerSecond: 0))),
      transport: transport)
    try await provider.alias(
      AliasMessage(messageId: "a", timestamp: fixtureTime, userId: "u", previousId: "p"))

    #expect(
      transport.requests.first?.url.absoluteString == "https://analytics.example.com/amp/batch")
  }

  @Test func invalidURLsAreRejectedAtInit() {
    #expect(throws: AmplitudeError.invalidURL("not a url")) {
      _ = try AmplitudeProvider(config: AmplitudeConfig(apiKey: "k", endpoint: "not a url"))
    }
    #expect(throws: AmplitudeError.invalidURL("::bad")) {
      _ = try AmplitudeProvider(
        config: AmplitudeConfig(
          apiKey: "k", providerConfig: ProviderConfig(proxyURL: "::bad", proxyMode: .custom)))
    }
  }

  // MARK: - Rate limiting

  @Test func rateLimitSpacesRequests() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport) {
      $0.rateLimit = RateLimitConfig(requestsPerSecond: 20, burstSize: 1)
    }
    let start = ProcessInfo.processInfo.systemUptime
    for i in 0..<4 {
      try await provider.alias(
        AliasMessage(messageId: "a\(i)", timestamp: fixtureTime, userId: "u", previousId: "p"))
    }
    let elapsed = ProcessInfo.processInfo.systemUptime - start

    // One request from the full bucket, then three at 20/s: at least ~150 ms.
    #expect(elapsed >= 0.12)
    #expect(transport.requests.count == 4)
  }

  @Test func retriesAreRateLimitedToo() async throws {
    let transport = FakeTransport([.status(503), .status(503), .status(503), .status(200)])
    let provider = try makeProvider(transport) {
      $0.rateLimit = RateLimitConfig(requestsPerSecond: 20, burstSize: 1)
    }
    let start = ProcessInfo.processInfo.systemUptime
    try await provider.alias(
      AliasMessage(messageId: "a", timestamp: fixtureTime, userId: "u", previousId: "p"))
    let elapsed = ProcessInfo.processInfo.systemUptime - start

    // Backoff is capped at 10 ms, so the spacing comes from the limiter: ~150 ms for 4 attempts.
    #expect(elapsed >= 0.12)
    #expect(transport.requests.count == 4)
  }

  @Test func extremeRatesDoNotTrap() async throws {
    let huge = try #require(RateLimiter(RateLimitConfig(requestsPerSecond: 1e300)))
    try await huge.acquire()
    #expect(RateLimiter(RateLimitConfig(requestsPerSecond: 1e-300)) != nil)
    #expect(nanoseconds(1e300) == UInt64.max)
    #expect(nanoseconds(.infinity) == UInt64.max)
    #expect(nanoseconds(.nan) == 0)
    #expect(nanoseconds(-1) == 0)
  }

  @Test func initialBackoffIsCappedByMaxBackoff() async throws {
    let transport = FakeTransport([.status(503), .status(200)])
    let provider = try makeProvider(transport) {
      $0.retry = RetryConfig(initialBackoff: 3600, maxBackoff: 0.01)
    }
    try await provider.alias(
      AliasMessage(messageId: "a", timestamp: fixtureTime, userId: "u", previousId: "p"))
    #expect(transport.requests.count == 2)
  }

  // MARK: - Timestamps

  @Test func unrepresentableTimestampsThrowInsteadOfTrapping() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport)
    for far in [1e300, -1e300] {
      let t = Date(timeIntervalSince1970: far)
      await #expect(throws: AmplitudeError.unencodableValue(path: "time", type: "Date")) {
        try await provider.track(TrackMessage(messageId: "t", timestamp: t, eventName: "E"))
      }
      await #expect(throws: AmplitudeError.self) {
        try await provider.identify(IdentifyMessage(messageId: "i", timestamp: t, userId: "u"))
      }
      await #expect(throws: AmplitudeError.self) {
        try await provider.group(GroupMessage(messageId: "g", timestamp: t, groupId: "acme"))
      }
      await #expect(throws: AmplitudeError.self) {
        try await provider.alias(
          AliasMessage(messageId: "a", timestamp: t, userId: "u", previousId: "p"))
      }
    }
    try await provider.flush()
    #expect(transport.requests.isEmpty)
    #expect(try AmplitudeMapper.milliseconds(Date(timeIntervalSince1970: -0.0005)) == -1)
  }

  // MARK: - Secrets

  @Test func apiKeyNeverAppearsInDescriptionsOrErrors() async throws {
    let secret = "super-secret-key-123"
    let config = AmplitudeConfig(apiKey: secret)
    #expect(!String(describing: config).contains(secret))
    #expect(!String(reflecting: config).contains(secret))

    let transport = FakeTransport([.status(401)])
    let provider = try AmplitudeProvider(
      config: AmplitudeConfig(
        apiKey: secret, endpoint: "https://amp.test/batch",
        providerConfig: ProviderConfig(rateLimit: RateLimitConfig(requestsPerSecond: 0))),
      transport: transport)
    do {
      try await provider.alias(
        AliasMessage(messageId: "a", timestamp: fixtureTime, userId: "u", previousId: "p"))
      Issue.record("expected a failure")
    } catch {
      #expect(!String(describing: error).contains(secret))
      #expect(!String(reflecting: error).contains(secret))
    }
  }

  // MARK: - Through the client

  @Test func clientDeliversThroughAmplitude() async throws {
    let transport = FakeTransport()
    let amplitude = try makeProvider(transport)
    let client = Client(providers: [amplitude], context: AnalyticsContext(userId: "user-7"))

    try await client.track(Event(name: "Product Viewed", properties: ["product_id": "p1"]))
    let pageResult = try await client.page(name: "Home")
    try await client.flush()

    let event = try #require((try body(transport)["events"] as? [[String: Any]])?.first)
    #expect(event["event_type"] as? String == "Product Viewed")
    #expect(event["user_id"] as? String == "user-7")
    #expect((event["event_properties"] as? [String: Any])?["product_id"] as? String == "p1")
    #expect(event["insert_id"] as? String != nil)
    #expect(pageResult.failed.first?.error as? ProviderError == .unsupportedOperation(.page))
  }
}
