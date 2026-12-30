#if canImport(Darwin)
  import EventSpecAnalytics
  import EventSpecServerProvider
  import Foundation
  import Testing

  @testable import EventSpecApple

  #if os(macOS)
    import AppKit
  #endif

  /// Answers 202 or, without a network, throws.
  private final class Network: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var down = false
    private var _arrived: [[String: Any]] = []

    var names: [String] {
      lock.withLock { _arrived.map { $0["event_name"] as? String ?? "" } }
    }

    func context(_ index: Int) -> [String: Any] {
      lock.withLock { _arrived[index]["context"] as? [String: Any] ?? [:] }
    }

    func isDown(_ down: Bool) { lock.withLock { self.down = down } }

    func send(_ request: HTTPRequest) async throws -> HTTPResponse {
      let body = try JSONSerialization.jsonObject(with: request.body) as? [String: Any]
      return try lock.withLock {
        if down { throw URLError(.notConnectedToInternet) }
        _arrived += body?["events"] as? [[String: Any]] ?? []
        return HTTPResponse(statusCode: 202)
      }
    }
  }

  /// One at a time, as notifications go to the whole process.
  @Suite(.serialized, .timeLimit(.minutes(1)))
  final class AppleDeviceTests {
    private let directory = FileManager.default.temporaryDirectory
      .appendingPathComponent("event-spec-\(UUID().uuidString)")
    private let suite = "event-spec-tests-\(UUID().uuidString)"
    private let defaults: UserDefaults
    private let network = Network()

    init() throws {
      defaults = try #require(UserDefaults(suiteName: suite))
    }

    deinit {
      defaults.removePersistentDomain(forName: suite)
      try? FileManager.default.removeItem(at: directory)
    }

    /// A second one stands for the app after a restart.
    private func start() throws -> (AppleDevice, Client) {
      let device = AppleDevice(
        defaults: defaults, directory: directory, sessionTimeout: 60, maxStoredEvents: 100,
        maxStoredAge: 3600)
      let provider = try EventSpecProvider(
        config: EventSpecConfig(
          baseURL: "https://events.test", apiKey: "k", source: "s",
          providerConfig: ProviderConfig(flushInterval: 60, retry: RetryConfig(maxRetries: 0)),
          eventStore: device.eventStore()),
        transport: network)
      return (device, Client(providers: [provider], hooks: [device.hook]))
    }

    private var stored: Bool {
      FileManager.default.fileExists(atPath: directory.appendingPathComponent("default.json").path)
    }

    private func eventually(_ condition: () -> Bool) async throws {
      while !condition() { try await Task.sleep(nanoseconds: 5_000_000) }
    }

    @Test func eventsMadeWithoutANetworkArriveOnceAfterARestart() async throws {
      network.isDown(true)
      let (first, client) = try start()
      try await client.track(Event(name: "none"))
      #expect(first.anonymousId == nil)
      first.enable()
      try await client.track(Event(name: "A"))
      try? await client.flush()
      try await eventually { stored }
      let id = try #require(first.anonymousId)

      network.isDown(false)
      let (second, again) = try start()
      second.enable()
      try await eventually { network.names == ["none", "A"] && !stored }
      #expect(network.context(1)["anonymous_id"] as? String == id)
      #expect(second.anonymousId == id)
      try await again.flush()
      #expect(network.names == ["none", "A"])
    }

    @Test func disableDeletesEverything() async throws {
      network.isDown(true)
      let (device, client) = try start()
      device.enable()
      try await client.track(Event(name: "A"))
      try? await client.flush()
      try await eventually { stored }
      device.disable()
      #expect(!FileManager.default.fileExists(atPath: directory.path))
      #expect(device.anonymousId == nil)
      #expect(defaults.string(forKey: Identity.anonymousIdKey) == nil)
    }

    #if os(macOS)
      @Test func theQueueIsSentWhenTheAppIsLeft() async throws {
        let (device, client) = try start()
        device.enable()
        try await client.track(Event(name: "A"))
        NotificationCenter.default.post(
          name: NSApplication.didResignActiveNotification, object: nil)
        try await eventually { network.names == ["A"] }
      }

      @Test func theQueueIsStoredWhenTheAppEnds() async throws {
        let (device, client) = try start()
        device.enable()
        network.isDown(true)
        // Waits until the file is used.
        try await client.track(Event(name: "A"))
        try? await client.flush()
        try await eventually { stored }
        try await client.track(Event(name: "B"))
        NotificationCenter.default.post(
          name: NSApplication.willTerminateNotification, object: nil)
        let file = try Data(contentsOf: directory.appendingPathComponent("default.json"))
        #expect(try JSONDecoder().decode([StoredEvent].self, from: file).count == 2)
      }
    #endif
  }
#endif
