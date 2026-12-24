import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecPostHog

// The requests match the Go provider's.
//
// The Go provider records its requests for the inputs below in
// provider/posthog/testdata/wire_bodies.json (provider/posthog/wire_golden_test.go builds the same
// inputs). Change both together.
//
// Method, path and the PostHog headers are compared exactly; PostHog-Request-Id is recorded as
// <uuid>, and User-Agent and PostHog-Sdk-Info as <sdk>. JSON bodies are compared by value, and the
// strings Go escapes in a particular way are checked as text.

/// 2026-01-01T12:00:00.123Z, the event time the Go recording uses.
let wireTime = Date(timeIntervalSince1970: 1_767_268_800.123)
/// 2026-01-01T12:00:05.000Z, the clock the Go recording uses.
private let wireNow = Date(timeIntervalSince1970: 1_767_268_805)

private struct Recorded: Decodable {
  let method: String
  let url: String
  let headers: [String: String]
  let body: String
}

private let golden: [String: [Recorded]] = {
  let root = URL(fileURLWithPath: #filePath)
    .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
    .deletingLastPathComponent().deletingLastPathComponent()
  let file = root.appendingPathComponent("provider/posthog/testdata/wire_bodies.json")
  // swift-format-ignore: NeverUseForceTry
  return try! JSONDecoder().decode([String: [Recorded]].self, from: Data(contentsOf: file))
}()

/// The headers the contract sets; the rest are the HTTP client's own.
private let wireHeaders = [
  "authorization", "content-type", "user-agent", "posthog-sdk-info", "posthog-request-id",
  "posthog-attempt", "posthog-request-timestamp",
]

private func isUUID(_ s: String) -> Bool {
  s.range(
    of: "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$",
    options: .regularExpression) != nil
}

private func properties() -> [String: Any?] {
  [
    "string": "signup",
    "int": 3,
    "big": Int64(9_007_199_254_740_993),
    "whole": 3.0,
    "fraction": 9.5,
    "tenth": 0.1,
    "huge": 1e21,
    "tiny": 1e-7,
    "negzero": -0.0,
    "true": true,
    "false": false,
    "none": nil,
    "html": "<a href=\"x\">&</a>",
    "controls": "tab\tnl\ncr\r\u{01}\u{1f}\u{7f}\u{2028}\u{2029}",
    "unicode": "\u{e9}\u{1F600}",
    "list": ["x", 1, 2.5, false, nil] as [Any?],
    "nested": ["z": ["deep": "b"], "a": [Any]()] as [String: Any],
    "empty": [String: Any](),
    "$ip": "9.9.9.9",  // a property wins over the context's value
  ]
}

private func context() -> MessageContext {
  MessageContext(
    ipAddress: "1.2.3.4", userAgent: "UA/1.0", locale: "en-US", timezone: "Europe/Belgrade",
    library: ["name": "event-spec", "version": "1.0.0"],
    app: [
      "name": "Shop", "version": "2.1.0", "build": "42", "namespace": "com.example.shop",
      "unmapped": "x",
    ],
    device: ["manufacturer": "Google", "model": "Pixel 9", "name": "pixel", "type": "Mobile"],
    os: ["name": "Android", "version": "15"],
    network: ["wifi": true, "cellular": false, "carrier": "Carrier"],
    screen: ["width": 1080, "height": 2400],
    extra: [
      "session_id": "sess-abc", "string": "context must not override a property",
      "flags": ["dark": true],
    ])
}

private typealias Case = (
  name: String, edit: (inout PostHogConfig, String) -> Void,
  send: (PostHogProvider) async throws -> Void
)

private func cases() -> [Case] {
  let none: (inout PostHogConfig, String) -> Void = { _, _ in }
  let minimal: (PostHogProvider) async throws -> Void = {
    try await $0.track(
      TrackMessage(
        messageId: "msg-2", timestamp: wireTime, eventName: "Session Started",
        anonymousId: "anon-1"))
  }
  let batch: (PostHogProvider) async throws -> Void = { p in
    for (i, name) in ["First", "Second", "Third"].enumerated() {
      try await p.track(
        TrackMessage(
          messageId: "batch-\(name)", timestamp: wireTime.addingTimeInterval(Double(i) / 1000),
          eventName: name, properties: ["index": i], userId: "user-1"))
    }
  }
  return [
    (
      "track_all_types", none,
      {
        try await $0.track(
          TrackMessage(
            messageId: "msg-1", timestamp: wireTime, eventName: "Product Viewed",
            properties: properties(), userId: "user-42", anonymousId: "anon-99",
            context: context()))
      }
    ),
    ("track_minimal", none, minimal),
    (
      "track_uuid_message_id", none,
      {
        try await $0.track(
          TrackMessage(
            messageId: "0190F2A4-5B6C-4D7E-8F90-A1B2C3D4E5F6", timestamp: wireTime,
            eventName: "Signed Up", userId: "user-1"))
      }
    ),
    ("track_batch", none, batch),
    (
      "identify", none,
      {
        try await $0.identify(
          IdentifyMessage(
            messageId: "msg-3", timestamp: wireTime, userId: "user-42", anonymousId: "anon-99",
            traits: ["plan": "pro", "seats": 5], context: context()))
      }
    ),
    (
      "identify_no_traits", none,
      {
        try await $0.identify(
          IdentifyMessage(messageId: "msg-4", timestamp: wireTime, userId: "user-42"))
      }
    ),
    (
      "group", none,
      {
        try await $0.group(
          GroupMessage(
            messageId: "msg-5", timestamp: wireTime, userId: "user-42", groupId: "acme-corp",
            traits: ["industry": "retail", "employees": 250]))
      }
    ),
    (
      "group_without_user", { c, _ in c.groupType = "team" },
      {
        try await $0.group(GroupMessage(messageId: "msg-6", timestamp: wireTime, groupId: "blue"))
      }
    ),
    (
      "page", none,
      {
        try await $0.page(
          PageMessage(
            messageId: "msg-7", timestamp: wireTime, anonymousId: "anon-99", name: "Pricing",
            properties: [
              "url": "https://shop.example/pricing?plan=pro", "path": "/pricing",
              "title": "Pricing",
            ]))
      }
    ),
    (
      "alias", none,
      {
        try await $0.alias(
          AliasMessage(
            messageId: "msg-8", timestamp: wireTime, userId: "user-new", previousId: "anon-old",
            context: MessageContext(locale: "de-DE")))
      }
    ),
    (
      "calls_in_order", none,
      { p in
        try await p.alias(
          AliasMessage(messageId: "msg-9", timestamp: wireTime, userId: "u2", previousId: "u1"))
        try await minimal(p)
        try await p.identify(
          IdentifyMessage(messageId: "msg-10", timestamp: wireTime, userId: "u2"))
      }
    ),
    ("batch_size", { c, _ in c.providerConfig.batchSize = 2 }, batch),
    ("host_with_path", { c, url in c.host = url + "/ingest/" }, minimal),
    (
      "legacy_batch", { c, _ in c.api = .batch },
      { p in
        try await minimal(p)
        try await p.identify(
          IdentifyMessage(
            messageId: "msg-11", timestamp: wireTime, userId: "u1", traits: ["plan": "pro"]))
      }
    ),
  ]
}

/// Parses JSON into values that compare by meaning: numbers as `Decimal`, so 3 and 3.0 and -0
/// and 0 are equal, and strings apart from numbers and booleans.
private func normalize(_ value: Any) -> AnyHashable {
  switch value {
  case let dict as [String: Any]:
    return dict.mapValues { normalize($0) } as [String: AnyHashable]
  case let array as [Any]:
    return array.map { normalize($0) } as [AnyHashable]
  case let s as String:
    return "string:" + s
  case is NSNull:
    return "null"
  case let n as NSNumber:
    #if canImport(Darwin)
      if CFGetTypeID(n) == CFBooleanGetTypeID() { return "bool:\(n.boolValue)" }
    #else
      if String(cString: n.objCType) == "c" { return "bool:\(n.boolValue)" }
    #endif
    return "number:" + (Decimal(string: n.stringValue).map { "\($0)" } ?? n.stringValue)
  default:
    return "\(value)"
  }
}

private func json(_ text: String) throws -> AnyHashable {
  normalize(try JSONSerialization.jsonObject(with: Data(text.utf8), options: [.fragmentsAllowed]))
}

/// Answers capture v1 with "ok" for every event, and the legacy endpoint as PostHog does.
private func reply(_ request: TestServer.Request) -> TestServer.Reply {
  if request.path.hasSuffix("/batch/") { return .init(status: 200, body: #"{"status":1}"#) }
  let object = try? JSONSerialization.jsonObject(with: request.body) as? [String: Any]
  let batch = object?["batch"] as? [[String: Any]] ?? []
  var results: [String: Any] = [:]
  for event in batch {
    if let uuid = event["uuid"] as? String { results[uuid] = ["result": "ok"] }
  }
  let data = (try? JSONSerialization.data(withJSONObject: ["results": results])) ?? Data()
  return .init(status: 200, body: String(decoding: data, as: UTF8.self))
}

@Suite(.serialized)
struct WireParityTests {
  @Test func coversEveryRecordedCase() {
    #expect(cases().map(\.name).sorted() == golden.keys.sorted())
  }

  @Test(arguments: cases().map(\.name))
  func requestsMatchTheGoProvider(_ name: String) async throws {
    let server = try TestServer { reply($0) }
    defer { server.stop() }
    let testCase = try #require(cases().first { $0.name == name })
    var config = PostHogConfig(
      apiKey: "phc_wire", host: server.url,
      providerConfig: ProviderConfig(batchSize: 1000, flushInterval: 0))
    testCase.edit(&config, server.url)
    let provider = try PostHogProvider(config: config, transport: nil, now: { wireNow })
    try await testCase.send(provider)
    try await provider.shutdown()

    let want = try #require(golden[name])
    let got = server.requests
    #expect(got.map { "\($0.method) \($0.path)" } == want.map { "\($0.method) \($0.url)" })
    for (i, request) in got.enumerated() where i < want.count {
      var headers: [String: String] = [:]
      for header in wireHeaders {
        guard var value = request.headers[header] else { continue }
        switch header {
        case "posthog-request-id":
          #expect(isUUID(value), "\(name): \(header) \(value)")
          value = "<uuid>"
        case "user-agent", "posthog-sdk-info":
          #expect(value == "event-spec-swift/0.1.0", "\(name): \(header)")
          value = "<sdk>"
        default:
          break
        }
        headers[header] = value
      }
      let wantHeaders = Dictionary(
        uniqueKeysWithValues: want[i].headers.map { ($0.lowercased(), $1) })
      #expect(headers == wantHeaders, "\(name): request \(i) headers")
      #expect(try json(request.bodyText) == json(want[i].body), "\(name): request \(i) body")
      // Strings are written as Go writes them: U+2028 and U+2029 escaped, HTML as is.
      if want[i].body.contains("\\u2028") {
        #expect(request.bodyText.contains("\\u2028\\u2029"))
      }
      if want[i].body.contains("<a href") {
        #expect(request.bodyText.contains(#"<a href=\"x\">&</a>"#))
      }
    }
  }
}
