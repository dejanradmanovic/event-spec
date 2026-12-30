import EventSpecAnalytics
import Foundation

/// Keeps events in memory and, while that's allowed, in a file. A file that can't be written or
/// read never breaks anything: the events are then only in memory.
final class FileEventStore: EventStore, @unchecked Sendable {
  /// The queue takes about 1 MB of storage at most.
  private static let maxBytes = 1_000_000

  /// `nil` when the system has no place for it.
  private let file: URL?
  private let maxEvents: Int
  private let maxAge: Double
  private let now: @Sendable () -> Double
  private let onConnect: @Sendable (any StoredEventSender) -> Void
  private let lock = NSLock()
  private var events: [String: StoredEvent] = [:]
  private var connected: [any StoredEventSender] = []
  private var allowed = false

  init(
    file: URL?, maxEvents: Int, maxAge: Double,
    now: @escaping @Sendable () -> Double = { Date().timeIntervalSince1970 },
    onConnect: @escaping @Sendable (any StoredEventSender) -> Void = { _ in }
  ) {
    self.file = file
    self.maxEvents = maxEvents
    self.maxAge = maxAge
    self.now = now
    self.onConnect = onConnect
  }

  var senders: [any StoredEventSender] { locked { connected } }

  func connect(_ sender: any StoredEventSender) {
    locked { connected.append(sender) }
    onConnect(sender)
  }

  /// Reads what an earlier run left, and lets the queue use the file.
  func allow(ifStill enabled: () -> Bool) {
    change {
      guard !allowed, enabled() else { return false }
      allowed = true
      events.merge(read().map { ($0.id, $0) }) { mine, _ in mine }
      return true
    }
  }

  /// Deletes the file and what is in memory. It doesn't return before that is done.
  func forbid() {
    locked {
      if allowed { events = [:] }
      allowed = false
      if let file { try? FileManager.default.removeItem(at: file) }
    }
  }

  func add(_ events: [StoredEvent]) async {
    change {
      self.events.merge(events.map { ($0.id, $0) }) { mine, _ in mine }
      return true
    }
  }

  func remove(_ events: [StoredEvent]) async {
    change {
      let before = self.events.count
      for event in events { self.events[event.id] = nil }
      return self.events.count != before
    }
  }

  func list() async -> [StoredEvent] {
    change { false }
    return locked { events.values.sorted { $0.time < $1.time } }
  }

  /// Runs `body`, which returns whether it changed something, and saves the result.
  private func change(_ body: () -> Bool) {
    locked {
      let changed = body()
      if trim() || changed, allowed { write() }
    }
  }

  /// Drops events that are too old, and the oldest ones when there are too many.
  private func trim() -> Bool {
    let oldest = now() - maxAge
    var count = 0
    var bytes = 0
    for event in events.values.sorted(by: { $0.time > $1.time }) {
      count += 1
      bytes += event.json.utf8.count
      if count > maxEvents || bytes > Self.maxBytes || event.time < oldest {
        events[event.id] = nil
      }
    }
    return events.count != count
  }

  private func read() -> [StoredEvent] {
    guard let file, let data = try? Data(contentsOf: file) else { return [] }
    return (try? JSONDecoder().decode([StoredEvent].self, from: data)) ?? []
  }

  private func write() {
    guard var file else { return }
    let manager = FileManager.default
    if events.isEmpty {
      try? manager.removeItem(at: file)
      return
    }
    try? manager.createDirectory(
      at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
    guard let data = try? JSONEncoder().encode(Array(events.values)),
      (try? data.write(to: file, options: .atomic)) != nil
    else { return }
    // Another phone that gets the backup would send the same events again.
    var values = URLResourceValues()
    values.isExcludedFromBackup = true
    try? file.setResourceValues(values)
  }

  private func locked<T>(_ body: () -> T) -> T {
    lock.lock()
    defer { lock.unlock() }
    return body()
  }
}
