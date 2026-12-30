import EventSpecAnalytics
import Foundation

/// Has the anonymous ID and the session, in `UserDefaults`, and adds them to events.
final class Identity: Hook, @unchecked Sendable {
  static let anonymousIdKey = "event-spec.anonymous-id"
  static let sessionKey = "event-spec.session"

  private let lock = NSLock()
  private let defaults: UserDefaults
  private let sessionTimeout: Double
  private let now: @Sendable () -> Double
  private var enabled = false

  init(
    defaults: UserDefaults, sessionTimeout: Double,
    now: @escaping @Sendable () -> Double = { Date().timeIntervalSince1970 }
  ) {
    self.defaults = defaults
    self.sessionTimeout = sessionTimeout
    self.now = now
  }

  var isEnabled: Bool { locked { enabled } }

  /// Returns false if it was enabled already.
  func enable() -> Bool {
    locked {
      defer { enabled = true }
      return !enabled
    }
  }

  /// Returns whether it was enabled.
  func disable() -> Bool {
    locked {
      defer { enabled = false }
      forget()
      return enabled
    }
  }

  func reset() {
    locked { if enabled { forget() } }
  }

  var anonymousId: String? {
    locked { enabled ? currentAnonymousId() : nil }
  }

  var sessionId: String? {
    locked { enabled ? currentSession() : nil }
  }

  func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
    identified(hc.message)
  }

  /// The event with the IDs that the app didn't set itself, or `nil` when storing isn't enabled.
  private func identified(_ event: EventEnvelope) -> EventEnvelope? {
    locked {
      guard enabled else { return nil }
      let session = currentSession() ?? UUID().uuidString.lowercased()
      defaults.set("\(now()) \(session)", forKey: Self.sessionKey)
      var event = event
      if event.context.anonymousId.isEmpty { event.context.anonymousId = currentAnonymousId() }
      if !event.context.attributes.keys.contains("session_id") {
        event.context.attributes["session_id"] = session
      }
      return event
    }
  }

  private func currentAnonymousId() -> String {
    if let id = defaults.string(forKey: Self.anonymousIdKey), !id.isEmpty { return id }
    let id = UUID().uuidString.lowercased()
    defaults.set(id, forKey: Self.anonymousIdKey)
    return id
  }

  private func currentSession() -> String? {
    let parts = (defaults.string(forKey: Self.sessionKey) ?? "").split(separator: " ")
    guard parts.count == 2, let last = Double(parts[0]), now() - last < sessionTimeout else {
      return nil
    }
    return String(parts[1])
  }

  private func forget() {
    defaults.removeObject(forKey: Self.anonymousIdKey)
    defaults.removeObject(forKey: Self.sessionKey)
  }

  private func locked<T>(_ body: () -> T) -> T {
    lock.lock()
    defer { lock.unlock() }
    return body()
  }
}
