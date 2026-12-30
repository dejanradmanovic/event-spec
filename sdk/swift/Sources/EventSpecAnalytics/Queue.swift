/// What `EventQueue` does when an item arrives and the buffer is full.
public enum OverflowPolicy: Sendable {
  /// Evict the oldest buffered item to make room.
  case dropOldest
  /// Discard the incoming item.
  case dropNewest
}

public struct QueueOptions: Sendable {
  public var maxSize: Int
  public var batchSize: Int
  /// Seconds between automatic flushes. Zero or less disables the timer.
  public var flushInterval: Double
  public var overflowPolicy: OverflowPolicy

  public init(
    maxSize: Int = 10_000,
    batchSize: Int = 100,
    flushInterval: Double = 10,
    overflowPolicy: OverflowPolicy = .dropOldest
  ) {
    self.maxSize = maxSize > 0 ? maxSize : 10_000
    self.batchSize = batchSize > 0 ? batchSize : 100
    self.flushInterval = flushInterval
    self.overflowPolicy = overflowPolicy
  }
}

public enum QueueError: Error, Equatable {
  /// `enqueue` was called after `shutdown`.
  case closed
}

/// A per-provider buffer that delivers items to `onFlush` in batches of at most `batchSize`:
/// when a batch fills, on the flush timer, and on `flush` / `shutdown`.
///
/// A batch whose `onFlush` throws is not re-queued; the error propagates to the caller of `flush`
/// (timer flushes discard it). Retrying is the provider's job.
public actor EventQueue<Element: Sendable> {
  public typealias FlushHandler = @Sendable ([Element]) async throws -> Void

  private let options: QueueOptions
  private let onFlush: FlushHandler
  private var items: [Element] = []
  private var timer: Task<Void, Never>?
  private var closed = false
  /// Batches removed from `items` whose `onFlush` has not returned yet.
  private var inFlight = 0
  private var idleWaiters: [CheckedContinuation<Void, Never>] = []

  public init(options: QueueOptions = QueueOptions(), onFlush: @escaping FlushHandler) {
    // QueueOptions' fields are mutable after its init, so normalize again here.
    var options = options
    if options.maxSize <= 0 { options.maxSize = 10_000 }
    if options.batchSize <= 0 { options.batchSize = 100 }
    self.options = options
    self.onFlush = onFlush
  }

  public var count: Int { items.count }

  /// Buffers `item`, applying the overflow policy when full, and flushes a batch once
  /// `batchSize` items are waiting.
  public func enqueue(_ item: Element) async throws {
    if closed { throw QueueError.closed }
    startTimerIfNeeded()
    if items.count >= options.maxSize {
      switch options.overflowPolicy {
      case .dropOldest: items.removeFirst()
      case .dropNewest: return
      }
    }
    items.append(item)
    if items.count >= options.batchSize {
      try await flushBatch()
    }
  }

  /// Delivers every buffered item, one batch at a time, and returns once every delivery
  /// started before or during the call, including one begun by the timer, has finished.
  public func flush() async throws {
    while !items.isEmpty {
      try await flushBatch()
    }
    await waitUntilIdle()
  }

  /// Takes every buffered item out of the queue without delivering it.
  public func drain() -> [Element] {
    defer { items = [] }
    return items
  }

  /// Stops the timer, rejects further items, and flushes what remains. A delivery already in
  /// progress is allowed to finish, and `shutdown` returns only after it has.
  public func shutdown() async throws {
    closed = true
    timer?.cancel()
    timer = nil
    try await flush()
  }

  private func flushBatch() async throws {
    guard !items.isEmpty else { return }
    let batch = Array(items.prefix(options.batchSize))
    items.removeFirst(batch.count)
    inFlight += 1
    defer {
      inFlight -= 1
      if inFlight == 0 {
        let waiters = idleWaiters
        idleWaiters = []
        for waiter in waiters { waiter.resume() }
      }
    }
    try await onFlush(batch)
  }

  private func waitUntilIdle() async {
    guard inFlight > 0 else { return }
    await withCheckedContinuation { idleWaiters.append($0) }
  }

  /// Runs a timer flush in its own task, so cancelling the timer in `shutdown` cannot cancel a
  /// delivery that is already under way.
  private func timerFlush() async {
    let delivery = Task { try? await self.flush() }
    await delivery.value
  }

  private func startTimerIfNeeded() {
    guard timer == nil, options.flushInterval > 0 else { return }
    // Infinite, NaN or out-of-range intervals would trap converting to UInt64; treat them as
    // "never", which is what such an interval means.
    let scaled = options.flushInterval * 1_000_000_000
    guard scaled.isFinite, scaled < Double(UInt64.max) else { return }
    let nanoseconds = UInt64(scaled)
    timer = Task { [weak self] in
      while true {
        do {
          try await Task.sleep(nanoseconds: nanoseconds)
        } catch {
          return
        }
        guard let self else { return }
        await self.timerFlush()
      }
    }
  }
}
