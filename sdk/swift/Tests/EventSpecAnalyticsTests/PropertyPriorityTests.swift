import Testing

@testable import EventSpecAnalytics

// Serialized: these tests share the process-wide global context and hooks.
@Suite(.serialized)
struct PropertyPriorityTests {
  init() { resetGlobalState() }

  /// The properties the provider gets, and the plan value the before hooks saw.
  func sent(_ priority: PropertyPriority?) async throws -> ([String: Any?], String?) {
    let capture = CaptureProvider()
    let seen = Box<String?>(nil)
    let client = Client(
      providers: [capture],
      hooks: [ObservingHook { props in seen.update { $0 = props["plan"] as? String } }],
      context: AnalyticsContext(attributes: [
        "plan": "ctx-plan",
        "device": ["model": "ctx-model", "os": "ios"] as [String: Any?],
      ]))
    try await client.track(
      Event(
        name: "A",
        properties: [
          "plan": "event-plan", "device": ["model": "event-model"] as [String: Any?], "label": "x",
        ]),
      options: TrackOptions(propertyPriority: priority))
    let props = try #require(capture.tracks.current.first).properties
    return (props, seen.current)
  }

  @Test func eventWinsByDefault() async throws {
    for priority in [nil, PropertyPriority.eventWins] {
      let (props, seen) = try await sent(priority)
      #expect(props["plan"] as? String == "event-plan")
      #expect((props["device"] as? [String: Any?])?.keys.sorted() == ["model"])
      #expect(seen == "event-plan")
    }
  }

  @Test func contextWinsTakesTheContextValue() async throws {
    let (props, seen) = try await sent(.contextWins)
    #expect(props["plan"] as? String == "ctx-plan")
    #expect((props["device"] as? [String: Any?])?["os"] as? String == "ios")
    #expect(props["label"] as? String == "x")
    #expect(seen == "event-plan")
  }

  @Test func mergeMergesDictionariesWithTheEventWinning() async throws {
    let (props, _) = try await sent(.merge)
    let device = try #require(props["device"] as? [String: Any?])
    #expect(device["model"] as? String == "event-model")
    #expect(device["os"] as? String == "ios")
    #expect(props["plan"] as? String == "event-plan")
  }
}

/// Calls `observe` with the properties each call's before hooks see.
struct ObservingHook: Hook {
  let observe: @Sendable ([String: Any?]) -> Void
  func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
    observe(hc.message.properties)
    return nil
  }
}
