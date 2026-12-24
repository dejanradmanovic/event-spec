import Testing

@testable import EventSpecAnalytics

// Serialized: these tests share the process-wide global context and hooks.
@Suite(.serialized)
struct UnregisteredDestinationTests {
  init() { resetGlobalState() }

  @Test func warnsOncePerNameAlsoAcrossTransactions() async throws {
    let warnings = Box<[String]>([])
    let capture = CaptureProvider()
    let client = Client(
      namedProviders: ["amplitude": capture],
      onWarning: { message in warnings.update { $0.append(message) } })
    try await client.track(
      Event(name: "A"), options: TrackOptions(destinations: ["amplitude", "amp"]))
    try await client.track(Event(name: "A"), options: TrackOptions(destinations: ["amp"]))
    try await client.withTransaction(AnalyticsContext()).track(
      Event(name: "B"), options: TrackOptions(destinations: ["amp"]))
    #expect(warnings.current.count == 1)
    #expect(warnings.current.first?.contains("\"amp\"") == true)
    #expect(warnings.current.first?.contains("\"A\"") == true)
    #expect(capture.tracks.current.count == 1)
  }

  @Test func noWarningWhenEveryNameMatchesOrThereIsNoList() async throws {
    let warnings = Box<[String]>([])
    let client = Client(
      namedProviders: ["amplitude": CaptureProvider()],
      onWarning: { message in warnings.update { $0.append(message) } })
    try await client.track(Event(name: "A"), options: TrackOptions(destinations: ["amplitude"]))
    try await client.track(Event(name: "A"))
    #expect(warnings.current.isEmpty)
  }
}
