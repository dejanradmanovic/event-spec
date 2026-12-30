import EventSpecAnalytics
import Foundation
import Testing

@testable import EventSpecApple

private final class Clock: @unchecked Sendable {
  var time: Double = 1_000_000_000
}

private let minute: Double = 60

final class StorageTests {
  private let directory = FileManager.default.temporaryDirectory
    .appendingPathComponent("event-spec-\(UUID().uuidString)")
  private let suite = "event-spec-tests-\(UUID().uuidString)"
  private let defaults: UserDefaults
  private let clock = Clock()
  private var file: URL { directory.appendingPathComponent("sub/queue.json") }
  private var fileExists: Bool { FileManager.default.fileExists(atPath: file.path) }

  init() throws {
    defaults = try #require(UserDefaults(suiteName: suite))
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
  }

  deinit {
    defaults.removePersistentDomain(forName: suite)
    try? FileManager.default.removeItem(at: directory)
  }

  private func store(maxEvents: Int = 1000, maxAge: Double = 100 * minute) -> FileEventStore {
    let clock = clock
    return FileEventStore(
      file: file, maxEvents: maxEvents, maxAge: maxAge, now: { clock.time })
  }

  private func event(_ id: String, _ json: String = "{}") -> StoredEvent {
    clock.time += 1
    return StoredEvent(id: id, time: clock.time, json: json)
  }

  private func ids(_ store: FileEventStore) async -> [String] { await store.list().map(\.id) }

  // MARK: - The queue

  @Test func eventsAreKeptInTheFileOnceEach() async throws {
    let store = store()
    let a = event("a", #"{"text":"\n\"ž"}"#)
    await store.add([a])
    #expect(!fileExists)
    store.allow { true }
    #expect(fileExists)
    await store.add([a, event("b")])
    let again = self.store()
    #expect(await ids(again).isEmpty)
    again.allow { true }
    #expect(await ids(again) == ["a", "b"])
    #expect(await again.list().first == a)
    await again.remove(again.list())
    #expect(!fileExists)
  }

  @Test func theOldestAreDroppedWhenThereAreTooMany() async throws {
    let store = store(maxEvents: 2)
    await store.add([event("a"), event("b"), event("c")])
    #expect(await ids(store) == ["b", "c"])
    let large = String(repeating: "x", count: 600_000)
    await store.add([event("d", large), event("e", large)])
    #expect(await ids(store) == ["e"])
  }

  @Test func eventsThatAreTooOldAreDropped() async throws {
    let store = store(maxAge: minute)
    store.allow { true }
    await store.add([event("a")])
    clock.time += 50
    await store.add([event("b")])
    clock.time += 20
    #expect(await ids(store) == ["b"])
    clock.time += minute
    let again = self.store(maxAge: minute)
    again.allow { true }
    #expect(await ids(again).isEmpty)
    #expect(!fileExists)
  }

  @Test func aDamagedFileIsIgnored() async throws {
    try FileManager.default.createDirectory(
      at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
    try Data(#"[{"id":"a","ti"#.utf8).write(to: file)
    let store = store()
    store.allow { true }
    #expect(await ids(store).isEmpty)
    await store.add([event("b")])
    let again = self.store()
    again.allow { true }
    #expect(await ids(again) == ["b"])
  }

  @Test func theFileIsNotUsedAfterForbidOrWhenEnablingWasTooLate() async throws {
    let store = store()
    store.allow { true }
    await store.add([event("a")])
    store.forbid()
    #expect(await ids(store).isEmpty)
    await store.add([event("b")])
    store.allow { false }
    #expect(!fileExists)
    #expect(await ids(store) == ["b"])
  }

  @Test func aFileThatCantBeWrittenBreaksNothing() async throws {
    try Data().write(to: directory.appendingPathComponent("sub"))  // where a folder should be
    let blocked = store()
    let nowhere = FileEventStore(file: nil, maxEvents: 10, maxAge: 1e9)
    for store in [blocked, nowhere] {
      store.allow { true }
      let one = event("a")
      await store.add([one])
      #expect(await ids(store) == ["a"])
      await store.remove([one])
      #expect(await ids(store).isEmpty)
      store.forbid()
    }
  }

  @Test func forbidDeletesTheFilesOfEveryStore() async throws {
    let folder = directory.appendingPathComponent("stores")
    let first = Stores(directory: folder, maxEvents: 10, maxAge: 1e12, isEnabled: { true })
    for name in ["a", "a/b", "../c"] {
      let store = first.named(name)
      #expect(first.named(name) === store)
      await first.start()
      await store.add([event(name)])
    }
    #expect(try FileManager.default.contentsOfDirectory(atPath: folder.path).count == 3)
    #expect(try FileManager.default.contentsOfDirectory(atPath: directory.path) == ["stores"])
    Stores(directory: folder, maxEvents: 10, maxAge: 1e12, isEnabled: { false }).forbid()
    #expect(!FileManager.default.fileExists(atPath: folder.path))
  }

  // MARK: - IDs

  private func identity(timeout: Double = 30 * minute) -> Identity {
    let clock = clock
    return Identity(defaults: defaults, sessionTimeout: timeout, now: { clock.time })
  }

  private func context(
    _ identity: Identity, _ context: AnalyticsContext = AnalyticsContext(userId: "u")
  ) async throws -> AnalyticsContext? {
    let event = EventEnvelope(eventName: "E", context: context)
    let hc = HookContext(operation: .track, eventName: "E", context: context, message: event)
    return try await identity.before(hc, hints: [:])?.context
  }

  private func session(_ identity: Identity) async throws -> String? {
    try await context(identity)?.attributes["session_id"] as? String
  }

  @Test func nothingIsStoredBeforeEnable() async throws {
    let identity = identity()
    identity.reset()
    #expect(try await context(identity) == nil)
    #expect(identity.anonymousId == nil)
    #expect(identity.sessionId == nil)
    #expect(defaults.string(forKey: Identity.anonymousIdKey) == nil)
    #expect(defaults.string(forKey: Identity.sessionKey) == nil)
  }

  @Test func theAnonymousIdStaysOverARestartUntilReset() async throws {
    let first = identity()
    #expect(first.enable())
    #expect(!first.enable())
    let id = try #require(first.anonymousId)
    #expect(UUID(uuidString: id) != nil)
    let second = identity()
    _ = second.enable()
    #expect(try await context(second)?.anonymousId == id)
    let session = second.sessionId
    second.reset()
    #expect(try await context(second)?.anonymousId != id)
    #expect(second.sessionId != session)
    #expect(second.disable())
    #expect(second.anonymousId == nil)
    #expect(defaults.string(forKey: Identity.anonymousIdKey) == nil)
    #expect(defaults.string(forKey: Identity.sessionKey) == nil)
  }

  @Test func theAppsOwnIDsWin() async throws {
    let identity = identity()
    _ = identity.enable()
    let mine = AnalyticsContext(
      anonymousId: "mine", attributes: ["session_id": "s", "locale": "en"])
    let got = try #require(try await context(identity, mine))
    #expect(got.anonymousId == "mine")
    #expect(got.attributes["session_id"] as? String == "s")
    #expect(got.attributes["locale"] as? String == "en")
    #expect(defaults.string(forKey: Identity.anonymousIdKey) == nil)
  }

  @Test func aSessionEndsAfter30MinutesWithoutAnEvent() async throws {
    let first = identity()
    _ = first.enable()
    let session = try await session(first)
    #expect(session != nil)
    clock.time += 29 * minute
    #expect(try await self.session(first) == session)
    clock.time += 29 * minute
    // Also when the app was started again.
    let again = identity()
    _ = again.enable()
    #expect(try await self.session(again) == session)
    clock.time += 30 * minute
    #expect(again.sessionId == nil)
    #expect(try await self.session(again) != session)
  }

  @Test func aDamagedSessionStartsANewOne() async throws {
    let identity = identity()
    _ = identity.enable()
    for bad in ["", " ", "x y", "1 2 3"] {
      defaults.set(bad, forKey: Identity.sessionKey)
      #expect(identity.sessionId == nil)
      #expect(try await session(identity) != nil)
    }
  }
}
