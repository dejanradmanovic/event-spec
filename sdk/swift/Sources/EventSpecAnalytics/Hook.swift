/// Open-ended values passed from a call site to every hook stage.
public typealias HookHints = [String: any Sendable]

/// The analytics call a hook is running for.
public enum AnalyticsOperation: String, Sendable {
  case track, identify, group, page, alias
}

/// The mutable event representation passed through `before` hooks. Return a replacement from
/// `before` to change what subsequent hooks and every provider receive.
///
/// `@unchecked Sendable` for the same reason as `AnalyticsContext`: property values must be
/// immutable value types.
public struct EventEnvelope: @unchecked Sendable {
  public var eventName: String
  public var properties: [String: Any?]
  public var context: AnalyticsContext
  /// Hook-private data: routing hints, consent flags, enrichment.
  public var metadata: [String: Any?]

  public init(
    eventName: String,
    properties: [String: Any?] = [:],
    context: AnalyticsContext = AnalyticsContext(),
    metadata: [String: Any?] = [:]
  ) {
    self.eventName = eventName
    self.properties = properties
    self.context = context
    self.metadata = metadata
  }
}

/// What a hook sees at each stage.
public struct HookContext: Sendable {
  public var operation: AnalyticsOperation
  public var eventName: String
  public var context: AnalyticsContext
  /// The event as it currently stands, including its properties. In `before` it reflects every
  /// replacement returned by earlier hooks.
  public var message: EventEnvelope
  /// The provider this result is for. `nil` in `before`, set in `after`, `error` and `finally`.
  public var provider: String?

  public init(
    operation: AnalyticsOperation,
    eventName: String,
    context: AnalyticsContext,
    message: EventEnvelope,
    provider: String? = nil
  ) {
    self.operation = operation
    self.eventName = eventName
    self.context = context
    self.message = message
    self.provider = provider
  }
}

/// The outcome passed to `after` and `finally`.
public struct HookResult: Sendable {
  public var delivered: Bool
  public var dropped: Bool
  public var error: (any Error)?

  public init(delivered: Bool, dropped: Bool = false, error: (any Error)? = nil) {
    self.delivered = delivered
    self.dropped = dropped
    self.error = error
  }
}

/// Middleware for the event pipeline.
///
/// Ordering is governance-first: global hooks, then client hooks, then provider hooks for
/// `before`; the reverse for `after`, `error` and `finally`. `before` runs once and gates every
/// provider; the other three run once per provider result.
///
/// Every stage has a default no-op implementation, so a hook implements only what it needs.
public protocol Hook: Sendable {
  /// Return a replacement envelope to change the event, `nil` to leave it as is, or throw to
  /// cancel the event for every provider. Throw a `DropError`, such as
  /// `EventDroppedError(reason:)`, to drop it on purpose: the call then returns normally and its
  /// `DispatchResult` reports the drop. Any other error reaches the caller.
  func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope?

  /// Called per provider on success. A thrown error is ignored: delivery has already happened.
  func after(_ hc: HookContext, result: HookResult, hints: HookHints) async throws

  /// Called per provider on failure.
  func error(_ hc: HookContext, error: any Error, hints: HookHints)

  /// Always called after `after` or `error`.
  func finally(_ hc: HookContext, result: HookResult, hints: HookHints)

  /// Optional. Runs once per call, in reverse hook order, for every hook whose `before` ran:
  /// after every provider's `finally`, or as soon as a `before` throws to cancel the call, with
  /// that error: a `DropError` such as `SampledError` for a drop, or another error such as
  /// `ValidationError`. `error` is `nil` when the event was dispatched, including to no providers.
  func complete(_ hc: HookContext, error: (any Error)?)

  /// The hook as a `ContextHook`, or `nil`; the client wraps calls only for a non-`nil` one. It is
  /// provided for every hook, and the client uses it instead of a dynamic cast, which would cost
  /// every call. A `ContextHook` can return `nil` when it has nothing to bind, such as a tracing
  /// hook without a tracer, so the client doesn't wrap calls for it.
  var contextHook: (any ContextHook)? { get }
}

extension Hook {
  public func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? { nil }
  public func after(_ hc: HookContext, result: HookResult, hints: HookHints) async throws {}
  public func error(_ hc: HookContext, error: any Error, hints: HookHints) {}
  public func finally(_ hc: HookContext, result: HookResult, hints: HookHints) {}
  public func complete(_ hc: HookContext, error: (any Error)?) {}
  public var contextHook: (any ContextHook)? { nil }
}

/// A hook that runs the rest of a call, or one provider's call, inside its own scope: for
/// example with its span bound to a task-local such as `ServiceContext.current`. The client
/// wraps calls only for hooks that conform, so other hooks cost nothing extra.
public protocol ContextHook: Hook {
  /// Called right after this hook's `before`; the client runs the rest of the call inside
  /// `body`: the later hooks' `before`, every provider, and the `after`, `error`, `finally` and
  /// `complete` stages. Must call `body` exactly once and return its result.
  func withCall<T>(_ hc: HookContext, _ body: () async throws -> T) async throws -> T

  /// Runs one provider's call, and that provider's `after`, `error` and `finally`, inside
  /// `body`; `hc.provider` is set. Hooks wrap the call in forward order. Must call `body` exactly
  /// once and return its result.
  func withProvider<T>(_ hc: HookContext, _ body: () async throws -> T) async throws -> T
}

extension ContextHook {
  public var contextHook: (any ContextHook)? { self }
  public func withCall<T>(_ hc: HookContext, _ body: () async throws -> T) async throws -> T {
    try await body()
  }
  public func withProvider<T>(_ hc: HookContext, _ body: () async throws -> T) async throws -> T {
    try await body()
  }
}
