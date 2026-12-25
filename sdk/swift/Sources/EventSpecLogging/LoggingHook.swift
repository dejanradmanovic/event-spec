// The hook needs swift-log, which the package resolves only when the app enables the SwiftLog
// trait. Without it, using the EventSpecLogging product fails here with instructions.
#if !SwiftLog
  #error(
    "EventSpecLogging needs the SwiftLog trait: add traits: [\"SwiftLog\"] to the event-spec package dependency"
  )
#else

  import Dispatch
  import EventSpecAnalytics
  import Logging

  /// Logs every analytics call and each provider's outcome through
  /// [swift-log](https://github.com/apple/swift-log): one line when the call is dispatched, then
  /// one per provider — delivered or dropped at `level`, failed at `.error`. Every line of a call
  /// carries the same `trace_id`. The fields are logger metadata, so a structured backend emits them
  /// as fields.
  ///
  /// Only property names are logged unless `propertyValues` is set, because analytics properties
  /// often carry personal data.
  ///
  /// A call a later hook drops, throwing a `DropError` such as `SampledError`, gets an
  /// `analytics event dropped` line with the drop's reason as `drop_reason`. Register the hook
  /// after hooks that drop events, such as sampling, to log only the events that are sent: a hook
  /// that cancels an event before this one leaves no line.
  public struct LoggingHook: Hook {
    public typealias TraceID = @Sendable (HookContext) -> String?

    private let logger: Logger
    private let level: Logger.Level
    private let propertyValues: Bool
    private let traceId: TraceID

    /// - Parameters:
    ///   - logger: where lines are written.
    ///   - level: level of the dispatch, delivered and dropped lines. Failures always use `.error`.
    ///   - propertyValues: log property names and values instead of names only. Only set it where
    ///     the logs may hold the personal data that analytics properties can carry.
    ///   - traceId: returns the active trace's ID, or `nil`. When it returns `nil` or an empty
    ///     string, a random W3C-format ID is generated per call.
    public init(
      logger: Logger = Logger(label: "event-spec.analytics"),
      level: Logger.Level = .info,
      propertyValues: Bool = false,
      traceId: @escaping TraceID = { _ in nil }
    ) {
      self.logger = logger
      self.level = level
      self.propertyValues = propertyValues
      self.traceId = traceId
    }

    public func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
      let state = CallState(
        traceId: resolveTraceId(hc), start: DispatchTime.now().uptimeNanoseconds)
      let env = hc.message

      if logger.logLevel <= level {
        var metadata: Logger.Metadata = [
          "event": .string(hc.eventName),
          "operation": .string(hc.operation.rawValue),
          "user_id": .string(hc.context.userId),
          "anonymous_id": .string(hc.context.anonymousId),
        ]
        if !env.properties.isEmpty {
          metadata["properties"] =
            propertyValues
            ? .dictionary(env.properties.mapValues(Self.metadataValue))
            : .array(env.properties.keys.sorted().map { .string($0) })
        }
        metadata["trace_id"] = .string(state.traceId)
        logger.log(level: level, "analytics event", metadata: metadata)
      }

      // A copy, so the envelope the hook was given is never changed.
      var out = env
      out.metadata[Self.metadataKey] = state
      return out
    }

    public func after(_ hc: HookContext, result: HookResult, hints: HookHints) async throws {
      guard logger.logLevel <= level else { return }
      if result.dropped {
        logger.log(
          level: level, "analytics event dropped", metadata: outcomeMetadata(hc, outcome: "dropped")
        )
      } else {
        logger.log(
          level: level, "analytics event delivered",
          metadata: outcomeMetadata(hc, outcome: "delivered"))
      }
    }

    /// Logs a call a hook dropped (a `DropError`, such as `SampledError`), with the hook's reason.
    /// Other calls are already logged per provider, and an error that cancelled the call reaches
    /// the caller.
    public func complete(_ hc: HookContext, error: (any Error)?) {
      guard let drop = error as? any DropError, logger.logLevel <= level else { return }
      var metadata: Logger.Metadata = [
        "event": .string(hc.eventName),
        "operation": .string(hc.operation.rawValue),
        "outcome": .string("dropped"),
      ]
      if !drop.reason.isEmpty { metadata["drop_reason"] = .string(drop.reason) }
      let state = hc.message.metadata[Self.metadataKey].flatMap { $0 as? CallState }
      if let id = state?.traceId ?? nonEmpty(traceId(hc)) {
        metadata["trace_id"] = .string(id)
      }
      logger.log(level: level, "analytics event dropped", metadata: metadata)
    }

    public func error(_ hc: HookContext, error: any Error, hints: HookHints) {
      guard logger.logLevel <= .error else { return }
      var metadata = outcomeMetadata(hc, outcome: "failed")
      metadata["error"] = .string(String(describing: error))
      logger.log(level: .error, "analytics event failed", metadata: metadata)
    }

    private func outcomeMetadata(_ hc: HookContext, outcome: String) -> Logger.Metadata {
      var metadata: Logger.Metadata = [
        "event": .string(hc.eventName),
        "operation": .string(hc.operation.rawValue),
        "provider": .string(hc.provider ?? ""),
        "outcome": .string(outcome),
      ]
      let state = hc.message.metadata[Self.metadataKey].flatMap { $0 as? CallState }
      if let state {
        let micros = (DispatchTime.now().uptimeNanoseconds - state.start) / 1_000
        metadata["latency_ms"] = .stringConvertible(Double(micros) / 1_000)
      }
      // Without state (a later hook replaced the envelope and dropped its metadata), fall back to
      // the active trace's ID, and never generate one, which would match no other line.
      if let id = state?.traceId ?? nonEmpty(traceId(hc)) {
        metadata["trace_id"] = .string(id)
      }
      return metadata
    }

    private func resolveTraceId(_ hc: HookContext) -> String {
      nonEmpty(traceId(hc)) ?? Self.newTraceId()
    }

    private func nonEmpty(_ id: String?) -> String? {
      guard let id, !id.isEmpty else { return nil }
      return id
    }

    /// Key under which `before` leaves the call's state, in the envelope's hook-private metadata.
    static let metadataKey = "event-spec.logging"

    /// What `before` records for the provider lines of the same call. Immutable, so the
    /// per-provider stages may read it concurrently.
    struct CallState: Sendable {
      let traceId: String
      let start: UInt64
    }

    /// 16 random bytes as 32 lowercase hex characters, the W3C trace-id format.
    static func newTraceId() -> String {
      var rng = SystemRandomNumberGenerator()
      return (0..<16).map { _ in
        let byte = UInt8.random(in: .min ... .max, using: &rng)
        return (byte < 16 ? "0" : "") + String(byte, radix: 16)
      }.joined()
    }

    /// A property value as logger metadata: strings, numbers and booleans as text, nested arrays
    /// and dictionaries kept as structure.
    static func metadataValue(_ value: Any?) -> Logger.MetadataValue {
      switch value {
      case nil: return .string("null")
      case let string as String: return .string(string)
      case let array as [Any?]: return .array(array.map(metadataValue))
      case let dictionary as [String: Any?]: return .dictionary(dictionary.mapValues(metadataValue))
      case let some?: return .string(String(describing: some))
      }
    }
  }

#endif
