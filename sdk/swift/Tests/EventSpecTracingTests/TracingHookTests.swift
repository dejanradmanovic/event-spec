// Built only with the DistributedTracing trait, like the target it tests.
#if DistributedTracing

  import EventSpecAnalytics
  import EventSpecServerProvider
  import Foundation
  import InMemoryTracing
  import Testing
  import Tracing

  @testable import EventSpecTracing

  // MARK: - Support

  final class Box<Value>: @unchecked Sendable {
    private let lock = NSLock()
    private var value: Value
    init(_ value: Value) { self.value = value }
    var current: Value {
      lock.lock()
      defer { lock.unlock() }
      return value
    }
    func update(_ body: (inout Value) -> Void) {
      lock.lock()
      defer { lock.unlock() }
      body(&value)
    }
  }

  struct BackendDown: Error {}

  final class TestProvider: Provider, @unchecked Sendable {
    let metadata: ProviderMetadata
    let hooks: [any Hook] = []
    private let fails: Bool
    let received = Box<[TrackMessage]>([])

    init(_ name: String, fails: Bool = false) {
      metadata = ProviderMetadata(name: name, version: "0.0.0")
      self.fails = fails
    }

    private func outcome() async throws {
      await Task.yield()
      if fails { throw BackendDown() }
    }

    func track(_ message: TrackMessage) async throws {
      try await outcome()
      received.update { $0.append(message) }
    }
    func identify(_ message: IdentifyMessage) async throws { try await outcome() }
    func group(_ message: GroupMessage) async throws {}
    func page(_ message: PageMessage) async throws {}
    func alias(_ message: AliasMessage) async throws {}
    func flush() async throws {}
    func shutdown() async throws {}
  }

  /// Records the headers of every request and answers 202.
  final class CapturingTransport: HTTPTransport, @unchecked Sendable {
    let headers = Box<[[String: String]]>([])
    func send(_ request: HTTPRequest) async throws -> HTTPResponse {
      headers.update { $0.append(request.headers) }
      return HTTPResponse(statusCode: 202)
    }
  }

  extension FinishedInMemorySpan {
    func string(_ key: String) -> String? {
      if case .string(let value) = attributes.get(key) { return value }
      return nil
    }
  }

  // MARK: - Tests

  @Suite struct TracingHookTests {
    let tracer = InMemoryTracer()

    func spans() -> [FinishedInMemorySpan] { tracer.finishedSpans }

    func named(_ name: String) throws -> FinishedInMemorySpan {
      try #require(
        spans().first { $0.operationName == name },
        "no span \(name) in \(spans().map(\.operationName))")
    }

    func hook(recordUserId: Bool = false) -> TracingHook {
      TracingHook(tracer: tracer, recordUserId: recordUserId)
    }

    let dropAll = SamplingHook { _ in SamplingPolicy(strategy: .random, rate: 0) }

    @Test func recordsACallSpanUnderTheCurrentSpanWithAChildPerProvider() async throws {
      let client = Client(
        providers: [TestProvider("ok"), TestProvider("failing", fails: true)], hooks: [hook()])

      let parent = tracer.startSpan("request")
      _ = try await ServiceContext.withValue(parent.context) {
        try await client.trackDetailed(
          Event(name: "Product Viewed"),
          options: TrackOptions(contextOverride: AnalyticsContext(userId: "user-1")))
      }
      parent.end()

      #expect(spans().count == 4)
      let call = try named("analytics track")
      #expect(call.parentSpanID == parent.context.inMemorySpanContext?.spanID)
      #expect(call.traceID == parent.context.inMemorySpanContext?.traceID)
      #expect(call.kind == .internal)
      #expect(call.string(TracingAttributes.eventName) == "Product Viewed")
      #expect(call.string(TracingAttributes.operation) == "track")
      #expect(call.string(TracingAttributes.userId) == nil)
      #expect(call.string(TracingAttributes.outcome) == nil)
      #expect(call.status == nil)

      let ok = try named("analytics track ok")
      #expect(ok.parentSpanID == call.spanID)
      #expect(ok.string(TracingAttributes.provider) == "ok")
      #expect(ok.string(TracingAttributes.outcome) == "delivered")

      let failed = try named("analytics track failing")
      #expect(failed.parentSpanID == call.spanID)
      #expect(failed.string(TracingAttributes.outcome) == "failed")
      #expect(failed.string(TracingAttributes.errorType) == "EventSpecTracingTests.BackendDown")
      #expect(failed.status?.code == .error)
      #expect(failed.errors.count == 1)

      // Spans finish as they end: the call span ends after every provider span.
      #expect(spans().map(\.operationName).suffix(2) == ["analytics track", "request"])
    }

    @Test func endsEverySpanWhenEveryProviderFails() async throws {
      let client = Client(
        providers: [TestProvider("a", fails: true), TestProvider("b", fails: true)],
        hooks: [hook()])
      _ = try await client.trackDetailed(Event(name: "Clicked"))
      #expect(
        spans().map(\.operationName).sorted() == [
          "analytics track", "analytics track a", "analytics track b",
        ])
    }

    @Test func recordsTheUserIdOnlyWhenAskedTo() async throws {
      let client = Client(providers: [TestProvider("ok")], hooks: [hook(recordUserId: true)])
      try await client.track(
        Event(name: "Clicked"),
        options: TrackOptions(contextOverride: AnalyticsContext(userId: "user-1")))
      #expect(try named("analytics track").string(TracingAttributes.userId) == "user-1")
    }

    @Test func tracesTheOtherOperations() async throws {
      let client = Client(providers: [TestProvider("ok")], hooks: [hook()])
      _ = try await client.identify(userId: "user-1", traits: ["plan": "pro"])
      #expect(try named("analytics identify").string(TracingAttributes.eventName) == "$identify")
      _ = try named("analytics identify ok")
    }

    @Test func recordsAnEventDroppedAfterTheHookAsDroppedNotAsAnError() async throws {
      let client = Client(providers: [TestProvider("ok")], hooks: [hook(), dropAll])
      let result = try await client.trackDetailed(Event(name: "Clicked"))
      #expect(result.dropped)
      #expect(spans().count == 1)
      let call = try named("analytics track")
      #expect(call.string(TracingAttributes.outcome) == "dropped")
      #expect(call.string(TracingAttributes.dropReason) == "sampling policy")
      #expect(call.status == nil)
      #expect(call.errors.isEmpty)
    }

    @Test func leavesNoSpanForAnEventDroppedBeforeTheHook() async throws {
      let client = Client(providers: [TestProvider("ok")], hooks: [dropAll, hook()])
      try await client.track(Event(name: "Clicked"))
      #expect(spans().isEmpty)
    }

    @Test func recordsAnInvalidEventAsDropped() async throws {
      let validation = ValidationHook { name in
        EventSchema(
          eventName: name, properties: ["button": PropertySchema(type: .string, required: true)])
      }
      let client = Client(providers: [TestProvider("ok")], hooks: [hook(), validation])
      await #expect(throws: ValidationError.self) {
        try await client.track(Event(name: "Clicked", properties: ["other": 1]))
      }
      let call = try named("analytics track")
      #expect(call.string(TracingAttributes.outcome) == "dropped")
      #expect(call.string(TracingAttributes.dropReason)?.contains("button") == true)
    }

    @Test func twoHooksKeepTheirOwnSpans() async throws {
      let other = InMemoryTracer()
      let client = Client(
        providers: [TestProvider("ok")], hooks: [hook(), TracingHook(tracer: other)])
      try await client.track(Event(name: "Clicked"))
      #expect(try named("analytics track ok").string(TracingAttributes.outcome) == "delivered")
      #expect(
        other.finishedSpans.first { $0.operationName == "analytics track ok" }?.string(
          TracingAttributes.outcome) == "delivered")
      #expect(spans().count == 2)
      #expect(other.finishedSpans.count == 2)
    }

    @Test func changesNothingWithoutABootstrappedTracer() async throws {
      let provider = TestProvider("ok")
      // No tracer: the global one, a no-op because none is bootstrapped.
      let client = Client(providers: [provider], hooks: [TracingHook()])
      try await client.track(Event(name: "Clicked", properties: ["a": 1]))
      #expect(provider.received.current.count == 1)
      #expect(provider.received.current.first?.properties["a"] as? Int == 1)
    }

    @Test func theProvidersRequestsCarryTheProviderSpansContext() async throws {
      let transport = CapturingTransport()
      var pc = ProviderConfig()
      pc.batchSize = 1  // sent during the call, not in a later batch
      pc.retry = RetryConfig(maxRetries: 0)
      pc.rateLimit = RateLimitConfig(requestsPerSecond: 0)
      let provider = try EventSpecProvider(
        config: EventSpecConfig(
          baseURL: "https://events.test", apiKey: "key", source: "test", providerConfig: pc),
        transport: TraceContextTransport(wrapping: transport, instrument: tracer))
      let client = Client(providers: [provider], hooks: [hook()])
      _ = try await client.identify(userId: "user-1", traits: ["plan": "pro"])

      let span = try named("analytics identify \(provider.metadata.name)")
      let headers = try #require(transport.headers.current.first)
      #expect(transport.headers.current.count == 1)
      #expect(headers[InMemoryTracer.traceIDKey] == span.traceID)
      #expect(headers[InMemoryTracer.spanIDKey] == span.spanID)
      #expect(headers["Authorization"] == "Bearer key")  // the provider's own headers are kept
    }

    @Test func theTransportAddsNothingOutsideATrace() async throws {
      let transport = CapturingTransport()
      let request = HTTPRequest(
        url: URL(string: "https://example.com")!, headers: ["a": "b"], body: Data())
      _ = try await TraceContextTransport(wrapping: transport, instrument: tracer).send(request)
      #expect(transport.headers.current == [["a": "b"]])
    }
  }

#endif
