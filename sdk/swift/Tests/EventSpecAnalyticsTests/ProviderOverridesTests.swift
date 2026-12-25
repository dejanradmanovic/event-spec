import Testing

@testable import EventSpecAnalytics

/// The keys and string values of `props`, for comparing.
private func strings(_ props: [String: Any?]) -> [String: String] {
  props.compactMapValues { $0.map { "\($0)" } }
}

/// A canonical rendering of a property value, nested dictionaries with sorted keys.
private func canonical(_ value: Any?) -> String {
  guard let value else { return "nil" }
  if let d = value as? [String: Any?] {
    return "{" + d.keys.sorted().map { "\($0):\(canonical(d[$0] ?? nil))" }.joined(separator: ",")
      + "}"
  }
  if let d = value as? [String: Any] {
    return canonical(d.mapValues { Optional($0) })
  }
  return "\(value)"
}

// Serialized: these tests share the process-wide global context and hooks.
@Suite(.serialized)
struct ProviderOverridesTests {
  init() { resetGlobalState() }

  @Test func renamesPerDestination() async throws {
    let ga4 = CaptureProvider(name: "ga4")
    let ga4EU = CaptureProvider(name: "ga4")
    let amp = CaptureProvider(name: "amplitude")
    let seen = Box<[[String: String]]>([])
    let client = Client(
      providers: [ga4, amp], namedProviders: ["ga4-eu": ga4EU],
      hooks: [ObservingHook { props in seen.update { $0.append(strings(props)) } }])
    let overrides = [
      "ga4": ProviderOverride(eventName: "view_item", propertyMap: ["product_id": "item_id"]),
      "ga4-eu": ProviderOverride(eventName: "view_item_eu", propertyMap: ["product_id": "item"]),
    ]
    try await client.track(
      Event(name: "Product Viewed", properties: ["product_id": "p1", "price": "9.5"]),
      options: TrackOptions(providerOverrides: overrides))

    func check(_ c: CaptureProvider, _ event: String, _ want: [String: String]) throws {
      let tracks = c.tracks.current
      #expect(tracks.count == 1)
      let got = try #require(tracks.first)
      #expect(got.eventName == event)
      #expect(strings(got.properties) == want)
    }
    // By type name; by destination name, which wins over the type name; no override.
    try check(ga4, "view_item", ["item_id": "p1", "price": "9.5"])
    try check(ga4EU, "view_item_eu", ["item": "p1", "price": "9.5"])
    try check(amp, "Product Viewed", ["product_id": "p1", "price": "9.5"])
    #expect(seen.current == [["product_id": "p1", "price": "9.5"]])
  }

  @Test func typeNameAppliesToNamedProvider() async throws {
    let eu = CaptureProvider(name: "ga4")
    let client = Client(namedProviders: ["ga4-eu": eu])
    try await client.track(
      Event(name: "A", properties: ["a": "1"]),
      options: TrackOptions(providerOverrides: [
        "ga4": ProviderOverride(eventName: "b", propertyMap: ["a": "x"])
      ]))
    let got = try #require(eu.tracks.current.first)
    #expect(got.eventName == "b")
    #expect(strings(got.properties) == ["x": "1"])
  }

  @Test func swapAndReplace() async throws {
    let c = CaptureProvider(name: "ga4")
    let client = Client(providers: [c])
    let props: [String: Any?] = ["a": "1", "b": "2", "c": "3"]
    try await client.track(
      Event(name: "E", properties: props),
      options: TrackOptions(providerOverrides: [
        "ga4": ProviderOverride(propertyMap: ["a": "b", "b": "a", "missing": "m"])
      ]))
    // A renamed property replaces one the call sends under the new name.
    try await client.track(
      Event(name: "E", properties: props),
      options: TrackOptions(providerOverrides: ["ga4": ProviderOverride(propertyMap: ["a": "c"])]))
    let tracks = c.tracks.current
    #expect(tracks.count == 2)
    #expect(strings(tracks[0].properties) == ["a": "2", "b": "1", "c": "3"])
    #expect(strings(tracks[1].properties) == ["b": "2", "c": "1"])
  }

  @Test func otherOperations() async throws {
    let c = CaptureProvider(name: "ga4")
    let client = Client(providers: [c])
    let options = TrackOptions(providerOverrides: [
      "ga4": ProviderOverride(eventName: "ignored", propertyMap: ["plan": "tier"])
    ])
    try await client.identify(userId: "u1", traits: ["plan": "pro"], options: options)
    try await client.group(groupId: "g1", traits: ["plan": "pro"], options: options)
    try await client.page(name: "Home", properties: ["plan": "pro"], options: options)

    #expect(strings(try #require(c.identifies.current.first).traits) == ["tier": "pro"])
    let group = try #require(c.groups.current.first)
    #expect(group.groupId == "g1")
    #expect(strings(group.traits) == ["tier": "pro", "group_id": "g1"])
    let page = try #require(c.pages.current.first)
    #expect(page.name == "Home")
    #expect(strings(page.properties)["tier"] == "pro")
    #expect(strings(page.properties)["plan"] == nil)
  }

  @Test func emptyMeansNoOverrides() async throws {
    let c = CaptureProvider(name: "ga4")
    let client = Client(providers: [c])
    try await client.track(Event(name: "E"), options: TrackOptions(providerOverrides: [:]))
    #expect(c.tracks.current.first?.eventName == "E")
  }

  @Test func dottedPaths() async throws {
    let c = CaptureProvider(name: "ga4")
    let client = Client(providers: [c])
    let address: [String: Any?] = ["city": "Belgrade", "zip": "11000", "geo": ["lat": 44.8]]
    let props: [String: Any?] = ["order_id": "o1", "shipping_address": address, "note": "x"]
    try await client.track(
      Event(name: "E", properties: props),
      options: TrackOptions(providerOverrides: [
        "ga4": ProviderOverride(propertyMap: [
          "shipping_address.city": "ship_city",
          "shipping_address.geo.lat": "ship_lat",
          "shipping_address": "ship_rest",
          "note.missing": "nothing",  // not an object: ignored
          "order_id.x": "nothing2",
          "absent.field": "nothing3",
        ])
      ]))
    let got = try #require(c.tracks.current.first)
    // geo was left empty by the move, so it's gone; the rest keeps its rename.
    let want: [String: Any?] = [
      "order_id": "o1", "note": "x", "ship_city": "Belgrade", "ship_lat": 44.8,
      "ship_rest": ["zip": "11000"],
    ]
    #expect(canonical(got.properties) == canonical(want))
    #expect(canonical(props["shipping_address"] ?? nil) == canonical(address))

    // Moving every field removes the object.
    try await client.track(
      Event(name: "E", properties: ["a": ["b": 1]]),
      options: TrackOptions(providerOverrides: ["ga4": ProviderOverride(propertyMap: ["a.b": "b"])])
    )
    let second = try #require(c.tracks.current.last)
    #expect(canonical(second.properties) == canonical(["b": 1]))
  }
}
