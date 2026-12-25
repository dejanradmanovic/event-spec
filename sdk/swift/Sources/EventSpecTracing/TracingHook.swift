// The hook needs swift-distributed-tracing, which the package resolves only when the app enables
// the DistributedTracing trait. Without it, using the EventSpecTracing product fails here with
// instructions.
#if !DistributedTracing
  #error(
    "EventSpecTracing needs the DistributedTracing trait: add traits: [\"DistributedTracing\"] to the event-spec package dependency"
  )
#else

  import EventSpecAnalytics
  import EventSpecHTTP
  import Tracing

  /// Span attribute keys. They are the same in every event-spec SDK.
  public enum TracingAttributes {
    /// Event name; `$identify`, `$group`, `$page` or `$alias` for the other operations.
    public static let eventName = "analytics.event.name"
    /// `track`, `identify`, `group`, `page` or `alias`.
    public static let operation = "analytics.operation"
    /// Provider name, on provider spans.
    public static let provider = "analytics.provider"
    /// `delivered`, `failed` or `dropped`.
    public static let outcome = "analytics.outcome"
    /// Why a hook dropped the event, on call spans.
    public static let dropReason = "analytics.drop_reason"
    /// Semantic convention: the type of a provider's error.
    public static let errorType = "error.type"
    /// Semantic convention: the user ID, only with `recordUserId`.
    public static let userId = "user.id"
  }

  /// Traces analytics calls with
  /// [swift-distributed-tracing](https://github.com/apple/swift-distributed-tracing): a span per
  /// call, a child of the span in `ServiceContext.current`, and a child span per provider.
  /// Providers, and the requests they make, run with their span's context bound, so
  /// ``TraceContextTransport`` can send it. Export to OpenTelemetry by bootstrapping
  /// [swift-otel](https://github.com/swift-otel/swift-otel); without a bootstrapped tracer the
  /// spans are no-ops.
  public struct TracingHook: ContextHook {
    // nil when the tracer is a no-op.
    private let tracer: (any Tracer)?
    private let recordUserId: Bool
    private let key = SpanKey()

    /// - Parameters:
    ///   - tracer: The tracer. Defaults to `InstrumentationSystem.tracer`, looked up here: call
    ///     `InstrumentationSystem.bootstrap` before creating the hook.
    ///   - recordUserId: Record the merged analytics context's user ID as `user.id` on call spans.
    ///     Off by default: a user ID is personal data, and traces are often kept and shared more
    ///     widely than analytics data.
    public init(tracer: (any Tracer)? = nil, recordUserId: Bool = false) {
      // Without a tracer every span would be a no-op with nothing to bind, so the hook then runs
      // calls exactly as they would run without it.
      let tracer = tracer ?? InstrumentationSystem.tracer
      self.tracer = tracer is NoOpTracer ? nil : tracer
      self.recordUserId = recordUserId
    }

    /// `nil` without a tracer, so the client doesn't wrap calls for the hook at all.
    public var contextHook: (any ContextHook)? { tracer == nil ? nil : self }

    /// Runs the rest of the call in the call span's context and ends the span after every
    /// provider. A call a later hook cancelled, such as one sampling dropped or validation
    /// rejected, is recorded as dropped, not as an error, with the reason in
    /// `analytics.drop_reason`.
    public func withCall<T>(_ hc: HookContext, _ body: () async throws -> T) async throws -> T {
      guard let tracer else { return try await body() }
      let span = tracer.startSpan(
        "analytics \(hc.operation.rawValue)", context: ServiceContext.current ?? .topLevel,
        ofKind: .internal)
      defer { span.end() }
      if span.isRecording {
        span.attributes[TracingAttributes.eventName] = hc.eventName
        span.attributes[TracingAttributes.operation] = hc.operation.rawValue
        if recordUserId && !hc.context.userId.isEmpty {
          span.attributes[TracingAttributes.userId] = hc.context.userId
        }
      }
      var spans = SpanKey.callSpans
      spans[ObjectIdentifier(key)] = span
      do {
        return try await SpanKey.$callSpans.withValue(spans) {
          try await ServiceContext.withValue(span.context) { try await body() }
        }
      } catch {
        Self.recordDrop(span, error)
        throw error
      }
    }

    /// Records a call a later hook cancelled on the call span: a drop (a `DropError`, such as
    /// `SampledError`), after which the call returns normally, or another error.
    public func complete(_ hc: HookContext, error: (any Error)?) {
      guard let error, let span = SpanKey.callSpans[ObjectIdentifier(key)] else { return }
      Self.recordDrop(span, error)
    }

    /// Marks the call span dropped. The reason is a `DropError`'s `reason` when it has one, else
    /// the error's description.
    private static func recordDrop(_ span: any Span, _ error: any Error) {
      guard span.isRecording else { return }
      var reason = String(describing: error)
      if let drop = error as? any DropError, !drop.reason.isEmpty { reason = drop.reason }
      span.attributes[TracingAttributes.outcome] = "dropped"
      span.attributes[TracingAttributes.dropReason] = reason
    }

    /// Runs one provider's call, and its `after`, `error` and `finally`, in the provider span's
    /// context, and ends the span after them.
    public func withProvider<T>(_ hc: HookContext, _ body: () async throws -> T) async throws -> T {
      guard let tracer else { return try await body() }
      let span = tracer.startSpan(
        "analytics \(hc.operation.rawValue) \(hc.provider ?? "")",
        context: ServiceContext.current ?? .topLevel, ofKind: .internal)
      defer { span.end() }
      if span.isRecording {
        span.attributes[TracingAttributes.eventName] = hc.eventName
        span.attributes[TracingAttributes.operation] = hc.operation.rawValue
        span.attributes[TracingAttributes.provider] = hc.provider ?? ""
      }
      var spans = SpanKey.providerSpans
      spans[ObjectIdentifier(key)] = span
      return try await SpanKey.$providerSpans.withValue(spans) {
        try await ServiceContext.withValue(span.context) { try await body() }
      }
    }

    private var providerSpan: (any Span)? { SpanKey.providerSpans[ObjectIdentifier(key)] }

    public func after(_ hc: HookContext, result: HookResult, hints: HookHints) async throws {
      providerSpan?.attributes[TracingAttributes.outcome] = result.dropped ? "dropped" : "delivered"
    }

    public func error(_ hc: HookContext, error: any Error, hints: HookHints) {
      guard let span = providerSpan, span.isRecording else { return }
      span.attributes[TracingAttributes.outcome] = "failed"
      span.attributes[TracingAttributes.errorType] = String(reflecting: type(of: error))
      span.recordError(error)
      span.setStatus(SpanStatus(code: .error, message: String(describing: error)))
    }
  }

  /// Identifies one hook's spans among those of every `TracingHook` on the call.
  private final class SpanKey: Sendable {
    @TaskLocal static var providerSpans: [ObjectIdentifier: any Span] = [:]
    @TaskLocal static var callSpans: [ObjectIdentifier: any Span] = [:]
  }

  /// An `HTTPTransport` that adds the trace context bound in `ServiceContext.current` to every
  /// request, through the bootstrapped instrument (for swift-otel, the W3C `traceparent` and
  /// `tracestate` headers), then sends it with `base`. Pass it as a provider's transport:
  ///
  /// ```swift
  /// try EventSpecProvider(config: config, transport: TraceContextTransport())
  /// ```
  public struct TraceContextTransport: HTTPTransport {
    private let base: any HTTPTransport
    private let instrument: (any Instrument)?

    /// - Parameters:
    ///   - base: The transport that sends the requests. Defaults to `URLSessionTransport()`.
    ///   - instrument: The instrument that writes the headers. Defaults to
    ///     `InstrumentationSystem.instrument`, looked up on each request.
    public init(
      wrapping base: any HTTPTransport = URLSessionTransport(), instrument: (any Instrument)? = nil
    ) {
      self.base = base
      self.instrument = instrument
    }

    public func send(_ request: HTTPRequest) async throws -> HTTPResponse {
      guard let context = ServiceContext.current else { return try await base.send(request) }
      var request = request
      (instrument ?? InstrumentationSystem.instrument).inject(
        context, into: &request.headers, using: HeadersInjector())
      return try await base.send(request)
    }
  }

  private struct HeadersInjector: Injector {
    func inject(_ value: String, forKey key: String, into carrier: inout [String: String]) {
      carrier[key] = value
    }
  }

#endif
