import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecServerProvider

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

  init(_ script: [Reply] = [.status(202)]) {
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
  baseURL: String = "https://events.test",
  _ configure: (inout ProviderConfig) -> Void = { _ in }
) throws -> EventSpecProvider {
  var pc = ProviderConfig()
  pc.retry = RetryConfig(initialBackoff: 0.001, maxBackoff: 0.01)
  pc.rateLimit = RateLimitConfig(requestsPerSecond: 0)
  configure(&pc)
  return try EventSpecProvider(
    config: EventSpecConfig(
      baseURL: baseURL, apiKey: "test-token", source: "ios-app", providerConfig: pc),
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

/// The only event of the batch that request `index` is.
func event(_ transport: FakeTransport, _ index: Int = 0) throws -> [String: Any] {
  let events = try #require(try body(transport, index)["events"] as? [[String: Any]])
  #expect(events.count == 1)
  return try #require(events.first)
}

/// The message IDs of each batch.
func batches(_ transport: FakeTransport) throws -> [[String]] {
  try transport.requests.indices.filter { transport.requests[$0].url.path == "/v1/batch" }.map {
    let events = try #require(try body(transport, $0)["events"] as? [[String: Any]])
    return events.compactMap { $0["message_id"] as? String }
  }
}

/// A batch of one, so a call sends its event itself.
func direct(_ config: inout ProviderConfig) { config.batchSize = 1 }

/// The `MessageContext` the Go fixtures used.
let fixtureContext = MessageContext(
  ipAddress: "1.2.3.4", userAgent: "UA/1.0", locale: "en-US", os: ["name": "iOS"],
  extra: ["session_id": "sess-abc", "build": 42, "beta": true])

struct EventSpecPayloadTests {
  // Expected bodies were produced by the Go provider (provider/event-spec) from the same input,
  // by sending it to an httptest server and capturing each request.

  @Test func trackMatchesGo() async throws {
    let transport = FakeTransport()
    let long = String(repeating: "é", count: 1500)
    try await makeProvider(transport, direct).track(
      TrackMessage(
        messageId: "msg-001", timestamp: fixtureTime, eventName: "Button Clicked",
        properties: [
          "button": "signup", "count": 3, "price": 9.5, "ok": true, "none": nil,
          "nested": ["tags": ["a", 1, false] as [Any], "depth": ["x": 1]] as [String: Any],
          "long": long,
        ],
        userId: "user-42", anonymousId: "anon-99", context: fixtureContext))

    let expected = #"""
      {"source":"ios-app","events":[{"type":"track","message_id":"msg-001","event_name":"Button Clicked","properties":{"button":"signup","count":3,"long":"\#(long)","nested":{"depth":{"x":1},"tags":["a",1,false]},"none":null,"ok":true,"price":9.5},"context":{"user_id":"user-42","anonymous_id":"anon-99","attributes":{"beta":true,"build":42,"ip_address":"1.2.3.4","locale":"en-US","os":{"name":"iOS"},"session_id":"sess-abc","user_agent":"UA/1.0"}},"timestamp":"2026-01-01T12:00:00.123Z"}]}
      """#
    #expect(transport.requests.first?.url.absoluteString == "https://events.test/v1/batch")
    #expect(try canonical(transport.requests[0].body) == canonical(expected))
  }

  @Test func bareTrackMatchesGo() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport, direct).track(
      TrackMessage(
        messageId: "msg-002", timestamp: fixtureTime.addingTimeInterval(1), eventName: "Bare"))

    let expected = #"""
      {"source":"ios-app","events":[{"type":"track","message_id":"msg-002","event_name":"Bare","context":{},"timestamp":"2026-01-01T12:00:01.123Z"}]}
      """#
    #expect(try canonical(transport.requests[0].body) == canonical(expected))
  }

  @Test func identifyMatchesGo() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport, direct).identify(
      IdentifyMessage(
        messageId: "msg-010", timestamp: fixtureTime, userId: "user-1", anonymousId: "anon-1",
        traits: ["email": "user@example.com", "age": 30], context: fixtureContext))

    let expected = #"""
      {"source":"ios-app","events":[{"type":"identify","message_id":"msg-010","user_id":"user-1","traits":{"age":30,"email":"user@example.com"},"context":{"anonymous_id":"anon-1","attributes":{"beta":true,"build":42,"ip_address":"1.2.3.4","locale":"en-US","os":{"name":"iOS"},"session_id":"sess-abc","user_agent":"UA/1.0"}},"timestamp":"2026-01-01T12:00:00.123Z"}]}
      """#
    #expect(transport.requests.first?.url.path == "/v1/batch")
    #expect(try canonical(transport.requests[0].body) == canonical(expected))
  }

  @Test func groupMatchesGo() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport, direct).group(
      GroupMessage(
        messageId: "msg-020", timestamp: fixtureTime, userId: "user-1", anonymousId: "anon-1",
        groupId: "acme-corp", traits: ["plan": "enterprise", "seats": 50]))

    let expected = #"""
      {"source":"ios-app","events":[{"type":"group","message_id":"msg-020","group_id":"acme-corp","traits":{"plan":"enterprise","seats":50},"context":{"user_id":"user-1","anonymous_id":"anon-1"},"timestamp":"2026-01-01T12:00:00.123Z"}]}
      """#
    #expect(transport.requests.first?.url.path == "/v1/batch")
    #expect(try canonical(transport.requests[0].body) == canonical(expected))
  }

  @Test func pageMatchesGo() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport, direct).page(
      PageMessage(
        messageId: "msg-030", timestamp: fixtureTime, anonymousId: "anon-1", name: "Home",
        properties: ["path": "/"]))

    let expected = #"""
      {"source":"ios-app","events":[{"type":"page","message_id":"msg-030","name":"Home","properties":{"path":"/"},"context":{"anonymous_id":"anon-1"},"timestamp":"2026-01-01T12:00:00.123Z"}]}
      """#
    #expect(transport.requests.first?.url.path == "/v1/batch")
    #expect(try canonical(transport.requests[0].body) == canonical(expected))
  }

  @Test func aliasMatchesGo() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport, direct).alias(
      AliasMessage(
        messageId: "msg-040", timestamp: fixtureTime, userId: "user-new", previousId: "anon-old",
        context: fixtureContext))

    let expected = #"""
      {"source":"ios-app","events":[{"type":"alias","message_id":"msg-040","user_id":"user-new","previous_id":"anon-old","timestamp":"2026-01-01T12:00:00.123Z"}]}
      """#
    #expect(transport.requests.first?.url.path == "/v1/batch")
    #expect(try canonical(transport.requests[0].body) == canonical(expected))
  }

  @Test func wholeSecondTimestampMatchesGo() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport, direct).identify(
      IdentifyMessage(
        messageId: "msg-050", timestamp: Date(timeIntervalSince1970: 1_767_268_800), userId: "u"))

    let expected = #"""
      {"source":"ios-app","events":[{"type":"identify","message_id":"msg-050","user_id":"u","context":{},"timestamp":"2026-01-01T12:00:00Z"}]}
      """#
    #expect(try canonical(transport.requests[0].body) == canonical(expected))
  }

  @Test func flushMatchesGo() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport).flush()

    #expect(transport.requests.first?.url.path == "/v1/flush")
    #expect(try canonical(transport.requests[0].body) == canonical(#"{"source":"ios-app"}"#))
  }

  @Test func timestampsTrimTrailingZeros() throws {
    let base = 1_767_268_800.0
    #expect(
      try Requests.timestamp(Date(timeIntervalSince1970: base + 0.5)) == "2026-01-01T12:00:00.5Z")
    #expect(
      try Requests.timestamp(Date(timeIntervalSince1970: base + 0.12)) == "2026-01-01T12:00:00.12Z")
    #expect(throws: EventSpecError.unencodableValue(path: "timestamp", type: "Date")) {
      _ = try Requests.timestamp(Date(timeIntervalSince1970: 1e12))
    }
  }

  @Test func valuesKeepTheirJSONTypes() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport, direct).track(
      TrackMessage(
        messageId: "m", timestamp: fixtureTime, eventName: "E",
        properties: [
          "int": 3, "double": 2.5, "bool": false, "null": nil,
          "map": ["a": 1] as [String: Any], "list": ["x", 2] as [Any],
          "nsbool": NSNumber(value: true), "nsint": NSNumber(value: 1),
        ],
        context: MessageContext(extra: ["count": 7])))

    let props = try #require(try event(transport)["properties"] as? [String: Any])
    #expect(props["int"] as? Int == 3)
    #expect(props["double"] as? Double == 2.5)
    #expect(props["bool"] as? Bool == false)
    #expect(props["null"] is NSNull)
    #expect((props["map"] as? [String: Any])?["a"] as? Int == 1)
    #expect((props["list"] as? [Any])?.count == 2)
    #expect(props["nsbool"] as? Bool == true)
    #expect(props["nsint"] as? Int == 1)

    // The raw bytes, not just the parsed values: no number arrives as a string.
    let raw = String(decoding: transport.requests[0].body, as: UTF8.self)
    #expect(raw.contains(#""int":3"#))
    #expect(raw.contains(#""bool":false"#))
    #expect(raw.contains(#""count":7"#))
  }

  @Test func unencodableValuesThrowAndSendNothing() async throws {
    struct Opaque {}
    let transport = FakeTransport()
    let provider = try makeProvider(transport)
    await #expect(throws: EventSpecError.unencodableValue(path: "properties.v", type: "nan")) {
      try await provider.track(
        TrackMessage(
          messageId: "m", timestamp: fixtureTime, eventName: "E", properties: ["v": Double.nan]))
    }
    await #expect(throws: EventSpecError.self) {
      try await provider.identify(
        IdentifyMessage(
          messageId: "m", timestamp: fixtureTime, userId: "u",
          context: MessageContext(extra: ["o": Opaque()])))
    }
    // The flush has nothing to send but itself.
    try await provider.flush()
    #expect(transport.requests.map(\.url.path) == ["/v1/flush"])
  }
}

struct EventSpecProviderTests {
  @Test func metadataDeclaresAllCapabilities() throws {
    let provider = try makeProvider(FakeTransport())
    #expect(provider.metadata.name == "event-spec")
    #expect(provider.metadata.version == "1.0.0")
    #expect(
      provider.metadata.capabilities
        == ProviderCapabilities(track: true, identify: true, group: true, page: true, alias: true))
    #expect(provider.hooks.isEmpty)
  }

  @Test func requestsCarryTheBearerToken() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport).flush()

    let request = try #require(transport.requests.first)
    #expect(request.method == "POST")
    #expect(request.headers["Authorization"] == "Bearer test-token")
    #expect(request.headers["Content-Type"] == "application/json")
    #expect(request.headers["Accept"] == "application/json")
  }

  @Test func baseURLPathIsKeptAndTrailingSlashesDropped() async throws {
    let transport = FakeTransport()
    try await makeProvider(transport, baseURL: "https://host.test/api/").flush()
    #expect(transport.requests.first?.url.absoluteString == "https://host.test/api/v1/flush")
  }

  // MARK: - Status handling

  @Test func any2xxIsSuccess() async throws {
    for code in [200, 201, 202, 204, 299] {
      try await makeProvider(FakeTransport([.status(code)])).flush()
    }
  }

  @Test func nonRetryableStatusFailsImmediately() async throws {
    let transport = FakeTransport([.status(400)])
    let provider = try makeProvider(transport)
    await #expect(throws: EventSpecError.unexpectedStatus(400)) { try await provider.flush() }
    #expect(transport.requests.count == 1)
  }

  @Test func retryableStatusesAndNetworkErrorsAreRetried() async throws {
    let transport = FakeTransport([
      .status(503), .failure(NetworkDown()), .status(429), .status(202),
    ])
    try await makeProvider(transport).flush()
    #expect(transport.requests.count == 4)
  }

  @Test func retriesStopAtMaxRetries() async throws {
    let transport = FakeTransport([.status(500)])
    let provider = try makeProvider(transport) { $0.retry.maxRetries = 2 }
    await #expect(throws: EventSpecError.unexpectedStatus(500)) { try await provider.flush() }
    #expect(transport.requests.count == 3)
  }

  // MARK: - Shutdown

  @Test func shutdownFlushesOnceThenEverythingThrows() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport)
    try await provider.shutdown()

    #expect(transport.requests.map(\.url.path) == ["/v1/flush"])
    let calls: [@Sendable () async throws -> Void] = [
      {
        try await provider.track(
          TrackMessage(messageId: "t", timestamp: fixtureTime, eventName: "E"))
      },
      {
        try await provider.identify(
          IdentifyMessage(messageId: "i", timestamp: fixtureTime, userId: "u"))
      },
      {
        try await provider.group(GroupMessage(messageId: "g", timestamp: fixtureTime, groupId: "g"))
      },
      { try await provider.page(PageMessage(messageId: "p", timestamp: fixtureTime, name: "P")) },
      {
        try await provider.alias(
          AliasMessage(messageId: "a", timestamp: fixtureTime, userId: "u", previousId: "p"))
      },
      { try await provider.flush() },
      { try await provider.shutdown() },
    ]
    for call in calls {
      await #expect(throws: EventSpecError.shutdown) { try await call() }
    }
    #expect(transport.requests.count == 1)
  }

  @Test func shutdownClosesEvenWhenItsFlushFails() async throws {
    let provider = try makeProvider(FakeTransport([.status(400)]))
    await #expect(throws: EventSpecError.unexpectedStatus(400)) { try await provider.shutdown() }
    await #expect(throws: EventSpecError.shutdown) { try await provider.flush() }
  }

  // MARK: - Batches

  private func track(
    _ provider: EventSpecProvider, _ ids: String..., properties: [String: Any?] = [:]
  ) async throws {
    for id in ids {
      try await provider.track(
        TrackMessage(
          messageId: id, timestamp: fixtureTime, eventName: "E", properties: properties))
    }
  }

  @Test func callsAreSentInOneBatchInOrder() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport)
    try await track(provider, "1")
    try await provider.identify(
      IdentifyMessage(messageId: "2", timestamp: fixtureTime, userId: "u"))
    try await provider.group(GroupMessage(messageId: "3", timestamp: fixtureTime, groupId: "g"))
    try await provider.page(PageMessage(messageId: "4", timestamp: fixtureTime, name: "P"))
    try await provider.alias(
      AliasMessage(messageId: "5", timestamp: fixtureTime, userId: "u", previousId: "p"))
    #expect(transport.requests.isEmpty)
    try await provider.shutdown()
    #expect(try batches(transport) == [["1", "2", "3", "4", "5"]])
    #expect(transport.requests.map(\.url.path) == ["/v1/batch", "/v1/flush"])
  }

  @Test func aFullBatchIsSentWithoutAFlush() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport) { $0.batchSize = 2 }
    try await track(provider, "1", "2", "3")
    #expect(try batches(transport) == [["1", "2"]])
  }

  @Test func aBatchIsSplitByBytes() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport)
    let text = String(repeating: "é", count: 200_000)  // two bytes each
    try await track(provider, "1", "2", "3", properties: ["text": text])
    try await provider.shutdown()
    #expect(try batches(transport) == [["1", "2"], ["3"]])
  }

  @Test func aRefusedBatchIsSentAgainInHalves() async throws {
    for code in [400, 413] {
      let transport = FakeTransport([
        .status(code), .status(202), .status(code), .status(code), .status(202),
      ])
      let provider = try makeProvider(transport)
      try await track(provider, "1", "2", "3", "4")
      await #expect(throws: EventSpecError.unexpectedStatus(code)) { try await provider.flush() }
      #expect(
        try batches(transport) == [["1", "2", "3", "4"], ["1", "2"], ["3", "4"], ["3"], ["4"]])
    }
  }

  @Test func aBatchRefusedForAnotherReasonIsNotSplit() async throws {
    let transport = FakeTransport([.status(401)])
    let provider = try makeProvider(transport)
    try await track(provider, "1", "2")
    await #expect(throws: EventSpecError.unexpectedStatus(401)) { try await provider.shutdown() }
    #expect(try batches(transport) == [["1", "2"]])
  }

  // MARK: - Proxy and rate limiting

  @Test func reverseProxyRewritesEveryEndpoint() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport, baseURL: "https://events.internal") {
      $0.proxyURL = "https://proxy.example.com/es"
      $0.proxyMode = .reverseProxy
    }
    try await provider.page(PageMessage(messageId: "p", timestamp: fixtureTime, name: "Home"))
    try await provider.flush()

    #expect(
      transport.requests.map(\.url.absoluteString) == [
        "https://proxy.example.com/es/v1/batch", "https://proxy.example.com/es/v1/flush",
      ])
  }

  @Test func invalidURLsAreRejectedAtInit() {
    #expect(throws: EventSpecError.invalidURL("not a url/v1/batch")) {
      _ = try makeProvider(FakeTransport(), baseURL: "not a url")
    }
    #expect(throws: EventSpecError.invalidURL("::bad")) {
      _ = try makeProvider(FakeTransport()) {
        $0.proxyURL = "::bad"
        $0.proxyMode = .custom
      }
    }
  }

  @Test func rateLimitSpacesRequests() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport) {
      $0.rateLimit = RateLimitConfig(requestsPerSecond: 20, burstSize: 1)
    }
    let start = ProcessInfo.processInfo.systemUptime
    for _ in 0..<4 { try await provider.flush() }
    let elapsed = ProcessInfo.processInfo.systemUptime - start

    // One request from the full bucket, then three at 20/s: at least ~150 ms.
    #expect(elapsed >= 0.12)
    #expect(transport.requests.count == 4)
  }

  // MARK: - Secrets

  @Test func apiKeyNeverAppearsInDescriptionsOrErrors() async throws {
    let secret = "super-secret-token-123"
    let config = EventSpecConfig(baseURL: "https://events.test", apiKey: secret, source: "s")
    #expect(!String(describing: config).contains(secret))
    #expect(!String(reflecting: config).contains(secret))

    let provider = try EventSpecProvider(
      config: EventSpecConfig(
        baseURL: "https://events.test", apiKey: secret, source: "s",
        providerConfig: ProviderConfig(rateLimit: RateLimitConfig(requestsPerSecond: 0))),
      transport: FakeTransport([.status(401)]))
    do {
      try await provider.flush()
      Issue.record("expected a failure")
    } catch {
      #expect(!String(describing: error).contains(secret))
      #expect(!String(reflecting: error).contains(secret))
    }
  }

  // MARK: - Through the client

  @Test func clientDeliversThroughTheServerProvider() async throws {
    let transport = FakeTransport()
    let provider = try makeProvider(transport)
    let client = Client(providers: [provider], context: AnalyticsContext(userId: "user-7"))

    try await client.track(
      Event(name: "Product Viewed", properties: ["product_id": "p1", "qty": 2]))
    let pageResult = try await client.page(name: "Home")
    try await client.flush()

    let events = try #require(try body(transport)["events"] as? [[String: Any]])
    let track = try #require(events.first)
    #expect(track["event_name"] as? String == "Product Viewed")
    #expect((track["context"] as? [String: Any])?["user_id"] as? String == "user-7")
    #expect((track["properties"] as? [String: Any])?["qty"] as? Int == 2)
    #expect(pageResult.failed.isEmpty)
    #expect(
      transport.requests.map(\.url.path) == ["/v1/batch", "/v1/flush"])
  }
}
