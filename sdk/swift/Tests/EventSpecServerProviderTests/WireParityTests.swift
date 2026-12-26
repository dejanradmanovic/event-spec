import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecServerProvider

// The request's context attributes match the Go provider's.
//
// The Go provider records its requests for the inputs below in
// provider/event-spec/testdata/wire_bodies.json (provider/event-spec/wire_golden_test.go builds
// the same inputs). Change both together. Only the context's attributes are compared here.

/// The recording, read for each test: `[String: Any]` isn't `Sendable`, so it can't be a global.
private func golden() throws -> [String: Any] {
  let root = URL(fileURLWithPath: #filePath)
    .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
    .deletingLastPathComponent().deletingLastPathComponent()
  let file = root.appendingPathComponent("provider/event-spec/testdata/wire_bodies.json")
  let object = try JSONSerialization.jsonObject(with: Data(contentsOf: file))
  return try #require(object as? [String: Any])
}

private func wireContext() -> MessageContext {
  MessageContext(
    ipAddress: "1.2.3.4",
    userAgent: "UA/1.0",
    locale: "en-US",
    timezone: "Europe/Belgrade",
    library: ["name": "event-spec", "version": "1.0.0"],
    app: ["name": "Shop", "version": "2.1.0", "build": "210"],
    device: ["model": "Pixel 9", "manufacturer": "Google"],
    os: ["name": "Android", "version": "16"],
    network: ["wifi": true, "carrier": "Telenor"],
    screen: ["width": 1080, "height": 2400, "density": 2.75],
    extra: [
      "session_id": "sess-abc",
      "build": 42,
      "beta": true,
      "flags": ["dark": true],
      "ids": [1, 2],
      "none": nil,
    ]
  )
}

/// The value at `case.context.attributes`, re-encoded with sorted keys so two can be compared.
private func attributes(_ body: [String: Any]) throws -> String {
  let context = body["context"] as? [String: Any] ?? [:]
  let attributes = context["attributes"] as? [String: Any] ?? [:]
  return String(
    decoding: try JSONSerialization.data(withJSONObject: attributes, options: [.sortedKeys]),
    as: UTF8.self)
}

@Suite struct WireParityTests {
  private let time = Date(timeIntervalSince1970: 1_767_268_800.123)

  private func bodies() throws -> [String: [String: Any]] {
    [
      "track": try Requests.track(
        TrackMessage(
          messageId: "m1", timestamp: time, eventName: "Button Clicked", userId: "user-42",
          anonymousId: "anon-99", context: wireContext()),
        source: "android-app"),
      "track_bare": try Requests.track(
        TrackMessage(messageId: "m2", timestamp: time, eventName: "Bare"), source: "android-app"),
      "identify": try Requests.identify(
        IdentifyMessage(
          messageId: "m3", timestamp: time, userId: "user-1", anonymousId: "anon-1",
          context: wireContext()),
        source: "android-app"),
      "group": try Requests.group(
        GroupMessage(
          messageId: "m4", timestamp: time, userId: "user-1", anonymousId: "anon-1",
          groupId: "acme-corp", context: wireContext()),
        source: "android-app"),
      "page": try Requests.page(
        PageMessage(
          messageId: "m5", timestamp: time, anonymousId: "anon-1", name: "Home",
          context: wireContext()),
        source: "android-app"),
    ]
  }

  @Test func contextAttributesMatchGo() throws {
    let recording = try golden()
    for (name, body) in try bodies() {
      let want = try #require(recording[name] as? [String: Any], "\(name) in the recording")
      #expect(try attributes(body) == attributes(want), "\(name)")
    }
  }
}
