import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecRudderStack

// The requests match the Go provider's.
//
// The Go provider records its requests for the inputs below in
// provider/rudderstack/testdata/wire_bodies.json (provider/rudderstack/wire_golden_test.go builds the
// same inputs). Change both together.
//
// Method, path and the Authorization and Content-Type headers are compared exactly. JSON is
// compared by value, and the strings Go escapes in a particular way are checked as text.

/// 2026-01-01T12:00:00.123Z, the event time the Go recording uses.
let wireTime = Date(timeIntervalSince1970: 1_767_268_800.123)
/// 2026-01-01T12:00:05Z, the clock the provider reads for `sentAt`.
let wireNow = Date(timeIntervalSince1970: 1_767_268_805)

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
  let file = root.appendingPathComponent("provider/rudderstack/testdata/wire_bodies.json")
  // swift-format-ignore: NeverUseForceTry
  return try! JSONDecoder().decode([String: [Recorded]].self, from: Data(contentsOf: file))
}()

/// The headers the contract sets; the rest are the HTTP client's own.
private let wireHeaders = ["authorization", "content-type"]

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
  ]
}

private func context() -> MessageContext {
  MessageContext(
    ipAddress: "1.2.3.4", userAgent: "UA/1.0", locale: "en-US", timezone: "Europe/Belgrade",
    library: ["name": "event-spec", "version": "1.0.0"],
    app: ["name": "Shop", "version": "2.1.0", "build": "42", "namespace": "com.example.shop"],
    device: ["manufacturer": "Google", "model": "Pixel 9", "name": "pixel", "type": "Mobile"],
    os: ["name": "Android", "version": "15"],
    network: ["wifi": true, "cellular": false, "carrier": "Carrier"],
    screen: ["width": 1080, "height": 2400],
    extra: [
      "campaign": ["source": "newsletter"],
      "locale": "context must not override a collected key",
    ])
}

private typealias Case = (
  name: String, edit: (inout RudderStackConfig, String) -> Void,
  send: (RudderStackProvider) async throws -> Void
)

private func cases() -> [Case] {
  let none: (inout RudderStackConfig, String) -> Void = { _, _ in }
  let minimal: (RudderStackProvider) async throws -> Void = {
    try await $0.track(
      TrackMessage(
        messageId: "msg-2", timestamp: wireTime, eventName: "Session Started",
        anonymousId: "anon-1"))
  }
  let batch: (RudderStackProvider) async throws -> Void = { p in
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
    ("track_batch", none, batch),
    (
      "identify", none,
      {
        try await $0.identify(
          IdentifyMessage(
            messageId: "msg-3", timestamp: wireTime, userId: "user-42", anonymousId: "anon-99",
            traits: ["plan": "pro", "seats": 5, "address": ["city": "Belgrade"]],
            context: context()))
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
      "identify_anonymous", none,
      {
        try await $0.identify(
          IdentifyMessage(
            messageId: "msg-5", timestamp: wireTime, userId: "", anonymousId: "anon-1",
            traits: ["theme": "dark"]))
      }
    ),
    (
      "group", none,
      {
        try await $0.group(
          GroupMessage(
            messageId: "msg-6", timestamp: wireTime, userId: "user-42", groupId: "acme-corp",
            traits: ["industry": "retail", "employees": 250]))
      }
    ),
    (
      "group_no_traits", none,
      {
        try await $0.group(
          GroupMessage(
            messageId: "msg-7", timestamp: wireTime, anonymousId: "anon-1", groupId: "blue"))
      }
    ),
    (
      "page", none,
      {
        try await $0.page(
          PageMessage(
            messageId: "msg-8", timestamp: wireTime, anonymousId: "anon-99", name: "Pricing",
            properties: [
              "url": "https://shop.example/pricing?plan=pro", "path": "/pricing",
              "title": "Pricing",
            ]))
      }
    ),
    (
      "page_unnamed", none,
      {
        try await $0.page(
          PageMessage(messageId: "msg-9", timestamp: wireTime, userId: "user-1", name: ""))
      }
    ),
    (
      "alias", none,
      {
        try await $0.alias(
          AliasMessage(
            messageId: "msg-10", timestamp: wireTime, userId: "user-new", previousId: "anon-old",
            context: MessageContext(locale: "de-DE")))
      }
    ),
    (
      "calls_in_order", none,
      { p in
        try await p.alias(
          AliasMessage(messageId: "msg-11", timestamp: wireTime, userId: "u2", previousId: "u1"))
        try await minimal(p)
        try await p.group(
          GroupMessage(messageId: "msg-12", timestamp: wireTime, userId: "u2", groupId: "acme"))
        try await p.page(
          PageMessage(messageId: "msg-13", timestamp: wireTime, userId: "u2", name: "Home"))
        try await p.identify(
          IdentifyMessage(messageId: "msg-14", timestamp: wireTime, userId: "u2"))
      }
    ),
    ("batch_size", { c, _ in c.providerConfig.batchSize = 2 }, batch),
    ("data_plane_with_path", { c, url in c.dataPlaneURL = url + "/rudderstack/" }, minimal),
    ("channel", { c, _ in c.channel = "web" }, minimal),
  ]
}

/// Numbers compare by value, whatever their type.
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

@Suite(.serialized)
struct WireParityTests {
  @Test func coversEveryRecordedCase() {
    #expect(cases().map(\.name).sorted() == golden.keys.sorted())
  }

  @Test(arguments: cases().map(\.name))
  func requestsMatchTheGoProvider(_ name: String) async throws {
    let server = try TestServer { _ in .init(status: 200, body: #"{"success":true}"#) }
    defer { server.stop() }
    let testCase = try #require(cases().first { $0.name == name })
    var config = RudderStackConfig(
      apiKey: "write-key-wire", dataPlaneURL: server.url,
      providerConfig: ProviderConfig(batchSize: 1000, flushInterval: 0))
    testCase.edit(&config, server.url)
    let provider = try RudderStackProvider(config: config, transport: nil, now: { wireNow })
    try await testCase.send(provider)
    try await provider.shutdown()

    let want = try #require(golden[name])
    let got = server.requests
    #expect(got.map { "\($0.method) \($0.target)" } == want.map { "\($0.method) \($0.url)" })
    for (i, request) in got.enumerated() where i < want.count {
      var headers: [String: String] = [:]
      for header in wireHeaders { headers[header] = request.headers[header] }
      let wantHeaders = Dictionary(
        uniqueKeysWithValues: want[i].headers.map { ($0.lowercased(), $1) })
      #expect(headers == wantHeaders, "\(name): request \(i) headers")
      let gotJSON = request.bodyText
      let wantJSON = want[i].body
      #expect(try json(gotJSON) == json(wantJSON), "\(name): request \(i) body")
      // Strings are written as Go writes them: U+2028 and U+2029 escaped, HTML as is.
      if wantJSON.contains("\\u2028") { #expect(gotJSON.contains("\\u2028\\u2029")) }
      if wantJSON.contains("<a href") { #expect(gotJSON.contains(#"<a href=\"x\">&</a>"#)) }
    }
  }
}
