import EventSpecAnalytics
import Foundation

/// Puts the events that can't be sent into a store, and sends them later. The provider only has
/// one when it was given a store.
actor UnsentEvents: StoredEventSender {
  /// How many seconds stored events wait at most for the next try, if nothing says that the
  /// network is back.
  private static let maxWait: Double = 300

  private let store: any EventStore
  private let retryInterval: Double
  /// Takes what waits in the provider's queue.
  private let drain: @Sendable () async -> [StoredEvent]
  /// Sends events in as many requests as they need, and tells `starts`, `settled` and `unsent`.
  private let send: @Sendable (UnsentEvents, [StoredEvent]) async throws -> Void

  /// Events on their way, by their ID. One that is taken out of here isn't stored if it fails.
  private var inFlight: [String: StoredEvent] = [:]
  /// The last request found no network, or no working server.
  private var failing = false
  private var closed = false
  private var wait: Double
  private var retry: Task<Void, Never>?
  private var sending: Task<(any Error)?, Never>?

  init(
    store: any EventStore, retryInterval: Double,
    drain: @escaping @Sendable () async -> [StoredEvent],
    send: @escaping @Sendable (UnsentEvents, [StoredEvent]) async throws -> Void
  ) {
    self.store = store
    self.retryInterval = retryInterval
    self.wait = retryInterval
    self.drain = drain
    self.send = send
  }

  func starts(_ events: [StoredEvent]) {
    for event in events { inFlight[event.id] = event }
  }

  /// Called with events that arrived, or that the server doesn't want.
  func settled(_ events: [StoredEvent]) async {
    for event in events { inFlight[event.id] = nil }
    failing = false
    wait = retryInterval
    await store.remove(events)
    // The network works, so what is stored can go as well.
    if !closed, sending == nil { Task { await sendStored() } }
  }

  /// Called with events that can be sent later.
  func unsent(_ events: [StoredEvent], noNetwork: Bool = true) async {
    if noNetwork { failing = true }
    let keep = events.filter { inFlight.removeValue(forKey: $0.id) != nil }
    guard !keep.isEmpty else { return }
    await store.add(keep)
    retryLater()
  }

  /// Sends the stored events, each at most once, until there is no network, and returns the first
  /// error instead of throwing it. Only one runs at a time: another call returns at once, or waits
  /// for its turn if it is asked to.
  @discardableResult
  func sendStored(waiting: Bool = false) async -> (any Error)? {
    while let running = sending {
      guard waiting else { return nil }
      _ = await running.value
    }
    // In a task of its own, so that cancelling the caller doesn't stop it.
    let task = Task { await sendAll() }
    sending = task
    return await task.value
  }

  private func sendAll() async -> (any Error)? {
    defer { sending = nil }
    var firstError: (any Error)?
    var tried: Set<String> = []
    while true {
      // Looked up before and after, as a request can end meanwhile, and its events are gone then.
      let before = inFlight
      let events = await store.list().filter {
        !tried.contains($0.id) && before[$0.id] == nil && inFlight[$0.id] == nil
      }.prefix(BatchSender.maxEvents)
      if events.isEmpty { break }
      tried.formUnion(events.map(\.id))
      do {
        try await send(self, Array(events))
      } catch {
        firstError = firstError ?? error
        if failing { break }
      }
    }
    if await !store.list().isEmpty { retryLater() }
    return firstError
  }

  /// Sends the stored events after a while, which gets longer with each time.
  private func retryLater() {
    guard !closed, retry == nil else { return }
    let seconds = wait
    wait = min(wait * 2, Self.maxWait)
    retry = Task { [weak self] in
      do { try await Task.sleep(nanoseconds: UInt64(seconds * 1_000_000_000)) } catch { return }
      await self?.retryNow()
    }
  }

  private func retryNow() async {
    // Cancelled just before it got here.
    guard !Task.isCancelled else { return }
    retry = nil
    await sendStored()
  }

  private func stopRetrying() {
    retry?.cancel()
    retry = nil
  }

  func close() {
    closed = true
    stopRetrying()
  }

  func save() async {
    guard !closed else { return }
    let waiting = await drain()
    // The app can end before a request that is on its way does.
    let events = inFlight.values + waiting
    guard !events.isEmpty else { return }
    await store.add(Array(events))
    if !waiting.isEmpty { retryLater() }
  }

  func resume() async {
    guard !closed else { return }
    stopRetrying()
    wait = retryInterval
    await sendStored()
  }

  func discard() async {
    inFlight = [:]
    stopRetrying()
    _ = await drain()
  }
}
