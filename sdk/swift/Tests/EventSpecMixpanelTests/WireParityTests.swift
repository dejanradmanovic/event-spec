import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecMixpanel

// The requests match the Go provider's.
//
// The Go provider records its requests for the inputs below in
// provider/mixpanel/testdata/wire_bodies.json (provider/mixpanel/wire_golden_test.go builds the
// same inputs). Change both together.
//
// Method, path, query and the Authorization and Content-Type headers are compared exactly. A track
// API body is a form whose data field holds the JSON; forms are compared by their fields, since
// encoders differ on which characters they escape. JSON is compared by value, and the strings Go
// escapes in a particular way are checked as text.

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
  let file = root.appendingPathComponent("provider/mixpanel/testdata/wire_bodies.json")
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
    "ip": "9.9.9.9",  // a property wins over the context's value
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
      "session_id": "sess-abc", "string": "context must not override a property",
      "flags": ["dark": true],
    ])
}

private typealias Case = (
  name: String, edit: (inout MixpanelConfig, String) -> Void,
  send: (MixpanelProvider) async throws -> Void
)

private func cases() -> [Case] {
  let none: (inout MixpanelConfig, String) -> Void = { _, _ in }
  let importAPI: (inout MixpanelConfig, String) -> Void = { c, _ in c.api = .import }
  let trackAll: (MixpanelProvider) async throws -> Void = {
    try await $0.track(
      TrackMessage(
        messageId: "msg-1", timestamp: wireTime, eventName: "Product Viewed",
        properties: properties(), userId: "user-42", anonymousId: "anon-99", context: context()))
  }
  let minimal: (MixpanelProvider) async throws -> Void = {
    try await $0.track(
      TrackMessage(
        messageId: "msg-2", timestamp: wireTime, eventName: "Session Started",
        anonymousId: "anon-1"))
  }
  func signedUp(_ id: String) -> (MixpanelProvider) async throws -> Void {
    {
      try await $0.track(
        TrackMessage(messageId: id, timestamp: wireTime, eventName: "Signed Up", userId: "user-1"))
    }
  }
  func identify(_ id: String, _ user: String, _ traits: [String: Any?] = [:])
    -> (MixpanelProvider) async throws -> Void
  {
    {
      try await $0.identify(
        IdentifyMessage(messageId: id, timestamp: wireTime, userId: user, traits: traits))
    }
  }
  func group(_ id: String, _ user: String, _ groupID: String)
    -> (MixpanelProvider) async throws -> Void
  {
    {
      try await $0.group(
        GroupMessage(messageId: id, timestamp: wireTime, userId: user, groupId: groupID))
    }
  }
  let batch: (MixpanelProvider) async throws -> Void = { p in
    for (i, name) in ["First", "Second", "Third"].enumerated() {
      try await p.track(
        TrackMessage(
          messageId: "batch-\(name)", timestamp: wireTime.addingTimeInterval(Double(i) / 1000),
          eventName: name, properties: ["index": i], userId: "user-1"))
    }
  }
  return [
    ("track_all_types", none, trackAll),
    ("track_minimal", none, minimal),
    ("track_user_only", none, signedUp("msg-3")),
    ("track_uuid_message_id", none, signedUp("0190F2A4-5B6C-4D7E-8F90-A1B2C3D4E5F6")),
    ("track_derived_insert_id", none, signedUp("order:2026/01/01#a-message-id-longer-than-36")),
    (
      "track_insert_ids", none,
      { p in
        for id in [
          "abcdefghijklmnopqrstuvwxyz0123456789", "abcdefghijklmnopqrstuvwxyz0123456789a",
          "order:1", "NULL",
        ] {
          try await signedUp(id)(p)
        }
      }
    ),
    ("track_batch", none, batch),
    (
      "identify", none,
      {
        try await $0.identify(
          IdentifyMessage(
            messageId: "msg-4", timestamp: wireTime, userId: "user-42", anonymousId: "anon-99",
            traits: ["plan": "pro", "seats": 5, "address": ["city": "Belgrade"]],
            context: context()))
      }
    ),
    ("identify_no_traits", none, identify("msg-5", "user-42")),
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
      "group_without_user", { c, _ in c.groupKey = "team" },
      {
        try await $0.group(
          GroupMessage(
            messageId: "msg-7", timestamp: wireTime, anonymousId: "anon-1", groupId: "blue"))
      }
    ),
    (
      "calls_in_order", none,
      { p in
        try await identify("msg-8", "u1", ["plan": "pro"])(p)
        try await minimal(p)
        try await group("msg-9", "u1", "acme")(p)
        try await identify("msg-10", "u2")(p)
      }
    ),
    ("batch_size", { c, _ in c.providerConfig.batchSize = 2 }, batch),
    (
      "host_with_path", { c, url in c.host = url + "/mixpanel/" },
      { p in
        try await minimal(p)
        try await identify("msg-11", "u1")(p)
      }
    ),
    ("import_all_types", importAPI, trackAll),
    ("import_minimal", importAPI, minimal),
    (
      "import_calls_in_order", importAPI,
      { p in
        try await identify("msg-13", "u1", ["plan": "pro"])(p)
        try await minimal(p)
        try await group("msg-14", "u1", "acme")(p)
      }
    ),
    // A service account means the import API.
    (
      "service_account",
      { c, _ in
        c.serviceAccount = MixpanelServiceAccount(
          username: "sa-user.mp-service-account", secret: "sa-secret", projectID: "12345")
      },
      { p in
        try await minimal(p)
        try await identify("msg-12", "u1")(p)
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

/// A body's JSON: the body, or for a form its only field, `data`.
func payload(_ body: String, contentType: String?) -> String {
  guard contentType == "application/x-www-form-urlencoded" else { return body }
  let fields = body.split(separator: "&", omittingEmptySubsequences: false)
  guard fields.count == 1, fields[0].hasPrefix("data=") else { return "<not one data field>" }
  let value = fields[0].dropFirst("data=".count).replacingOccurrences(of: "+", with: " ")
  return value.removingPercentEncoding ?? "<bad percent-encoding>"
}

/// Answers as Mixpanel does when it takes everything.
private func reply(_ request: TestServer.Request) -> TestServer.Reply {
  if request.path.hasSuffix("/import") {
    return .init(status: 200, body: #"{"code":200,"status":"OK"}"#)
  }
  return .init(status: 200, body: #"{"status":1,"error":null}"#)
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
    var config = MixpanelConfig(
      apiKey: "token-wire", host: server.url,
      providerConfig: ProviderConfig(batchSize: 1000, flushInterval: 0))
    testCase.edit(&config, server.url)
    let provider = try MixpanelProvider(config: config)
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
      let gotJSON = payload(request.bodyText, contentType: headers["content-type"])
      let wantJSON = payload(want[i].body, contentType: wantHeaders["content-type"])
      #expect(try json(gotJSON) == json(wantJSON), "\(name): request \(i) body")
      // Strings are written as Go writes them: U+2028 and U+2029 escaped, HTML as is.
      if wantJSON.contains("\\u2028") { #expect(gotJSON.contains("\\u2028\\u2029")) }
      if wantJSON.contains("<a href") { #expect(gotJSON.contains(#"<a href=\"x\">&</a>"#)) }
    }
  }
}
