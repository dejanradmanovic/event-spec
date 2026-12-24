import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecGenericHTTP

// The requests match the Go provider's.
//
// The Go provider records its requests for the inputs below in
// provider/generic-http/testdata/wire_bodies.json (provider/generic-http/wire_golden_test.go builds
// the same inputs). Change both together.
//
// Method, path, query, the contract's headers and token request bodies are compared exactly. JSON
// bodies are compared by value, and the strings Go escapes in a particular way are checked as
// text.

/// 2026-01-01T12:00:00.123Z, the time the Go recording uses.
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
  let file = root.appendingPathComponent("provider/generic-http/testdata/wire_bodies.json")
  // swift-format-ignore: NeverUseForceTry
  return try! JSONDecoder().decode([String: [Recorded]].self, from: Data(contentsOf: file))
}()

/// Headers URLSession sets on its own; Go's client sends its own equivalents, which the recording
/// leaves out.
private let clientHeaders: Set<String> = [
  "user-agent", "accept-encoding", "accept-language", "connection", "host", "content-length",
]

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
    library: ["name": "event-spec", "version": "1.0.0"], app: ["name": "Shop", "build": "42"],
    device: ["model": "Pixel 9"], os: ["name": "Android", "version": "15"],
    network: ["wifi": true], screen: ["width": 1080, "height": 2400],
    extra: ["session_id": "sess-abc", "flags": ["dark": true]])
}

private func track(
  _ id: String, _ name: String, _ properties: [String: Any?] = [:], user: String = "",
  anon: String = "", at time: Date = wireTime, context: MessageContext = MessageContext()
) -> TrackMessage {
  TrackMessage(
    messageId: id, timestamp: time, eventName: name, properties: properties, userId: user,
    anonymousId: anon, context: context)
}

private typealias Case = (
  name: String, edit: (inout GenericHTTPConfig) -> Void,
  send: (GenericHTTPProvider) async throws -> Void
)

private func cases(_ url: String) -> [Case] {
  let minimal: (GenericHTTPProvider) async throws -> Void = {
    try await $0.track(track("msg-2", "Session Started", anon: "anon-1"))
  }
  let none: (inout GenericHTTPConfig) -> Void = { _ in }
  return [
    (
      "track_all_types", none,
      {
        try await $0.track(
          track(
            "msg-1", "Product Viewed", properties(), user: "user-42", anon: "anon-99",
            context: context()))
      }
    ),
    ("track_minimal", none, minimal),
    (
      "track_batch", none,
      { p in
        for (i, name) in ["First", "Second", "Third"].enumerated() {
          try await p.track(
            track(
              "batch-\(name)", name, ["index": i], user: "user-1",
              at: wireTime.addingTimeInterval(Double(i) / 1000)))
        }
      }
    ),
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
          IdentifyMessage(
            messageId: "msg-4", timestamp: wireTime, userId: "user-42", anonymousId: "",
            traits: [:]))
      }
    ),
    (
      "group", none,
      {
        try await $0.group(
          GroupMessage(
            messageId: "msg-5", timestamp: wireTime, userId: "user-42", anonymousId: "",
            groupId: "acme-corp", traits: ["industry": "retail", "employees": 250]))
      }
    ),
    (
      "page", none,
      {
        try await $0.page(
          PageMessage(
            messageId: "msg-6", timestamp: wireTime, userId: "", anonymousId: "anon-99",
            name: "Pricing", properties: ["path": "/pricing"]))
      }
    ),
    (
      "alias", none,
      {
        try await $0.alias(
          AliasMessage(
            messageId: "msg-7", timestamp: wireTime, userId: "user-new", previousId: "anon-old",
            context: MessageContext(locale: "de-DE")))
      }
    ),
    (
      "flush_several_operations", none,
      { p in
        try await p.alias(
          AliasMessage(messageId: "msg-8", timestamp: wireTime, userId: "u2", previousId: "u1"))
        try await minimal(p)
        try await p.identify(
          IdentifyMessage(
            messageId: "msg-9", timestamp: wireTime, userId: "u2", anonymousId: "", traits: [:]))
      }
    ),
    (
      "endpoints_overridden",
      {
        $0.baseURL = "\(url)/api?tenant=acme"
        $0.endpoints = GenericHTTPEndpoints(
          track: "/v1/track/custom", alias: "\(url)/elsewhere/merge?v=2")
      },
      { p in
        try await minimal(p)
        try await p.identify(
          IdentifyMessage(
            messageId: "msg-10", timestamp: wireTime, userId: "u1", anonymousId: "", traits: [:]))
        try await p.alias(
          AliasMessage(messageId: "msg-11", timestamp: wireTime, userId: "u2", previousId: "u1"))
      }
    ),
    (
      "put_headers_api_key",
      {
        $0.method = "PUT"
        $0.apiKey = "wire-key"
        $0.headers = ["X-Tenant": "acme", "X-Source": "web"]
      },
      minimal
    ),
    (
      "single_event", { $0.singleEvent = true },
      { p in
        try await minimal(p)
        try await p.track(track("msg-12", "Second", user: "u1"))
      }
    ),
    (
      "oauth2_client_credentials",
      {
        $0.auth = OAuth2Config(
          tokenURL: "\(url)/oauth/token", clientId: "client-1", clientSecret: "secret-1",
          scopes: ["events:write"], params: ["audience": "collector"])
      },
      minimal
    ),
    (
      "oauth2_client_credentials_post",
      {
        $0.auth = OAuth2Config(
          tokenURL: "\(url)/oauth/token", clientId: "client-1", clientSecret: "secret-1",
          clientAuth: .post)
      },
      minimal
    ),
    (
      "oauth2_refresh_token",
      {
        $0.auth = OAuth2Config(
          tokenURL: "\(url)/oauth/token", clientId: "client-1", grantType: .refreshToken,
          refreshToken: "refresh-1")
      },
      minimal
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

@Suite(.serialized)
struct WireParityTests {
  @Test func coversEveryRecordedCase() {
    #expect(cases("http://x").map(\.name).sorted() == golden.keys.sorted())
  }

  @Test(arguments: cases("http://placeholder").map(\.name))
  func requestsMatchTheGoProvider(_ name: String) async throws {
    let server = try TestServer { request in
      guard request.path == "/oauth/token" else { return .init(status: 200) }
      return .init(
        status: 200,
        body:
          #"{"access_token":"access-1","token_type":"Bearer","expires_in":3600,"refresh_token":"refresh-2"}"#,
        headers: ["Content-Type": "application/json"])
    }
    defer { server.stop() }
    let testCase = try #require(cases(server.url).first { $0.name == name })
    var config = GenericHTTPConfig(
      baseURL: server.url,
      providerConfig: ProviderConfig(
        batchSize: 1000, flushInterval: 0, retry: RetryConfig(maxRetries: 0)))
    testCase.edit(&config)
    let provider = try GenericHTTPProvider(config: config)
    try await testCase.send(provider)
    try await provider.shutdown()

    let want = try #require(golden[name])
    let got = server.requests
    #expect(got.map { "\($0.method) \($0.target)" } == want.map { "\($0.method) \($0.url)" })
    for (i, request) in got.enumerated() where i < want.count {
      let headers = request.headers.filter { name, value in
        !clientHeaders.contains(name) && !(name == "accept" && value == "*/*")
      }
      let wantHeaders = Dictionary(
        uniqueKeysWithValues: want[i].headers.map { ($0.lowercased(), $1) })
      #expect(headers == wantHeaders, "\(name): request \(i) headers")
      if want[i].headers["Content-Type"] == "application/json" {
        #expect(try json(request.bodyText) == json(want[i].body), "\(name): request \(i) body")
        // Strings are written as Go writes them: U+2028 and U+2029 escaped, HTML as is.
        if want[i].body.contains("\\u2028") {
          #expect(request.bodyText.contains("\\u2028\\u2029"))
        }
        if want[i].body.contains("<a href") {
          #expect(request.bodyText.contains(#"<a href=\"x\">&</a>"#))
        }
      } else {
        #expect(request.bodyText == want[i].body, "\(name): request \(i) body")
      }
    }
  }
}
