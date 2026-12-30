// Not on Linux, where this package runs on servers. One process works there for many people, who
// must not share an ID.
#if canImport(Darwin)
  import EventSpecAnalytics
  import Foundation
  import Network

  #if os(macOS)
    import AppKit
  #elseif os(watchOS)
    import WatchKit
  #elseif canImport(UIKit)
    import UIKit
  #endif

  /// Gives events in an app an anonymous ID and a session ID, and keeps the events that can't be
  /// sent.
  ///
  /// Nothing is stored, and no ID is made, before `enable()`. In the EU, storing an ID on someone's
  /// device usually needs their consent.
  ///
  /// Make one when the app starts, and keep it as long as the app runs:
  ///
  /// ```swift
  /// let device = AppleDevice()
  /// let provider = try EventSpecProvider(config: EventSpecConfig(
  ///   baseURL: baseURL, apiKey: apiKey, source: "ios-app", eventStore: device.eventStore()))
  /// let client = Client(providers: [provider], hooks: [device.hook])
  ///
  /// device.enable()  // when the person agrees, and on each later start while they do
  /// ```
  ///
  /// It is for apps. Don't use it in a server, also not in one that you run on a Mac.
  public final class AppleDevice: Sendable {
    private let identity: Identity
    private let stores: Stores
    private let monitor = NWPathMonitor()

    /// - Parameters:
    ///   - sessionTimeout: Seconds without an event until the next one starts a new session.
    ///   - maxStoredEvents: How many unsent events are kept at most. The oldest are dropped.
    ///   - maxStoredAge: How many seconds an unsent event is kept.
    public convenience init(
      sessionTimeout: Double = 30 * 60, maxStoredEvents: Int = 1000,
      maxStoredAge: Double = 7 * 24 * 60 * 60
    ) {
      self.init(
        defaults: .standard, directory: Self.directory, sessionTimeout: sessionTimeout,
        maxStoredEvents: maxStoredEvents, maxStoredAge: maxStoredAge)
    }

    init(
      defaults: UserDefaults, directory: URL?, sessionTimeout: Double, maxStoredEvents: Int,
      maxStoredAge: Double
    ) {
      let identity = Identity(defaults: defaults, sessionTimeout: sessionTimeout)
      let stores = Stores(
        directory: directory, maxEvents: maxStoredEvents, maxAge: maxStoredAge,
        isEnabled: { identity.isEnabled })
      self.identity = identity
      self.stores = stores
      Self.watch(stores)
      monitor.pathUpdateHandler = { path in
        if path.status == .satisfied { Task { await stores.resume() } }
      }
      monitor.start(queue: DispatchQueue(label: "io.event-spec.network"))
    }

    /// Adds the IDs to the context of every event, as `anonymousId` and as the attribute
    /// `session_id`. One that the app sets itself is kept. Put it before other hooks, such as the
    /// validation hook, for them to see the IDs.
    public var hook: any Hook { identity }

    /// The anonymous ID, which is made on first use, or `nil` if storing isn't enabled.
    public var anonymousId: String? { identity.anonymousId }

    /// The current session's ID, or `nil` if there is none or storing isn't enabled.
    public var sessionId: String? { identity.sessionId }

    /// Keeps the events that a provider can't send. Pass it to the `EventSpecConfig`. If you have
    /// more than one provider, give each a store with a name of its own.
    ///
    /// Before `enable()`, events are only kept in memory.
    public func eventStore(_ name: String = "default") -> any EventStore { stores.named(name) }

    /// Allows storing. Events get their IDs from now on, and the ones left from an earlier run are
    /// sent. Call it on each start of the app, as it isn't remembered.
    public func enable() {
      guard identity.enable() else { return }
      let stores = stores
      Task { await stores.start() }
    }

    /// Deletes everything that is stored, and stops storing. Events that wait to be sent are
    /// deleted as well: to send them, call the client's `flush()` first.
    public func disable() {
      let wasEnabled = identity.disable()
      stores.forbid()
      // An app can call this on each start of someone who said no, so events that wait without ever
      // having had an ID are kept.
      guard wasEnabled else { return }
      let stores = stores
      Task { await stores.discard() }
    }

    /// Forgets the anonymous ID and the session, so that the next event gets new ones. Call it when
    /// someone signs out. Events that wait to be sent keep the IDs they have.
    public func reset() { identity.reset() }

    // MARK: - The system

    /// Apps on a Mac can share this folder, so it has the app's ID in it. Apple TVs only have
    /// caches.
    private static var directory: URL? {
      #if os(tvOS)
        let place = FileManager.SearchPathDirectory.cachesDirectory
      #else
        let place = FileManager.SearchPathDirectory.applicationSupportDirectory
      #endif
      return FileManager.default.urls(for: place, in: .userDomainMask).first?
        .appendingPathComponent(
          Bundle.main.bundleIdentifier ?? ProcessInfo.processInfo.processName, isDirectory: true
        )
        .appendingPathComponent("event-spec", isDirectory: true)
    }

    private static func watch(_ stores: Stores) {
      #if os(macOS)
        on(NSApplication.didResignActiveNotification) { leave(stores) }
        on(NSApplication.didBecomeActiveNotification) { Task { await stores.resume() } }
        on(NSApplication.willTerminateNotification) {
          // The process ends right after this, so there is only time to store.
          let saved = DispatchSemaphore(value: 0)
          Task {
            await stores.save()
            saved.signal()
          }
          _ = saved.wait(timeout: .now() + 1)
        }
      #elseif os(watchOS)
        if #available(watchOS 7.0, *) {
          on(WKExtension.applicationDidEnterBackgroundNotification) { leave(stores) }
          on(WKExtension.applicationWillEnterForegroundNotification) {
            Task { await stores.resume() }
          }
        }
      #elseif canImport(UIKit)
        on(UIApplication.didEnterBackgroundNotification) { leave(stores) }
        on(UIApplication.willEnterForegroundNotification) { Task { await stores.resume() } }
      #endif
    }

    private static func on(_ name: Notification.Name, _ run: @escaping @Sendable () -> Void) {
      NotificationCenter.default.addObserver(forName: name, object: nil, queue: nil) { _ in run() }
    }

    /// Stores what waits before it tries to send it: the system can end the app at any moment.
    private static func leave(_ stores: Stores) {
      let done = DispatchSemaphore(value: 0)
      Task {
        await stores.save()
        await stores.resume()
        done.signal()
      }
      #if !os(macOS)
        // Asks the system to let the app run until this returns. It is called again, with true, when
        // the time is over.
        ProcessInfo.processInfo.performExpiringActivity(withReason: "Sending analytics events") {
          expired in
          if expired { done.signal() } else { done.wait() }
        }
      #endif
    }
  }
#endif
