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

  public init(options: QueueOptions = QueueOptions(), onFlush: @escaping FlushHandler) {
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

  /// Delivers every buffered item, one batch at a time.
  public func flush() async throws {
    while !items.isEmpty {
      try await flushBatch()
    }
  }

  /// Stops the timer, rejects further items, and flushes what remains.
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
    try await onFlush(batch)
  }

  private func startTimerIfNeeded() {
    guard timer == nil, options.flushInterval > 0 else { return }
    let nanoseconds = UInt64(options.flushInterval * 1_000_000_000)
    timer = Task { [weak self] in
      while !Task.isCancelled {
        try? await Task.sleep(nanoseconds: nanoseconds)
        guard !Task.isCancelled, let self else { return }
        try? await self.flush()
      }
    }
  }
}
