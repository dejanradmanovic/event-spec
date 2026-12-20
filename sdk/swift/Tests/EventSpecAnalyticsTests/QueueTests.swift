import Testing

@testable import EventSpecAnalytics

struct QueueTests {
  private func makeQueue(
    _ options: QueueOptions
  ) -> (EventQueue<Int>, Box<[[Int]]>) {
    let batches = Box<[[Int]]>([])
    let queue = EventQueue<Int>(options: options) { batch in batches.update { $0.append(batch) } }
    return (queue, batches)
  }

  @Test func fullBatchFlushesImmediately() async throws {
    let (queue, batches) = makeQueue(QueueOptions(batchSize: 3, flushInterval: 0))
    for i in 1...4 { try await queue.enqueue(i) }

    #expect(batches.current == [[1, 2, 3]])
    #expect(await queue.count == 1)
  }

  @Test func flushDrainsInBatches() async throws {
    let (queue, batches) = makeQueue(QueueOptions(batchSize: 10, flushInterval: 0))
    let (small, smallBatches) = makeQueue(
      QueueOptions(maxSize: 100, batchSize: 2, flushInterval: 0))
    for i in 1...3 { try await queue.enqueue(i) }
    try await queue.flush()
    #expect(batches.current == [[1, 2, 3]])

    for i in 1...5 { try await small.enqueue(i) }
    try await small.flush()
    #expect(smallBatches.current == [[1, 2], [3, 4], [5]])
  }

  @Test func dropOldestEvictsTheOldestItem() async throws {
    let (queue, batches) = makeQueue(
      QueueOptions(maxSize: 3, batchSize: 100, flushInterval: 0, overflowPolicy: .dropOldest))
    for i in 1...5 { try await queue.enqueue(i) }
    try await queue.flush()

    #expect(batches.current == [[3, 4, 5]])
  }

  @Test func dropNewestDiscardsTheIncomingItem() async throws {
    let (queue, batches) = makeQueue(
      QueueOptions(maxSize: 3, batchSize: 100, flushInterval: 0, overflowPolicy: .dropNewest))
    for i in 1...5 { try await queue.enqueue(i) }
    try await queue.flush()

    #expect(batches.current == [[1, 2, 3]])
  }

  @Test func shutdownFlushesAndRejectsFurtherItems() async throws {
    let (queue, batches) = makeQueue(QueueOptions(batchSize: 100, flushInterval: 0))
    try await queue.enqueue(1)
    try await queue.shutdown()

    #expect(batches.current == [[1]])
    await #expect(throws: QueueError.closed) { try await queue.enqueue(2) }
  }

  @Test func timerFlushesPeriodically() async throws {
    let (queue, batches) = makeQueue(QueueOptions(batchSize: 100, flushInterval: 0.05))
    try await queue.enqueue(1)

    for _ in 0..<100 where batches.current.isEmpty {
      try await Task.sleep(nanoseconds: 20_000_000)
    }
    #expect(batches.current == [[1]])
    try await queue.shutdown()
  }

  @Test func failedFlushPropagatesAndIsNotRequeued() async throws {
    let queue = EventQueue<Int>(options: QueueOptions(batchSize: 100, flushInterval: 0)) { _ in
      throw Boom()
    }
    try await queue.enqueue(1)

    await #expect(throws: Boom.self) { try await queue.flush() }
    #expect(await queue.count == 0)
  }

  @Test func invalidSizesFallBackToDefaults() {
    let options = QueueOptions(maxSize: 0, batchSize: -1)
    #expect(options.maxSize == 10_000)
    #expect(options.batchSize == 100)
  }

  @Test func sizesMutatedAfterInitAreNormalizedByTheQueue() async throws {
    var options = QueueOptions(flushInterval: 0)
    options.batchSize = 0
    options.maxSize = -5
    let (queue, batches) = makeQueue(options)

    for i in 1...3 { try await queue.enqueue(i) }
    try await queue.flush()

    #expect(batches.current == [[1, 2, 3]])
  }

  @Test func nonFiniteOrHugeIntervalsDisableTheTimerInsteadOfTrapping() async throws {
    for interval in [Double.infinity, .nan, 1e300] {
      let (queue, batches) = makeQueue(QueueOptions(batchSize: 100, flushInterval: interval))
      try await queue.enqueue(1)
      #expect(batches.current.isEmpty)
      try await queue.shutdown()
      #expect(batches.current == [[1]])
    }
  }

  @Test func shutdownWaitsForADeliveryTheTimerAlreadyStarted() async throws {
    let started = Box(false)
    let finished = Box(false)
    let queue = EventQueue<Int>(options: QueueOptions(batchSize: 100, flushInterval: 0.01)) {
      _ in
      started.update { $0 = true }
      try await Task.sleep(nanoseconds: 200_000_000)
      finished.update { $0 = true }
    }
    try await queue.enqueue(1)
    for _ in 0..<200 where !started.current {
      try await Task.sleep(nanoseconds: 5_000_000)
    }
    #expect(started.current)

    try await queue.shutdown()

    #expect(finished.current)
  }
}
