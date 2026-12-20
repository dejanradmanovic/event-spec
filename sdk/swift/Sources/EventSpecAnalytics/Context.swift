import Foundation

/// Identity and attribute state carried through the event pipeline.
///
/// `@unchecked Sendable` because `attributes` holds `Any?`: values must be immutable value types
/// (strings, numbers, booleans, dates, and arrays or dictionaries of those). Passing a reference
/// type that is mutated after the call is a data race.
public struct AnalyticsContext: @unchecked Sendable {
  public var userId: String
  public var anonymousId: String
  public var attributes: [String: Any?]

  public init(userId: String = "", anonymousId: String = "", attributes: [String: Any?] = [:]) {
    self.userId = userId
    self.anonymousId = anonymousId
    self.attributes = attributes
  }

  /// Combines `base` and `override`: non-empty override fields win, and attributes are merged
  /// key by key with override keys winning.
  public static func merge(_ base: AnalyticsContext, _ override: AnalyticsContext)
    -> AnalyticsContext
  {
    AnalyticsContext(
      userId: override.userId.isEmpty ? base.userId : override.userId,
      anonymousId: override.anonymousId.isEmpty ? base.anonymousId : override.anonymousId,
      attributes: base.attributes.merging(override.attributes) { _, new in new }
    )
  }

  /// This context with `ip` folded into `ip_address`, the canonical spelling. When a level sets
  /// both, `ip_address` wins and `ip` is dropped.
  func normalizingAliases() -> AnalyticsContext {
    guard let ip = attributes["ip"] else { return self }
    var copy = self
    copy.attributes.removeValue(forKey: "ip")
    if copy.attributes["ip_address"] == nil { copy.attributes["ip_address"] = ip }
    return copy
  }

  /// Level 2 of the context chain when bound with `withTransaction(_:operation:)`: the Swift
  /// equivalent of Go's transaction context stored in `context.Context`, scoped to a task tree.
  @TaskLocal public static var transaction: AnalyticsContext?

  /// Runs `operation` with `context` bound as the transaction context for every client call made
  /// inside it, including from child tasks. Use it in server middleware for per-request identity.
  #if compiler(>=6.2)
    nonisolated(nonsending) public static func withTransaction<R>(
      _ context: AnalyticsContext,
      operation: nonisolated(nonsending) () async throws -> R
    ) async rethrows -> R {
      try await $transaction.withValue(context, operation: operation)
    }
  #else
    public static func withTransaction<R>(
      _ context: AnalyticsContext,
      isolation: isolated (any Actor)? = #isolation,
      operation: () async throws -> R
    ) async rethrows -> R {
      try await $transaction.withValue(context, operation: operation)
    }
  #endif
}

private final class GlobalState: @unchecked Sendable {
  private let lock = NSLock()
  private var context = AnalyticsContext()
  private var hooks: [any Hook] = []

  func setContext(_ ctx: AnalyticsContext) {
    lock.lock()
    defer { lock.unlock() }
    context = ctx
  }

  func addHooks(_ newHooks: [any Hook]) {
    lock.lock()
    defer { lock.unlock() }
    hooks.append(contentsOf: newHooks)
  }

  func snapshot() -> (AnalyticsContext, [any Hook]) {
    lock.lock()
    defer { lock.unlock() }
    return (context, hooks)
  }

  func reset() {
    lock.lock()
    defer { lock.unlock() }
    context = AnalyticsContext()
    hooks = []
  }
}

private let globalState = GlobalState()

/// Sets the global analytics context: level 1, the lowest priority, applied to every client.
public func setGlobalContext(_ context: AnalyticsContext) {
  globalState.setContext(context)
}

/// Appends API-level hooks. They run first in the governance-first order on every client.
public func addGlobalHooks(_ hooks: any Hook...) {
  globalState.addHooks(hooks)
}

/// Clears the global context and global hooks. Intended for tests.
public func resetGlobalState() {
  globalState.reset()
}

func globalSnapshot() -> (AnalyticsContext, [any Hook]) {
  globalState.snapshot()
}
