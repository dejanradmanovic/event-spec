import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecGA4

// The requests match the Go provider's.
//
// The Go provider records its requests for the inputs below in provider/ga4/testdata/wire_bodies.json
// (provider/ga4/wire_golden_test.go builds the same inputs). Change both together.
//
// Method, URL with its query, and the Content-Type header are compared exactly. The body is
// compared by value, with numbers compared as numbers; a value sent as JSON is a string, so it is
// compared exactly.

/// 2026-01-01T12:00:00.123Z, the event time the Go recording uses.
let wireTime = Date(timeIntervalSince1970: 1_767_268_800.123)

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
  let file = root.appendingPathComponent("provider/ga4/testdata/wire_bodies.json")
  // swift-format-ignore: NeverUseForceTry
  return try! JSONDecoder().decode([String: [Recorded]].self, from: Data(contentsOf: file))
}()

private func at(_ i: Int) -> Date { wireTime.addingTimeInterval(Double(i) / 1000) }

private func step(
  _ p: GA4Provider, _ i: Int, _ name: String, _ userID: String, _ anonymousID: String
) async throws {
  try await p.track(
    TrackMessage(
      messageId: "m-\(i)", timestamp: at(i), eventName: name, properties: ["index": i],
      userId: userID, anonymousId: anonymousID))
}

private func ping(_ p: GA4Provider) async throws {
  try await p.track(
    TrackMessage(
      messageId: "m", timestamp: wireTime, eventName: "session_ping", anonymousId: "client-1"))
}

private func identify(_ userID: String, _ anonymousID: String, _ traits: [String: Any?])
  -> IdentifyMessage
{
  IdentifyMessage(
    messageId: "m", timestamp: wireTime, userId: userID, anonymousId: anonymousID, traits: traits)
}

private struct WireCase: Sendable {
  let name: String
  var edit: @Sendable (inout GA4Config, String) -> Void = { _, _ in }
  let send: @Sendable (GA4Provider) async throws -> Void

  /// This case with `edit` applied to the configuration.
  func editing(_ edit: @escaping @Sendable (inout GA4Config, String) -> Void) -> WireCase {
    var c = self
    c.edit = edit
    return c
  }
}

private func cases() -> [WireCase] {
  [
    WireCase(name: "track_all_types") { p in
      try await p.track(
        TrackMessage(
          messageId: "m", timestamp: wireTime, eventName: "view_item",
          properties: [
            "string": "signup", "int": 3, "big": Int64(9_007_199_254_740_993), "whole": 3.0,
            "fraction": 9.5, "tenth": 0.1, "huge": 1e21, "tiny": 1e-7, "yes": true, "no": false,
            "none": nil, "html": "<a href=\"x\">&</a>", "unicode": "\u{e9}\u{1F600}",
            "items": [
              ["item_id": "SKU-1", "price": 9.99, "quantity": 2, "gone": nil] as [String: Any?],
              ["item_id": "SKU-2"] as [String: Any?],
            ] as [Any],
          ],
          userId: "user-42", anonymousId: "client-99",
          context: MessageContext(ipAddress: "1.2.3.4", locale: "en-US")))
    },
    WireCase(name: "track_nested") { p in
      try await p.track(
        TrackMessage(
          messageId: "m", timestamp: wireTime, eventName: "purchase",
          properties: [
            "shipping_address": [
              "zip": "11000", "city": "Beograd \u{e9}", "line": "<a & \"b\">", "none": nil,
            ] as [String: Any?],
            "tags": ["gift", 2, 2.5, true, nil] as [Any?],
            "deep": ["a": ["b": [["c": 1]]]] as [String: Any],
            "empty_object": [String: Any](),
            "empty_list": [Any](),
            "items": [
              [
                "item_id": "SKU-1", "dims": ["w": 2, "h": 1.5] as [String: Any],
                "colors": ["red"],
              ] as [String: Any]
            ] as [Any],
          ],
          anonymousId: "client-1"))
    },
    WireCase(name: "identify_converted_traits") { p in
      try await p.identify(
        identify(
          "user-1", "",
          [
            "opt_in": true, "opt_out": false, "tags": ["a", "b"],
            "geo": ["cc": "RS"] as [String: Any],
          ]))
      try await step(p, 0, "after", "user-1", "client-1")
    },
    WireCase(name: "analytics_360") { p in
      try await p.track(
        TrackMessage(
          messageId: "m", timestamp: wireTime, eventName: "long_value",
          properties: ["notes": [String(repeating: "n", count: 150)]], anonymousId: "client-1"))
    }.editing { c, _ in c.analytics360 = true },
    WireCase(name: "track_minimal") { p in try await ping(p) },
    WireCase(name: "page") { p in
      try await p.page(
        PageMessage(
          messageId: "m", timestamp: wireTime, anonymousId: "client-1", name: "Pricing",
          properties: [
            "url": "https://shop.example/pricing?plan=pro", "referrer": "https://example.com/",
            "title": "Ignored for the name", "path": "/pricing",
          ]))
    },
    WireCase(name: "page_unnamed") { p in
      try await p.page(
        PageMessage(messageId: "m", timestamp: wireTime, anonymousId: "client-1", name: ""))
    },
    WireCase(name: "identify_then_track") { p in
      try await step(p, 0, "before", "user-1", "client-1")
      try await p.identify(identify("user-1", "", ["plan": "pro", "seats": 5, "none": nil]))
      try await p.identify(identify("user-1", "", ["plan": "team"]))
      try await step(p, 1, "after", "user-1", "client-1")
    },
    WireCase(name: "identify_anonymous") { p in
      try await p.identify(identify("", "client-7", ["theme": "dark"]))
      try await step(p, 0, "themed", "", "client-7")
    },
    WireCase(name: "batch_by_user") { p in
      for (i, id) in ["client-a", "client-b", "client-a", "client-b", "client-a"].enumerated() {
        try await step(p, i, "step", "", id)
      }
    },
    WireCase(name: "batch_size") { p in
      for i in 0..<3 { try await step(p, i, "step", "", "client-1") }
    }.editing { c, _ in c.providerConfig.batchSize = 2 },
    WireCase(name: "batch_max_events") { p in
      for i in 0...GA4Config.maxEventsPerRequest { try await step(p, i, "step", "", "client-1") }
    },
    WireCase(name: "app_stream") { p in
      try await p.track(
        TrackMessage(
          messageId: "m", timestamp: wireTime, eventName: "screen_view",
          properties: ["screen_name": "Home"], userId: "user-1",
          anonymousId: "0123456789abcdef0123456789abcdef"))
    }.editing { c, _ in
      c.measurementID = ""
      c.firebaseAppID = "1:123:android:abc"
    },
    WireCase(name: "debug") { p in try await ping(p) }.editing { c, _ in c.debug = true },
    WireCase(name: "proxy_with_path") { p in try await ping(p) }
      .editing { c, url in c.providerConfig.proxyURL = "\(url)/ga/" },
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
    let server = try TestServer { request in
      request.path.contains("/debug/")
        ? .init(status: 200, body: #"{"validationMessages":[]}"#) : .init(status: 204)
    }
    defer { server.stop() }
    let testCase = try #require(cases().first { $0.name == name })
    var config = GA4Config(
      apiKey: "secret-wire", measurementID: "G-WIRE",
      providerConfig: ProviderConfig(
        proxyURL: server.url, proxyMode: .reverseProxy, batchSize: 1000, flushInterval: 0))
    testCase.edit(&config, server.url)
    let provider = try GA4Provider(config: config)
    try await testCase.send(provider)
    try await provider.shutdown()

    let want = try #require(golden[name])
    let got = server.requests
    #expect(got.map { "\($0.method) \($0.target)" } == want.map { "\($0.method) \($0.url)" })
    for (i, request) in got.enumerated() where i < want.count {
      #expect(request.headers["content-type"] == want[i].headers["Content-Type"])
      #expect(try json(request.bodyText) == json(want[i].body), "\(name): request \(i) body")
    }
  }
}
