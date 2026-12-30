package io.eventspec.analytics.eventspec

import io.eventspec.analytics.EventStore
import io.eventspec.analytics.StoredEvent
import io.eventspec.analytics.StoredEventSender
import kotlin.math.min
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.withContext

// How long stored events wait at most for the next try, if nothing says that the network is back.
private const val MAX_WAIT_MS = 5 * 60_000L

// UnsentEvents puts the events that can't be sent into a store, and sends them later. The provider
// only has one when it was given a store.
//
// drain takes what waits in the provider's queue. send sends events in as many requests as they
// need, and tells starts, settled and unsent.
internal class UnsentEvents(
    private val store: EventStore,
    private val scope: CoroutineScope,
    private val retryMs: Long,
    private val drain: suspend () -> List<StoredEvent>,
    private val send: suspend (List<StoredEvent>) -> Unit,
) : StoredEventSender {
  private val lock = Any()
  // Events on their way, by their ID. One that is taken out of here isn't stored if it fails.
  private val inFlight = LinkedHashMap<String, StoredEvent>()
  private var failing = false // the last request found no network, or no working server
  private var closed = false
  private var waitMs = retryMs
  private var retry: Job? = null
  private val sending = Mutex()

  fun starts(events: List<StoredEvent>) {
    synchronized(lock) { for (event in events) inFlight[event.id] = event }
  }

  // settled is called with events that arrived, or that the server doesn't want.
  suspend fun settled(events: List<StoredEvent>) {
    val more =
        synchronized(lock) {
          for (event in events) inFlight.remove(event.id)
          failing = false
          waitMs = retryMs
          !closed
        }
    withContext(NonCancellable) { store.remove(events) }
    // The network works, so what is stored can go as well.
    if (more && !sending.isLocked) launch { sendStored() }
  }

  // unsent is called with events that can be sent later.
  suspend fun unsent(events: List<StoredEvent>, noNetwork: Boolean = true) {
    val keep =
        synchronized(lock) {
          if (noNetwork) failing = true
          events.filter { inFlight.remove(it.id) != null }
        }
    if (keep.isEmpty()) return
    withContext(NonCancellable) { store.add(keep) }
    retryLater()
  }

  // sendStored sends the stored events, each at most once, until there is no network. It returns
  // the first error instead of throwing it. Only one runs at a time: another call returns at once,
  // or waits for its turn if it is asked to.
  suspend fun sendStored(wait: Boolean = false): Exception? {
    if (wait) sending.lock() else if (!sending.tryLock()) return null
    var firstError: Exception? = null
    try {
      val tried = HashSet<String>()
      while (true) {
        // Looked up before and after, as a request can end meanwhile, and its events are gone then.
        val before = synchronized(lock) { inFlight.keys.toSet() }
        val stored = store.list().filter { it.id !in tried && it.id !in before }
        val events =
            synchronized(lock) { stored.filter { it.id !in inFlight } }.take(MAX_REQUEST_EVENTS)
        if (events.isEmpty()) break
        for (event in events) tried += event.id
        try {
          send(events)
        } catch (e: CancellationException) {
          throw e
        } catch (e: Exception) {
          firstError = firstError ?: e
          if (synchronized(lock) { failing }) break
        }
      }
    } finally {
      sending.unlock()
    }
    if (store.list().isNotEmpty()) retryLater()
    return firstError
  }

  // retryLater sends the stored events after a while, which gets longer with each time.
  private fun retryLater() {
    synchronized(lock) {
      if (closed || retry?.isActive == true) return
      val wait = waitMs
      waitMs = min(waitMs * 2, MAX_WAIT_MS)
      retry = launch {
        delay(wait)
        synchronized(lock) { retry = null }
        sendStored()
      }
    }
  }

  // launch doesn't let a store that throws end the provider's scope, or an Android app with it.
  private fun launch(block: suspend () -> Unit): Job = scope.launch {
    try {
      block()
    } catch (e: CancellationException) {
      throw e
    } catch (_: Exception) {}
  }

  fun close() {
    synchronized(lock) {
      closed = true
      retry?.cancel()
    }
  }

  override suspend fun save() {
    if (synchronized(lock) { closed }) return
    withContext(NonCancellable) {
      val waiting = drain()
      // The app can end before a request that is on its way does.
      val events = synchronized(lock) { inFlight.values.toList() } + waiting
      if (events.isNotEmpty()) store.add(events)
      if (waiting.isNotEmpty()) retryLater()
    }
  }

  override suspend fun resume() {
    synchronized(lock) {
      if (closed) return
      retry?.cancel()
      retry = null
      waitMs = retryMs
    }
    sendStored()
  }

  override suspend fun discard() {
    synchronized(lock) {
      inFlight.clear()
      retry?.cancel()
      retry = null
    }
    drain()
  }
}
