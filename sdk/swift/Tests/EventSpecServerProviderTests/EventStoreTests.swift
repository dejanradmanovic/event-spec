import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecServerProvider

private final class MemoryStore: EventStore, @unchecked Sendable {
  private let lock = NSLock()
  private var events: [String: StoredEvent] = [:]
  private(set) var sender: (any StoredEventSender)!

  func connect(_ sender: any StoredEventSender) { self.sender = sender }

  func add(_ events: [StoredEvent]) async {
    lock.withLock { self.events.merge(events.map { ($0.id, $0) }) { mine, _ in mine } }
  }

  func remove(_ events: [StoredEvent]) async {
    lock.withLock { for event in events { self.events[event.id] = nil } }
  }

  func list() async -> [StoredEvent] {
    lock.withLock { events.values.sorted { $0.time < $1.time } }
  }

  var ids: [String] { lock.withLock { events.values.sorted { $0.time < $1.time }.map(\.id) } }
}

/// Answers with a status that depends on the batch's message IDs, and can hold requests back.
private final class Server: HTTPTransport, @unchecked Sendable {
  private let lock = NSLock()
  private var _arrived: [String] = []
  private var _timestamps: [String] = []
  private var _answer: @Sendable ([String]) -> Int = { _ in 503 }
  private var _requests = 0
  private var held: [CheckedContinuation<Void, Never>]?

  var arrived: [String] { lock.withLock { _arrived } }
  var timestamps: [String] { lock.withLock { _timestamps } }
  var requests: Int { lock.withLock { _requests } }

  func answer(_ answer: @escaping @Sendable ([String]) -> Int) {
    lock.withLock { _answer = answer }
  }

  func hold() { lock.withLock { held = [] } }

  func release() {
    let waiting = lock.withLock {
      defer { held = nil }
      return held ?? []
    }
    for one in waiting { one.resume() }
  }

  func send(_ request: HTTPRequest) async throws -> HTTPResponse {
    guard request.url.path == "/v1/batch" else { return HTTPResponse(statusCode: 202) }
    lock.withLock { _requests += 1 }
    await withCheckedContinuation { continuation in
      let wait = lock.withLock {
        held?.append(continuation)
        return held != nil
      }
      if !wait { continuation.resume() }
    }
    let body = try JSONSerialization.jsonObject(with: request.body) as! [String: Any]
    let events = body["events"] as! [[String: Any]]
    let ids = events.map { $0["message_id"] as! String }
    return lock.withLock {
      let status = _answer(ids)
      if status == 202 {
        _arrived += ids
        _timestamps += events.map { $0["timestamp"] as! String }
      }
      return HTTPResponse(statusCode: status)
    }
  }
}

@Suite(.timeLimit(.minutes(1)))
struct EventStoreTests {
  private let store = MemoryStore()
  private let server = Server()

  private func provider(flushInterval: Double = 60, batchSize: Int = 100) throws
    -> EventSpecProvider
  {
    let pc = ProviderConfig(
      batchSize: batchSize, flushInterval: flushInterval, retry: RetryConfig(maxRetries: 0),
      rateLimit: RateLimitConfig(requestsPerSecond: 0))
    return try EventSpecProvider(
      config: EventSpecConfig(
        baseURL: "https://events.test", apiKey: "k", source: "s", providerConfig: pc,
        eventStore: store),
      transport: server)
  }

  private func track(_ provider: EventSpecProvider, _ ids: String...) async throws {
    for id in ids {
      try await provider.track(
        TrackMessage(messageId: id, timestamp: Date(timeIntervalSince1970: 0), eventName: "E"))
    }
  }

  private func eventually(_ condition: () -> Bool) async throws {
    while !condition() { try await Task.sleep(nanoseconds: 2_000_000) }
  }

  @Test func eventsThatCantBeSentAreKeptAndSentOnceLater() async throws {
    let p = try provider()
    try await track(p, "1", "2")
    await #expect(throws: EventSpecError.unexpectedStatus(503)) { try await p.flush() }
    #expect(store.ids == ["1", "2"])
    server.answer { _ in 202 }
    await store.sender.resume()
    await store.sender.resume()
    #expect(server.arrived == ["1", "2"])
    #expect(server.timestamps == ["1970-01-01T00:00:00Z", "1970-01-01T00:00:00Z"])
    #expect(store.ids.isEmpty)
  }

  @Test func theyAreTriedAgainByThemselves() async throws {
    let p = try provider(flushInterval: 0.02)
    try await track(p, "1")
    try await eventually { !store.ids.isEmpty }
    server.answer { _ in 202 }
    try await eventually { server.arrived == ["1"] && store.ids.isEmpty }
    try await p.shutdown()
  }

  @Test func anEventThatArrivesTakesThemAlong() async throws {
    let p = try provider()
    try await track(p, "1")
    try? await p.flush()
    server.answer { _ in 202 }
    try await track(p, "2")
    try await p.flush()
    #expect(server.arrived.sorted() == ["1", "2"])
  }

  @Test func whatTheServerRefusesIsNotKept() async throws {
    let p = try provider()
    server.answer { $0.contains("bad") ? 400 : 503 }
    try await track(p, "1", "bad", "2", "3")
    try? await p.flush()
    #expect(store.ids == ["1", "2", "3"])
    server.answer { $0.contains("2") ? 400 : 202 }
    try? await p.flush()
    try await eventually { store.ids.isEmpty }
    #expect(server.arrived == ["1", "3"])
  }

  @Test func saveKeepsWhatWaitsAndARequestOnItsWay() async throws {
    let p = try provider()
    server.answer { _ in 202 }
    server.hold()
    try await track(p, "1")
    let flush = Task { try await p.flush() }
    try await eventually { server.requests == 1 }
    try await track(p, "2")
    await store.sender.save()
    #expect(store.ids == ["1", "2"])
    let sender = store.sender!
    let resume = Task { await sender.resume() }
    try await eventually { server.requests == 2 }
    server.release()
    try await flush.value
    await resume.value
    try await eventually { store.ids.isEmpty }
    #expect(server.arrived.sorted() == ["1", "2"])
  }

  @Test func aCancelledCallDoesNotLoseItsBatch() async throws {
    let p = try provider(batchSize: 2)
    server.hold()
    try await track(p, "1")
    let call = Task { try await track(p, "2") }
    try await eventually { server.requests == 1 }
    call.cancel()
    server.release()
    _ = await call.result
    #expect(store.ids == ["1", "2"])
  }

  @Test func discardForgetsARequestThatFailsAfterIt() async throws {
    let p = try provider()
    server.hold()
    try await track(p, "1")
    let flush = Task { try? await p.flush() }
    try await eventually { server.requests == 1 }
    try await track(p, "2")
    await store.sender.discard()
    server.release()
    await flush.value
    #expect(store.ids.isEmpty)
    server.answer { _ in 202 }
    try await p.flush()
    #expect(server.arrived.isEmpty)
  }

  @Test func shutdownLeavesWhatItCantSendInTheStore() async throws {
    let p = try provider(flushInterval: 0.02)
    try await track(p, "1")
    try? await p.shutdown()
    server.answer { _ in 202 }
    await store.sender.resume()
    try await Task.sleep(nanoseconds: 100_000_000)
    #expect(store.ids == ["1"])
    // The next start of the app sends it.
    _ = try provider()
    await store.sender.resume()
    #expect(server.arrived == ["1"])
  }
}
