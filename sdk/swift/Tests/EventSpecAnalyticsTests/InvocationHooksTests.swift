import Foundation
import Testing

@testable import EventSpecAnalytics

// TrackOptions.hooks: hooks for one call, which generated code uses for client validation.
struct InvocationHooksTests {
  @Test func invocationHooksRunBetweenClientAndProviderHooksForThatCallOnly() async throws {
    let log = Box<[String]>([])
    let capture = CaptureProvider(hooks: [RecordingHook("provider", log: log)])
    let client = Client(providers: [capture], hooks: [RecordingHook("client", log: log)])

    try await client.track(
      Event(name: "E"), options: TrackOptions(hooks: [RecordingHook("call", log: log)]))
    #expect(
      log.current.filter { $0.hasSuffix(".before") || $0.contains(".after") } == [
        "client.before", "call.before", "provider.before",
        "provider.after:capture", "call.after:capture", "client.after:capture",
      ])

    log.update { $0 = [] }
    try await client.track(Event(name: "E"))
    #expect(!log.current.contains { $0.hasPrefix("call.") })
  }

  @Test func validationHookForTheCallDropsAStrictViolationAndSendsAWarnOne() async throws {
    let qty = ["qty": PropertySchema(type: .integer, required: true)]
    let schemas = [
      "Strict": EventSchema(eventName: "Strict", properties: qty),
      "Warn": EventSchema(eventName: "Warn", properties: qty, mode: .warn),
    ]
    let warned = Box<[String]>([])
    let hook = ValidationHook(
      lookup: { schemas[$0] }, onWarn: { name, _ in warned.update { $0.append(name) } })
    let capture = CaptureProvider()
    let client = Client(providers: [capture])
    let options = TrackOptions(hooks: [hook])

    await #expect(throws: ValidationError.self) {
      try await client.track(Event(name: "Strict", properties: ["qty": "two"]), options: options)
    }
    try await client.track(Event(name: "Warn", properties: ["qty": "two"]), options: options)
    try await client.track(Event(name: "Strict", properties: ["qty": 2]), options: options)

    #expect(capture.tracks.current.map(\.eventName) == ["Warn", "Strict"])
    #expect(warned.current == ["Warn"])
  }
}
