import Testing

@testable import EventSpecAnalytics

// Serialized: these tests share the process-wide global context and hooks.
@Suite(.serialized)
struct ContextPropertiesTests {
  init() { resetGlobalState() }

  let session = EventSchema(
    eventName: "Session Started", contextProperties: ["user_id", "session_id"])

  @Test func aListedContextPropertyTheContextLacksIsAViolation() async throws {
    let capture = CaptureProvider()
    let client = Client(
      providers: [capture], hooks: [ValidationHook(lookup: { _ in session })],
      context: AnalyticsContext(attributes: ["locale": "en"]))
    let error = await #expect(throws: ValidationError.self) {
      try await client.track(Event(name: "Session Started"))
    }
    #expect(error?.violations.map(\.field) == ["context.user_id", "context.session_id"])
    #expect(capture.tracks.current.isEmpty)

    try await client.track(
      Event(name: "Session Started"),
      options: TrackOptions(
        contextOverride: AnalyticsContext(userId: "u1", attributes: ["session_id": "s1"])))
    #expect(capture.tracks.current.count == 1)
  }

  @Test func warnModeReportsTheViolationAndSendsTheEvent() async throws {
    let capture = CaptureProvider()
    let warned = Box<[String]>([])
    let warnSession = EventSchema(
      eventName: session.eventName, mode: .warn, contextProperties: session.contextProperties)
    let hook = ValidationHook(
      lookup: { _ in warnSession },
      onWarn: { _, violations in warned.update { $0 += violations.map(\.field) } })
    try await Client(providers: [capture], hooks: [hook]).track(
      Event(name: "Session Started"),
      options: TrackOptions(contextOverride: AnalyticsContext(userId: "u1")))
    #expect(capture.tracks.current.count == 1)
    #expect(warned.current == ["context.session_id"])
  }

  @Test func contextPropertiesAttachesOnlyTheListedAttributesAndTheIdentity() async throws {
    let capture = CaptureProvider()
    let client = Client(
      providers: [capture],
      context: AnalyticsContext(
        userId: "u1", anonymousId: "a1",
        attributes: ["session_id": "s1", "locale": "en", "plan": "pro"]))
    try await client.track(
      Event(name: "A"), options: TrackOptions(contextProperties: ["session_id", "user_id"]))
    try await client.track(Event(name: "B"))
    let narrowed = try #require(capture.tracks.current.first)
    let all = try #require(capture.tracks.current.last)
    #expect(narrowed.userId == "u1" && narrowed.anonymousId == "a1")
    #expect(narrowed.context.locale == nil)
    #expect(narrowed.context.extra?.keys.sorted() == ["session_id"])
    #expect(all.context.locale == "en")
    #expect(all.context.extra?.keys.sorted() == ["plan", "session_id"])
  }
}
