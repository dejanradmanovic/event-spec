package io.eventspec.analytics

/**
 * An event that waits to be sent, as the event-spec server provider sends it. [id] is the call's
 * message ID, and [time] is when it was queued, in milliseconds since 1970.
 */
data class StoredEvent(val id: String, val time: Long, val json: String)

/**
 * Where a provider leaves the events that it couldn't send, to try them again later. It is for apps
 * that run for one person: `io.event-spec:kotlin-android` has one. A server, such as a Ktor app,
 * doesn't need it.
 */
interface EventStore {
  /** Called by the provider that uses the store, so that the store can tell it when to send. */
  fun connect(sender: StoredEventSender)

  /** Keeps events. One whose ID is there already is kept once. */
  suspend fun add(events: List<StoredEvent>)

  suspend fun remove(events: List<StoredEvent>)

  /** What is kept, the oldest first. */
  suspend fun list(): List<StoredEvent>
}

/** What a provider does for its [EventStore]. None of these throws. */
interface StoredEventSender {
  /** Moves what waits in memory to the store, as the app can be gone any moment. */
  suspend fun save()

  /** Sends the kept events now, for example because the network is back. */
  suspend fun resume()

  /** Forgets every event that waits. */
  suspend fun discard()
}
