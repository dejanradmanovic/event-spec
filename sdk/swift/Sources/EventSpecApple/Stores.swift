import EventSpecAnalytics
import Foundation

/// The stores of an app, by their names, and what is done to all of them.
final class Stores: @unchecked Sendable {
  private let lock = NSLock()
  private let directory: URL?
  private let maxEvents: Int
  private let maxAge: Double
  private let isEnabled: @Sendable () -> Bool
  private var stores: [String: FileEventStore] = [:]

  init(
    directory: URL?, maxEvents: Int, maxAge: Double, isEnabled: @escaping @Sendable () -> Bool
  ) {
    self.directory = directory
    self.maxEvents = maxEvents
    self.maxAge = maxAge
    self.isEnabled = isEnabled
  }

  func named(_ name: String) -> FileEventStore {
    lock.lock()
    defer { lock.unlock() }
    if let store = stores[name] { return store }
    let fileName = name.addingPercentEncoding(withAllowedCharacters: .alphanumerics) ?? "default"
    let store = FileEventStore(
      file: directory?.appendingPathComponent(fileName + ".json"), maxEvents: maxEvents,
      maxAge: maxAge,
      onConnect: { [weak self] _ in Task { await self?.start() } })
    stores[name] = store
    return store
  }

  private var all: [FileEventStore] {
    lock.lock()
    defer { lock.unlock() }
    return Array(stores.values)
  }

  /// Reads what an earlier run left and sends it, if storing is enabled.
  func start() async {
    guard isEnabled() else { return }
    for store in all { store.allow(ifStill: isEnabled) }
    await resume()
  }

  /// Deletes every file, also of stores that this run of the app doesn't use.
  func forbid() {
    for store in all { store.forbid() }
    if let directory { try? FileManager.default.removeItem(at: directory) }
  }

  func save() async { await each { await $0.save() } }
  func resume() async { await each { await $0.resume() } }
  func discard() async { await each { await $0.discard() } }

  /// At the same time, so that a server that doesn't answer doesn't hold up another one.
  private func each(_ run: @escaping @Sendable (any StoredEventSender) async -> Void) async {
    await withTaskGroup(of: Void.self) { group in
      for sender in all.flatMap(\.senders) { group.addTask { await run(sender) } }
    }
  }
}
