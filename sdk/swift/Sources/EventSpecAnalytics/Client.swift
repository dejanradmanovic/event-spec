import Foundation

/// The lifecycle state of an event in its spec.
public enum EventStatus: String, Sendable {
  case draft, active, deprecated, deleted
}

/// The canonical event passed to `Client.track`.
///
/// `nil` property values are dropped before hooks and providers see the event, so an optional
/// field the caller left unset is absent rather than present-and-null.
public struct Event: @unchecked Sendable {
  public var name: String
  public var status: EventStatus
  public var properties: [String: Any?]

  public init(name: String, status: EventStatus = .active, properties: [String: Any?] = [:]) {
    self.name = name
    self.status = status
    self.properties = properties
  }
}

/// Per-call overrides for `track`, `identify`, `group`, `page` and `alias`.
public struct TrackOptions: Sendable {
  /// Level 4 of the context chain, the highest priority.
  public var contextOverride: AnalyticsContext?
  public var hints: HookHints
  /// Drop the call before any hook or provider runs. Draft events behave this way by default.
  public var noop: Bool
  /// The event's lifecycle status, for a call with no `Event` to carry it: `identify`, `group`,
  /// `page` and `alias`. A `.draft` call is dropped unless the client enables draft dispatch, as a
  /// draft `track` is. Generated wrappers for draft identify, group, page and alias events set it;
  /// `track` takes the status from `Event.status`.
  public var status: EventStatus?
  /// Send the call only to the providers with these destination names: the name given to
  /// `addNamedProvider` or `init(namedProviders:)`, or else the provider's type name,
  /// `metadata.name`. `nil` or empty: every provider. Generated wrappers set it from the event
  /// spec's `destinations` when the caller hasn't.
  public var destinations: [String]?
  /// Attach only these context attributes to the call: the merged context's other attributes
  /// are dropped before hooks and providers see it. The context's `userId` and `anonymousId`
  /// are always kept. `nil` or empty: every attribute. Generated wrappers set it from the event
  /// spec's `context_properties` when the caller hasn't.
  public var contextProperties: [String]?
  /// How a property that is also a context attribute is resolved, for the properties every
  /// provider gets. `nil` means `.eventWins`. Hooks see the event's own properties. Generated
  /// wrappers set it from the event spec's `property_priority`.
  public var propertyPriority: PropertyPriority?
  /// Renames the event name and properties per destination, keyed by destination name or by
  /// provider type name, `metadata.name`. A provider takes the override under its destination
  /// name when there is one, else the one under its type name; with neither it gets the call
  /// unchanged. Hooks see the spec's own names. Empty: no overrides. Generated wrappers set it
  /// from the event spec's `provider_overrides`.
  public var providerOverrides: [String: ProviderOverride]

  public init(
    contextOverride: AnalyticsContext? = nil,
    hints: HookHints = [:],
    noop: Bool = false,
    status: EventStatus? = nil,
    destinations: [String]? = nil,
    contextProperties: [String]? = nil,
    propertyPriority: PropertyPriority? = nil,
    providerOverrides: [String: ProviderOverride] = [:]
  ) {
    self.contextOverride = contextOverride
    self.hints = hints
    self.noop = noop
    self.status = status
    self.destinations = destinations
    self.contextProperties = contextProperties
    self.propertyPriority = propertyPriority
    self.providerOverrides = providerOverrides
  }
}

/// Renames what one destination gets for a call.
public struct ProviderOverride: Sendable, Equatable {
  /// When set, replaces a track call's event name.
  public var eventName: String?
  /// Renames the properties (or traits) the provider gets, from the name the event spec declares
  /// to the provider's name. A property it doesn't list keeps its name. A key with a dot is a
  /// path into an object property, such as `shipping_address.city`: that field moves to a
  /// top-level property of the new name, and an object the move leaves empty is removed.
  public var propertyMap: [String: String]

  public init(eventName: String? = nil, propertyMap: [String: String] = [:]) {
    self.eventName = eventName
    self.propertyMap = propertyMap
  }

  /// The envelope a provider gets under this override. A renamed property replaces one the
  /// call sends under the new name.
  func apply(to envelope: EventEnvelope, operation: AnalyticsOperation) -> EventEnvelope {
    var out = envelope
    if let eventName, !eventName.isEmpty, operation == .track {
      out.eventName = eventName
    }
    if !propertyMap.isEmpty {
      out.properties = Self.rename(envelope.properties, propertyMap)
    }
    return out
  }

  /// Applies a property map: first the dotted paths, in sorted order, then the plain renames,
  /// then the moved fields, which win over a property of the same name.
  static func rename(_ properties: [String: Any?], _ propertyMap: [String: String])
    -> [String: Any?]
  {
    var work = properties
    var moved: [String: Any?] = [:]
    for path in propertyMap.keys.filter({ $0.contains(".") }).sorted() {
      let segments = path.split(separator: ".", omittingEmptySubsequences: false).map(String.init)
      if let value = takePath(&work, segments[...]), let target = propertyMap[path] {
        moved.updateValue(value, forKey: target)
      }
    }
    var props: [String: Any?] = work.filter { propertyMap[$0.key] == nil }
    for (key, value) in work {
      if let renamed = propertyMap[key] { props[renamed] = value }
    }
    for (key, value) in moved {
      props.updateValue(value, forKey: key)
    }
    return props
  }

  /// Removes the value at path from dict and returns it, or nil, changing nothing, when an
  /// object on the path is missing or isn't a dictionary, or the field isn't there. An object
  /// left empty is removed from its parent. The value comes back wrapped once, so a field
  /// holding nil is told apart from a missing one.
  private static func takePath(_ dict: inout [String: Any?], _ path: ArraySlice<String>)
    -> Any??
  {
    guard let key = path.first else { return nil }
    if path.count == 1 {
      guard let value = dict[key] else { return nil }
      dict.removeValue(forKey: key)
      return .some(value)
    }
    guard let entry = dict[key], let unwrapped = entry, var child = asDictionary(unwrapped)
    else { return nil }
    guard let value = takePath(&child, path.dropFirst()) else { return nil }
    if child.isEmpty {
      dict.removeValue(forKey: key)
    } else {
      dict[key] = child
    }
    return value
  }

  private static func asDictionary(_ value: Any) -> [String: Any?]? {
    if let d = value as? [String: Any?] { return d }
    if let d = value as? [String: Any] { return d.mapValues { $0 } }
    return nil
  }
}

/// Which value providers get when an event property and a context attribute share a name.
public enum PropertyPriority: String, Sendable {
  /// The event's value (the default).
  case eventWins = "event_wins"
  /// The context's value.
  case contextWins = "context_wins"
  /// Two dictionaries merged key by key, recursively, the event's values winning on conflicts.
  /// When either value isn't a dictionary, the event's value wins.
  case merge

  /// `properties` with each key that is also a context attribute set to the value this
  /// priority picks.
  func resolve(_ properties: [String: Any?], _ attributes: [String: Any?]) -> [String: Any?] {
    if self == .eventWins { return properties }
    var out = properties
    for (key, value) in properties {
      guard let contextValue = attributes[key] else { continue }
      out[key] = self == .contextWins ? contextValue : Self.deepMerge(contextValue, value)
    }
    return out
  }

  private static func deepMerge(_ base: Any?, _ top: Any?) -> Any? {
    guard let base = base as? [String: Any?], let top = top as? [String: Any?] else { return top }
    var out = base
    for (key, value) in top {
      if let existing = out[key] {
        out[key] = deepMerge(existing, value)
      } else {
        out[key] = value
      }
    }
    return out
  }
}

public enum DeliveryState: String, Sendable {
  /// The event entered the provider's queue.
  case accepted
  /// The provider confirmed receipt.
  case delivered
  /// The provider rejected the event.
  case failed
  /// The event was intentionally discarded.
  case dropped
}

public struct ProviderResult: Sendable {
  public var providerName: String
  public var state: DeliveryState
  public var error: (any Error)?
  /// Seconds spent in the provider call.
  public var latency: Double
}

public struct DispatchResult: Sendable {
  public var success: [ProviderResult]
  public var failed: [ProviderResult]
  /// True when a `before` hook dropped the call by throwing a `DropError`, such as
  /// `EventDroppedError` or `SampledError`: no provider was called.
  public var dropped: Bool = false
  /// The drop's `reason` when `dropped`; empty otherwise, or when the hook gave none.
  public var dropReason: String = ""

  /// True when at least one provider succeeded.
  public var partialSuccess: Bool { !success.isEmpty }

  public static let empty = DispatchResult(success: [], failed: [])
}

/// The primary API for sending analytics events.
///
/// Context is merged from four levels, highest priority last: global (`setGlobalContext`),
/// transaction (`AnalyticsContext.withTransaction` or `withTransaction(_:)`), client
/// (`init(context:)` or `setContext`), and invocation (`TrackOptions.contextOverride`).
///
/// Draft events, and calls with `TrackOptions.noop`, are dropped before any hook or provider runs
/// unless the client was created with `allowDraftDispatch: true`, which lets draft events through.
public final class Client: Sendable {
  private struct State {
    var providers: [any Provider]
    /// The destination name of each provider, in the same order; `nil` means `metadata.name`.
    var names: [String?]
    var hooks: [any Hook]
    var context: AnalyticsContext
  }

  private let state: Locked<State>
  private let transaction: AnalyticsContext?
  private let allowDraftDispatch: Bool
  private let onWarning: (@Sendable (String) -> Void)?
  /// The destination names this client has warned about; shared with its transactions.
  private let warned: Locked<Set<String>>

  /// - Parameters:
  ///   - providers: Providers matched against an event's destinations by their type name,
  ///     `metadata.name`.
  ///   - namedProviders: Providers keyed by destination name, which an event's destinations match
  ///     instead of the type name, so two providers of the same type can be told apart.
  ///   - onWarning: Receives the client's warnings, for example about an event's destination that
  ///     no provider is registered under. `nil` writes them to standard error.
  public init(
    providers: [any Provider] = [],
    namedProviders: [String: any Provider] = [:],
    hooks: [any Hook] = [],
    context: AnalyticsContext = AnalyticsContext(),
    allowDraftDispatch: Bool = false,
    onWarning: (@Sendable (String) -> Void)? = nil
  ) {
    let named = namedProviders.sorted { $0.key < $1.key }
    self.state = Locked(
      State(
        providers: providers + named.map(\.value),
        names: Array(repeating: nil, count: providers.count) + named.map(\.key),
        hooks: hooks,
        context: context
      ))
    self.transaction = nil
    self.allowDraftDispatch = allowDraftDispatch
    self.onWarning = onWarning
    self.warned = Locked([])
  }

  private init(
    state: State, transaction: AnalyticsContext?, allowDraftDispatch: Bool,
    onWarning: (@Sendable (String) -> Void)?, warned: Locked<Set<String>>
  ) {
    self.state = Locked(state)
    self.transaction = transaction
    self.allowDraftDispatch = allowDraftDispatch
    self.onWarning = onWarning
    self.warned = warned
  }

  public func addProvider(_ providers: any Provider...) {
    state.withLock {
      $0.providers.append(contentsOf: providers)
      $0.names.append(contentsOf: Array(repeating: nil, count: providers.count))
    }
  }

  /// Adds a provider under a destination name. An event whose spec lists destinations is sent
  /// only to the providers named in it, so two providers of the same type can be told apart.
  public func addNamedProvider(_ name: String, _ provider: any Provider) {
    state.withLock {
      $0.providers.append(provider)
      $0.names.append(name)
    }
  }

  /// Replaces the client-level context (level 3).
  public func setContext(_ context: AnalyticsContext) {
    state.withLock { $0.context = context }
  }

  /// A copy of this client with `context` bound at the transaction level (level 2). The copy
  /// starts with this client's providers, hooks and context, and changes to either do not
  /// affect the other.
  public func withTransaction(_ context: AnalyticsContext) -> Client {
    Client(
      state: state.withLock { $0 },
      transaction: context,
      allowDraftDispatch: allowDraftDispatch,
      onWarning: onWarning,
      warned: warned
    )
  }

  /// Dispatches a track event. Throws only when a hook cancels the event before dispatch with an
  /// error, such as validation. A hook that drops it by throwing a `DropError` (sampling, for
  /// one) is not an error: the call returns normally. Per-provider failures and drops are in
  /// `trackDetailed`.
  public func track(_ event: Event, options: TrackOptions? = nil) async throws {
    _ = try await trackDetailed(event, options: options)
  }

  /// Dispatches a track event and returns every provider's outcome, or, when a hook dropped the
  /// event, a result with `dropped` and `dropReason` set.
  @discardableResult
  public func trackDetailed(_ event: Event, options: TrackOptions? = nil) async throws
    -> DispatchResult
  {
    try await dispatch(.track, event.name, event.status, event.properties, options) {
      p, base, env in
      try await p.track(
        TrackMessage(
          messageId: base.messageId,
          timestamp: base.timestamp,
          eventName: env.eventName,
          properties: env.properties,
          userId: env.context.userId,
          anonymousId: env.context.anonymousId,
          context: MessageContext(attributes: env.context.attributes)
        ))
    }
  }

  @discardableResult
  public func identify(
    userId: String,
    traits: [String: Any?] = [:],
    options: TrackOptions? = nil
  ) async throws -> DispatchResult {
    try await dispatch(
      .identify, "$identify", options?.status ?? .active, traits, options, identity: userId
    ) {
      p, base, env in
      try await p.identify(
        IdentifyMessage(
          messageId: base.messageId,
          timestamp: base.timestamp,
          userId: env.context.userId.isEmpty ? userId : env.context.userId,
          anonymousId: env.context.anonymousId,
          traits: env.properties,
          context: MessageContext(attributes: env.context.attributes)
        ))
    }
  }

  @discardableResult
  public func group(
    groupId: String,
    traits: [String: Any?] = [:],
    options: TrackOptions? = nil
  ) async throws -> DispatchResult {
    var props = traits
    props["group_id"] = groupId
    return try await dispatch(.group, "$group", options?.status ?? .active, props, options) {
      p, base, env in
      let resolved = env.properties["group_id"].flatMap { $0 }.map { "\($0)" } ?? groupId
      try await p.group(
        GroupMessage(
          messageId: base.messageId,
          timestamp: base.timestamp,
          userId: env.context.userId,
          anonymousId: env.context.anonymousId,
          groupId: resolved,
          traits: env.properties,
          context: MessageContext(attributes: env.context.attributes)
        ))
    }
  }

  @discardableResult
  public func page(
    name: String,
    properties: [String: Any?] = [:],
    options: TrackOptions? = nil
  ) async throws -> DispatchResult {
    var props = properties
    props["name"] = name
    return try await dispatch(.page, "$page", options?.status ?? .active, props, options) {
      p, base, env in
      let resolved = env.properties["name"].flatMap { $0 }.map { "\($0)" } ?? name
      try await p.page(
        PageMessage(
          messageId: base.messageId,
          timestamp: base.timestamp,
          userId: env.context.userId,
          anonymousId: env.context.anonymousId,
          name: resolved,
          properties: env.properties,
          context: MessageContext(attributes: env.context.attributes)
        ))
    }
  }

  @discardableResult
  public func alias(
    userId: String,
    previousId: String,
    options: TrackOptions? = nil
  ) async throws -> DispatchResult {
    // The payload keeps the explicit `userId`: it is the identity being aliased to, as in Go.
    try await dispatch(.alias, "$alias", options?.status ?? .active, [:], options, identity: userId)
    {
      p, base, env in
      try await p.alias(
        AliasMessage(
          messageId: base.messageId,
          timestamp: base.timestamp,
          userId: userId,
          previousId: previousId,
          context: MessageContext(attributes: env.context.attributes)
        ))
    }
  }

  /// Flushes every provider, then throws the first failure if any provider failed.
  public func flush() async throws {
    try await forEachProvider { try await $0.flush() }
  }

  /// Shuts down every provider, then throws the first failure if any provider failed.
  public func shutdown() async throws {
    try await forEachProvider { try await $0.shutdown() }
  }

  // MARK: - Pipeline

  private struct MessageBase {
    let messageId: String
    let timestamp: Date
  }

  private typealias Send =
    @Sendable (any Provider, MessageBase, EventEnvelope) async throws -> Void

  private func dispatch(
    _ operation: AnalyticsOperation,
    _ eventName: String,
    _ status: EventStatus,
    _ properties: [String: Any?],
    _ options: TrackOptions?,
    identity: String? = nil,
    send: @escaping Send
  ) async throws -> DispatchResult {
    let opts = options ?? TrackOptions()
    // An explicit noop always wins; draft dispatch only lifts the draft gate.
    if opts.noop || (status == .draft && !allowDraftDispatch) {
      return .empty
    }

    let (globalContext, globalHooks) = globalSnapshot()
    let snapshot = state.withLock { $0 }
    let hooks = globalHooks + snapshot.hooks + snapshot.providers.flatMap { $0.hooks }

    // Aliased keys are normalized within each level before merging, so a higher level wins
    // whichever spelling either level used.
    var context = globalContext.normalizingAliases()
    if let tx = AnalyticsContext.transaction { context = .merge(context, tx.normalizingAliases()) }
    if let tx = transaction { context = .merge(context, tx.normalizingAliases()) }
    context = .merge(context, snapshot.context.normalizingAliases())
    if let override = opts.contextOverride {
      context = .merge(context, override.normalizingAliases())
    }
    // identify and alias name a user explicitly. When nothing ambient identifies one, hooks
    // (identity-hash sampling, for one) must see that user rather than an empty id.
    if let identity, context.userId.isEmpty { context.userId = identity }
    if let keep = opts.contextProperties.map(Set.init), !keep.isEmpty {
      context.attributes = context.attributes.filter { keep.contains($0.key) }
    }

    // Copy the properties in, dropping unset optionals, so no hook can reach the caller's dict.
    let present: [String: Any] = properties.compactMapValues { $0 }
    let envelope = EventEnvelope(
      eventName: eventName,
      properties: present.mapValues { Optional($0) },
      context: context
    )
    let hc = HookContext(
      operation: operation,
      eventName: eventName,
      context: context,
      message: envelope
    )
    let scoped = hooks.compactMap(\.contextHook)
    var targets = zip(snapshot.providers, snapshot.names).map {
      (provider: $0.0, name: $0.1 ?? $0.0.metadata.name)
    }
    if let wanted = opts.destinations.map(Set.init), !wanted.isEmpty {
      targets = targets.filter { wanted.contains($0.name) }
      let registered = Set(
        zip(snapshot.providers, snapshot.names).map { $0.1 ?? $0.0.metadata.name })
      warnUnregistered(eventName, wanted.subtracting(registered))
    }
    let overrides = opts.providerOverrides
    let providers = targets.map { target -> (any Provider, ProviderOverride?) in
      (
        target.provider,
        overrides[target.name] ?? overrides[target.provider.metadata.name]
      )
    }
    return try await runHooks(
      from: 0, hooks, scoped, hc, envelope, providers: providers,
      hints: opts.hints, priority: opts.propertyPriority ?? .eventWins, send: send)
  }

  /// Warns, once per name for the client, about each destination that no provider is registered
  /// under: the event isn't sent there.
  private func warnUnregistered(_ eventName: String, _ names: Set<String>) {
    for name in names.sorted() {
      let first = warned.withLock { $0.insert(name).inserted }
      guard first else { continue }
      let message =
        "event-spec: no provider is registered under destination \"\(name)\"; events sent there "
        + "are dropped (event \"\(eventName)\")"
      if let onWarning {
        onWarning(message)
      } else {
        FileHandle.standardError.write(Data((message + "\n").utf8))
      }
    }
  }

  // Runs the `before` of hooks[index...] in order. At a `ContextHook`, the rest of the call runs
  // inside its `withCall`. `complete` runs for hooks[..<n], the hooks whose `before` has run.
  // A `before` that throws a `DropError` drops the call: the result says so instead of a throw.
  private func runHooks(
    from index: Int,
    _ hooks: [any Hook],
    _ scoped: [any ContextHook],
    _ hc: HookContext,
    _ envelope: EventEnvelope,
    providers: [(any Provider, ProviderOverride?)],
    hints: HookHints,
    priority: PropertyPriority,
    send: @escaping Send
  ) async throws -> DispatchResult {
    var hc = hc
    var envelope = envelope
    for i in index..<hooks.count {
      let hook = hooks[i]
      do {
        if let replacement = try await hook.before(hc, hints: hints) {
          envelope = replacement
          hc.eventName = replacement.eventName
          hc.context = replacement.context
          hc.message = replacement
        }
      } catch {
        for hook in hooks[...i].reversed() { hook.complete(hc, error: error) }
        if let drop = error as? any DropError {
          return DispatchResult(success: [], failed: [], dropped: true, dropReason: drop.reason)
        }
        throw error
      }
      if let hook = hook.contextHook {
        let next = hc
        let nextEnvelope = envelope
        return try await hook.withCall(next) {
          try await runHooks(
            from: i + 1, hooks, scoped, next, nextEnvelope, providers: providers, hints: hints,
            priority: priority, send: send)
        }
      }
    }
    var sent = envelope
    sent.properties = priority.resolve(envelope.properties, envelope.context.attributes)
    let result = await dispatchProviders(
      providers, hooks, scoped, hc, sent, hints: hints, send: send)
    for hook in hooks.reversed() { hook.complete(hc, error: nil) }
    return result
  }

  private func dispatchProviders(
    _ providers: [(any Provider, ProviderOverride?)],
    _ hooks: [any Hook],
    _ scoped: [any ContextHook],
    _ finalHC: HookContext,
    _ finalEnvelope: EventEnvelope,
    hints: HookHints,
    send: @escaping Send
  ) async -> DispatchResult {
    if providers.isEmpty { return .empty }
    let results = await withTaskGroup(of: (Int, ProviderResult).self) { group in
      for (index, (provider, override)) in providers.enumerated() {
        let envelope =
          override?.apply(to: finalEnvelope, operation: finalHC.operation) ?? finalEnvelope
        group.addTask {
          let name = provider.metadata.name
          var providerHC = finalHC
          providerHC.provider = name
          let call: () async throws -> ProviderResult = {
            let base = MessageBase(messageId: UUID().uuidString.lowercased(), timestamp: Date())
            let start = Date()
            var callError: (any Error)?
            do {
              try await send(provider, base, envelope)
            } catch {
              callError = error
            }
            let latency = Date().timeIntervalSince(start)

            let result = HookResult(delivered: callError == nil, error: callError)
            for hook in hooks.reversed() {
              if let callError {
                hook.error(providerHC, error: callError, hints: hints)
              } else {
                try? await hook.after(providerHC, result: result, hints: hints)
              }
            }
            for hook in hooks.reversed() {
              hook.finally(providerHC, result: result, hints: hints)
            }
            return ProviderResult(
              providerName: name,
              state: callError == nil ? .delivered : .failed,
              error: callError,
              latency: latency
            )
          }
          // The first hook's withProvider is the outermost. A withProvider that throws instead
          // of returning the call's result counts as that provider failing.
          let wrapped = scoped.reversed().reduce(call) { inner, hook in
            { try await hook.withProvider(providerHC, inner) }
          }
          do {
            return (index, try await wrapped())
          } catch {
            return (
              index,
              ProviderResult(providerName: name, state: .failed, error: error, latency: 0)
            )
          }
        }
      }
      var collected: [(Int, ProviderResult)] = []
      for await item in group { collected.append(item) }
      return collected.sorted { $0.0 < $1.0 }.map { $0.1 }
    }

    return DispatchResult(
      success: results.filter { $0.error == nil },
      failed: results.filter { $0.error != nil }
    )
  }

  private func forEachProvider(_ body: @escaping @Sendable (any Provider) async throws -> Void)
    async throws
  {
    let providers = state.withLock { $0.providers }
    let errors = await withTaskGroup(of: (any Error)?.self) { group in
      for provider in providers {
        group.addTask {
          do {
            try await body(provider)
            return nil
          } catch {
            return error
          }
        }
      }
      var errors: [any Error] = []
      for await case let error? in group { errors.append(error) }
      return errors
    }
    if let first = errors.first { throw first }
  }
}

/// A value guarded by a lock, for state shared across tasks.
final class Locked<Value>: @unchecked Sendable {
  private let lock = NSLock()
  private var value: Value

  init(_ value: Value) {
    self.value = value
  }

  func withLock<R>(_ body: (inout Value) throws -> R) rethrows -> R {
    lock.lock()
    defer { lock.unlock() }
    return try body(&value)
  }
}
