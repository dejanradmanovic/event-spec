/// An event that waits to be sent, as the event-spec server provider sends it.
public struct StoredEvent: Sendable, Equatable, Codable {
  /// The call's message ID.
  public var id: String
  /// When it was queued, in seconds since 1970.
  public var time: Double
  public var json: String

  public init(id: String, time: Double, json: String) {
    self.id = id
    self.time = time
    self.json = json
  }
}

/// Where a provider leaves the events that it couldn't send, to try them again later. It is for
/// apps that run for one person: the `EventSpecApple` library has one. A server, such as a Vapor
/// app, doesn't need it.
public protocol EventStore: Sendable {
  /// Called by the provider that uses the store, so that the store can tell it when to send.
  func connect(_ sender: any StoredEventSender)

  /// Keeps events. One whose ID is there already is kept once.
  func add(_ events: [StoredEvent]) async

  func remove(_ events: [StoredEvent]) async

  /// What is kept, the oldest first.
  func list() async -> [StoredEvent]
}

/// What a provider does for its `EventStore`.
public protocol StoredEventSender: Sendable {
  /// Moves what waits in memory to the store, as the app can be gone any moment.
  func save() async

  /// Sends the kept events now, for example because the network is back.
  func resume() async

  /// Forgets every event that waits.
  func discard() async
}
