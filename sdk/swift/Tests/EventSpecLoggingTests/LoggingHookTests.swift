// Built only with the SwiftLog trait, like the target it tests.
#if SwiftLog

  import EventSpecAnalytics
  import Foundation
  import Logging
  import Testing

  @testable import EventSpecLogging

  // MARK: - Support

  final class Lines: @unchecked Sendable {
    struct Line {
      let level: Logger.Level
      let message: String
      let metadata: Logger.Metadata
    }

    private let lock = NSLock()
    private var lines: [Line] = []

    func append(_ line: Line) {
      lock.lock()
      defer { lock.unlock() }
      lines.append(line)
    }

    var all: [Line] {
      lock.lock()
      defer { lock.unlock() }
      return lines
    }

    func clear() {
      lock.lock()
      defer { lock.unlock() }
      lines.removeAll()
    }

    func with(_ message: String) -> [Line] { all.filter { $0.message == message } }
  }

  /// Records every line at or above its level.
  ///
  /// Implements the `log(level:message:metadata:source:file:function:line:)` requirement, which
  /// every swift-log release since 1.6 accepts. Newer releases prefer `log(event:)` and warn about
  /// this one, but `LogEvent` does not exist in the older releases the package still allows.
  struct RecordingHandler: LogHandler {
    let lines: Lines
    var logLevel: Logger.Level
    var metadata: Logger.Metadata = [:]

    subscript(metadataKey key: String) -> Logger.Metadata.Value? {
      get { metadata[key] }
      set { metadata[key] = newValue }
    }

    func log(
      level: Logger.Level, message: Logger.Message, metadata: Logger.Metadata?, source: String,
      file: String, function: String, line: UInt
    ) {
      lines.append(.init(level: level, message: message.description, metadata: metadata ?? [:]))
    }
  }

  func recordingLogger(level: Logger.Level = .info) -> (Logger, Lines) {
    let lines = Lines()
    let logger = Logger(label: "test") { _ in RecordingHandler(lines: lines, logLevel: level) }
    return (logger, lines)
  }

  struct BackendDown: Error, CustomStringConvertible {
    var description: String { "backend down" }
  }

  /// A provider that records nothing and fails or succeeds as configured.
  struct TestProvider: Provider {
    let metadata: ProviderMetadata
    let hooks: [any Hook] = []
    let fails: Bool

    init(_ name: String, fails: Bool = false) {
      metadata = ProviderMetadata(name: name, version: "0.0.0")
      self.fails = fails
    }

    private func outcome() throws { if fails { throw BackendDown() } }
    func track(_ message: TrackMessage) async throws { try outcome() }
    func identify(_ message: IdentifyMessage) async throws { try outcome() }
    func group(_ message: GroupMessage) async throws { try outcome() }
    func page(_ message: PageMessage) async throws { try outcome() }
    func alias(_ message: AliasMessage) async throws { try outcome() }
    func flush() async throws {}
    func shutdown() async throws {}
  }

  func string(_ value: Logger.MetadataValue?) -> String? {
    if case .string(let s) = value { return s }
    return nil
  }

  func isTraceId(_ value: Logger.MetadataValue?) -> Bool {
    guard let s = string(value) else { return false }
    return s.count == 32 && s.allSatisfy { "0123456789abcdef".contains($0) }
  }

  func latency(_ value: Logger.MetadataValue?) -> Double? {
    if case .stringConvertible(let v) = value { return v as? Double }
    return nil
  }

  @discardableResult
  func trackProductViewed(_ client: Client) async throws -> DispatchResult {
    try await client
      .withTransaction(AnalyticsContext(userId: "user-1", anonymousId: "anon-1"))
      .trackDetailed(
        Event(
          name: "Product Viewed", properties: ["product_id": "SKU-1", "email": "a@example.com"]))
  }

  // MARK: - Tests

  @Suite struct LoggingHookTests {
    @Test func logsTheDispatchAndEachDeliveryJoinedByOneTraceID() async throws {
      let (logger, lines) = recordingLogger()
      try await trackProductViewed(
        Client(providers: [TestProvider("ok")], hooks: [LoggingHook(logger: logger)]))

      let all = lines.all
      #expect(all.count == 2)
      let dispatch = try #require(all.first)
      #expect(dispatch.level == .info)
      #expect(dispatch.message == "analytics event")
      #expect(string(dispatch.metadata["event"]) == "Product Viewed")
      #expect(string(dispatch.metadata["operation"]) == "track")
      #expect(string(dispatch.metadata["user_id"]) == "user-1")
      #expect(string(dispatch.metadata["anonymous_id"]) == "anon-1")
      #expect(dispatch.metadata["properties"] == .array([.string("email"), .string("product_id")]))
      #expect(isTraceId(dispatch.metadata["trace_id"]))

      let delivered = try #require(all.last)
      #expect(delivered.level == .info)
      #expect(delivered.message == "analytics event delivered")
      #expect(string(delivered.metadata["provider"]) == "ok")
      #expect(string(delivered.metadata["outcome"]) == "delivered")
      #expect(string(delivered.metadata["event"]) == "Product Viewed")
      #expect(delivered.metadata["trace_id"] == dispatch.metadata["trace_id"])
      #expect((latency(delivered.metadata["latency_ms"]) ?? -1) >= 0)
      #expect(delivered.metadata["user_id"] == nil)
    }

    @Test func logsAProviderFailureAtErrorWithTheError() async throws {
      let (logger, lines) = recordingLogger()
      try await trackProductViewed(
        Client(
          providers: [TestProvider("ok"), TestProvider("failing", fails: true)],
          hooks: [LoggingHook(logger: logger)]))

      let failed = try #require(lines.with("analytics event failed").first)
      #expect(failed.level == .error)
      #expect(string(failed.metadata["provider"]) == "failing")
      #expect(string(failed.metadata["outcome"]) == "failed")
      #expect(string(failed.metadata["error"]) == "backend down")
      #expect(latency(failed.metadata["latency_ms"]) != nil)
      #expect(lines.all.count == 3)
      #expect(Set(lines.all.compactMap { string($0.metadata["trace_id"]) }).count == 1)
    }

    @Test func givesEachCallItsOwnTraceID() async throws {
      let (logger, lines) = recordingLogger()
      let client = Client(providers: [TestProvider("ok")], hooks: [LoggingHook(logger: logger)])
      try await trackProductViewed(client)
      try await trackProductViewed(client)
      let ids = lines.with("analytics event").compactMap { string($0.metadata["trace_id"]) }
      #expect(Set(ids).count == 2)
    }

    @Test func logsPropertyValuesOnlyWhenAskedTo() async throws {
      let (logger, lines) = recordingLogger()
      try await trackProductViewed(
        Client(
          providers: [TestProvider("ok")],
          hooks: [LoggingHook(logger: logger, propertyValues: true)]))
      #expect(
        lines.all.first?.metadata["properties"]
          == .dictionary(["product_id": .string("SKU-1"), "email": .string("a@example.com")]))
    }

    @Test func usesTheTraceIDFromTraceIdAndGeneratesOneWhenItReturnsNothing() async throws {
      let active = Box<String?>("4bf92f3577b34da6a3ce929d0e0e4736")
      let (logger, lines) = recordingLogger()
      let client = Client(
        providers: [TestProvider("ok")],
        hooks: [LoggingHook(logger: logger, traceId: { _ in active.value })])

      try await client.track(Event(name: "Clicked"))
      #expect(lines.all.map { string($0.metadata["trace_id"]) } == [active.value, active.value])

      lines.clear()
      active.value = ""
      try await client.track(Event(name: "Clicked"))
      let all = lines.all
      #expect(isTraceId(all.first?.metadata["trace_id"]))
      #expect(all.first?.metadata["trace_id"] == all.last?.metadata["trace_id"])
    }

    @Test func successLinesUseTheConfiguredLevelFailuresAlwaysError() async throws {
      // The logger shows .info and up; the hook logs successes at .debug, so only the failure is
      // written, still with the call's trace ID and latency.
      let (logger, lines) = recordingLogger(level: .info)
      try await trackProductViewed(
        Client(
          providers: [TestProvider("ok"), TestProvider("failing", fails: true)],
          hooks: [LoggingHook(logger: logger, level: .debug)]))
      let only = try #require(lines.all.first)
      #expect(lines.all.count == 1)
      #expect(only.message == "analytics event failed")
      #expect(isTraceId(only.metadata["trace_id"]))
      #expect(latency(only.metadata["latency_ms"]) != nil)
    }

    @Test func identifyIsLoggedWithTraitNames() async throws {
      let (logger, lines) = recordingLogger()
      try await Client(providers: [TestProvider("ok")], hooks: [LoggingHook(logger: logger)])
        .identify(userId: "user-1", traits: ["plan": "pro"])
      let dispatch = try #require(lines.all.first)
      #expect(string(dispatch.metadata["event"]) == "$identify")
      #expect(string(dispatch.metadata["operation"]) == "identify")
      #expect(dispatch.metadata["properties"] == .array([.string("plan")]))
    }

    @Test func anEventDroppedBeforeTheHookLeavesNoLine() async throws {
      let (logger, lines) = recordingLogger()
      let client = Client(
        providers: [TestProvider("ok")],
        hooks: [
          SamplingHook { _ in SamplingPolicy(strategy: .random, rate: 0) },
          LoggingHook(logger: logger),
        ])
      try await trackProductViewed(client)
      #expect(lines.all.isEmpty)
    }

    @Test func anEventDroppedAfterTheHookLogsTheDispatchAndTheDrop() async throws {
      let (logger, lines) = recordingLogger()
      let client = Client(
        providers: [TestProvider("ok")],
        hooks: [
          LoggingHook(logger: logger),
          SamplingHook { _ in SamplingPolicy(strategy: .random, rate: 0) },
        ])
      try await trackProductViewed(client)
      #expect(lines.all.map(\.message) == ["analytics event", "analytics event dropped"])
      let dispatch = try #require(lines.with("analytics event").first)
      let dropped = try #require(lines.with("analytics event dropped").first)
      #expect(dropped.level == .info)
      #expect(string(dropped.metadata["event"]) == "Product Viewed")
      #expect(string(dropped.metadata["operation"]) == "track")
      #expect(string(dropped.metadata["outcome"]) == "dropped")
      #expect(string(dropped.metadata["drop_reason"]) == "sampling policy")
      #expect(dropped.metadata["provider"] == nil)
      #expect(dropped.metadata["trace_id"] == dispatch.metadata["trace_id"])
    }

    @Test func aDropWithoutAReasonHasNoDropReason() async throws {
      struct Dropper: Hook {
        func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
          throw EventDroppedError()
        }
      }
      let (logger, lines) = recordingLogger()
      try await Client(
        providers: [TestProvider("ok")], hooks: [LoggingHook(logger: logger), Dropper()]
      ).track(Event(name: "Clicked"))
      let dropped = try #require(lines.with("analytics event dropped").first)
      #expect(dropped.metadata["drop_reason"] == nil)
    }

    @Test func anErrorThatCancelsTheCallIsNotLoggedAsADrop() async throws {
      struct Failer: Hook {
        func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
          throw CancellationError()
        }
      }
      let (logger, lines) = recordingLogger()
      await #expect(throws: CancellationError.self) {
        try await Client(
          providers: [TestProvider("ok")], hooks: [LoggingHook(logger: logger), Failer()]
        ).track(Event(name: "Clicked"))
      }
      #expect(lines.all.map(\.message) == ["analytics event"])
    }

    @Test func passesTheEventOnUnchangedAndKeepsEarlierHooksMetadata() async throws {
      struct Tagger: Hook {
        func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
          var env = hc.message
          env.metadata["consent"] = "granted"
          return env
        }
      }
      let seen = Box<EventEnvelope?>(nil)
      struct Recorder: Hook {
        let seen: Box<EventEnvelope?>
        func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
          seen.value = hc.message
          return nil
        }
      }
      let (logger, _) = recordingLogger()
      try await Client(
        providers: [TestProvider("ok")],
        hooks: [Tagger(), LoggingHook(logger: logger), Recorder(seen: seen)]
      ).track(Event(name: "Clicked", properties: ["a": 1]))

      let env = try #require(seen.value)
      #expect(env.eventName == "Clicked")
      #expect(env.properties.count == 1)
      #expect(env.properties["a"] as? Int == 1)
      #expect(env.metadata["consent"] as? String == "granted")
    }

    @Test func writesProviderLinesWithoutStateWhenALaterHookDropsItsMetadata() async throws {
      struct Replacer: Hook {
        func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
          EventEnvelope(
            eventName: hc.message.eventName, properties: hc.message.properties,
            context: hc.message.context)
        }
      }
      let (logger, lines) = recordingLogger()
      try await Client(
        providers: [TestProvider("ok")], hooks: [LoggingHook(logger: logger), Replacer()]
      ).track(Event(name: "Clicked"))
      let delivered = try #require(lines.with("analytics event delivered").first)
      #expect(delivered.metadata["trace_id"] == nil)
      #expect(delivered.metadata["latency_ms"] == nil)
    }

    @Test func keepsLinesOfConcurrentCallsApart() async throws {
      let (logger, lines) = recordingLogger()
      let providers: [any Provider] = [
        TestProvider("a"), TestProvider("b"), TestProvider("failing", fails: true),
      ]
      let client = Client(providers: providers, hooks: [LoggingHook(logger: logger)])
      try await withThrowingTaskGroup(of: Void.self) { group in
        for _ in 0..<20 { group.addTask { try await trackProductViewed(client) } }
        try await group.waitForAll()
      }
      var perTrace: [String: Int] = [:]
      for line in lines.all { perTrace[string(line.metadata["trace_id"]) ?? "", default: 0] += 1 }
      #expect(perTrace.count == 20)
      #expect(perTrace.values.allSatisfy { $0 == 1 + providers.count })
    }

    @Test func metadataValuesKeepStructure() {
      #expect(LoggingHook.metadataValue(nil) == .string("null"))
      #expect(LoggingHook.metadataValue(3) == .string("3"))
      #expect(
        LoggingHook.metadataValue(["a", 1] as [Any?]) == .array([.string("a"), .string("1")]))
      #expect(
        LoggingHook.metadataValue(["k": true] as [String: Any?])
          == .dictionary(["k": .string("true")]))
    }
  }

  final class Box<Value: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private var stored: Value
    init(_ value: Value) { stored = value }
    var value: Value {
      get {
        lock.lock()
        defer { lock.unlock() }
        return stored
      }
      set {
        lock.lock()
        defer { lock.unlock() }
        stored = newValue
      }
    }
  }

#endif
