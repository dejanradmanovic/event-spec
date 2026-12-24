import Testing

@testable import EventSpecAnalytics

// Serialized: these tests share the process-wide global context and hooks.
@Suite(.serialized)
struct DestinationsTests {
  init() { resetGlobalState() }

  @Test func sendsOnlyToProvidersWhoseDestinationNameIsListed() async throws {
    let amp = CaptureProvider(name: "amplitude")
    let eu = CaptureProvider(name: "amplitude")
    let seg = CaptureProvider(name: "segment")
    let client = Client(providers: [amp, seg], namedProviders: ["amplitude-eu": eu])
    func counts() -> [Int] {
      [amp.tracks.current.count, eu.tracks.current.count, seg.tracks.current.count]
    }

    // Matched by type name, and by the name given at registration.
    try await client.track(
      Event(name: "A"), options: TrackOptions(destinations: ["amplitude", "amplitude-eu"]))
    #expect(counts() == [1, 1, 0])

    // A provider registered under a name isn't matched by its type name.
    try await client.track(Event(name: "B"), options: TrackOptions(destinations: ["segment"]))
    #expect(counts() == [1, 1, 1])

    // No destinations, or an empty list: every provider.
    try await client.track(Event(name: "C"))
    try await client.track(Event(name: "D"), options: TrackOptions(destinations: []))
    #expect(counts() == [3, 3, 3])
  }

  @Test func sendsNothingWhenNoProviderMatchesAndAppliesToIdentify() async throws {
    let amp = CaptureProvider(name: "amplitude")
    let seg = CaptureProvider(name: "segment")
    let client = Client(providers: [amp])
    client.addNamedProvider("segment-eu", seg)

    let result = try await client.trackDetailed(
      Event(name: "A"), options: TrackOptions(destinations: ["warehouse"]))
    #expect(result.success.isEmpty)
    #expect(amp.tracks.current.isEmpty && seg.tracks.current.isEmpty)

    _ = try await client.withTransaction(AnalyticsContext()).identify(
      userId: "u1", options: TrackOptions(destinations: ["segment-eu"]))
    #expect(amp.identifies.current.isEmpty)
    #expect(seg.identifies.current.count == 1)
  }
}
