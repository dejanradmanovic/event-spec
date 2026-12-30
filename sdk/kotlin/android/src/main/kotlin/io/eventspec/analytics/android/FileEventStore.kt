package io.eventspec.analytics.android

import io.eventspec.analytics.EventStore
import io.eventspec.analytics.StoredEvent
import io.eventspec.analytics.StoredEventSender
import java.io.File
import java.io.FileOutputStream
import java.util.concurrent.CopyOnWriteArraySet
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.Json

// The queue takes about 1 MB of storage at most.
private const val MAX_CHARACTERS = 1_000_000

@Serializable private class SavedEvent(val id: String, val time: Long, val json: String)

private val savedEvents = ListSerializer(SavedEvent.serializer())

// FileEventStore keeps events in memory and, while that's allowed, in a file. A file that can't be
// written or read never breaks anything: the events are then only in memory.
internal class FileEventStore(
    private val file: File,
    private val maxEvents: Int,
    private val maxAgeMs: Long,
    private val now: () -> Long,
    private val onConnect: (StoredEventSender) -> Unit,
) : EventStore {
  val senders = CopyOnWriteArraySet<StoredEventSender>()
  private val lock = Any()
  private val events = LinkedHashMap<String, StoredEvent>()
  private var allowed = false

  override fun connect(sender: StoredEventSender) {
    senders += sender
    onConnect(sender)
  }

  // allow reads what an earlier run left, and lets the queue use the file.
  suspend fun allow(stillEnabled: () -> Boolean) = change {
    if (allowed || !stillEnabled()) return@change false
    allowed = true
    for (event in read()) events.putIfAbsent(event.id, event)
    true
  }

  // forbid deletes the file and everything in memory. It doesn't return before that is done.
  fun forbid() {
    synchronized(lock) {
      if (allowed) events.clear()
      allowed = false
      file.delete()
      temporary.delete()
    }
  }

  override suspend fun add(events: List<StoredEvent>) = change {
    for (event in events) this.events.putIfAbsent(event.id, event)
    true
  }

  override suspend fun remove(events: List<StoredEvent>) = change {
    // Not any(), which stops at the first one.
    events.count { this.events.remove(it.id) != null } > 0
  }

  override suspend fun list(): List<StoredEvent> {
    change { false }
    return synchronized(lock) { events.values.sortedBy { it.time } }
  }

  // change runs block, which returns whether it changed something, and saves the result.
  private suspend fun change(block: () -> Boolean) =
      withContext(Dispatchers.IO) {
        synchronized(lock) {
          val changed = block()
          if ((trim() || changed) && allowed) write()
        }
      }

  // trim drops events that are too old, and the oldest ones when there are too many.
  private fun trim(): Boolean {
    val oldest = now() - maxAgeMs
    var characters = 0
    val drop =
        events.values
            .sortedByDescending { it.time }
            .filterIndexed { i, event ->
              characters += event.json.length
              i >= maxEvents || characters > MAX_CHARACTERS || event.time < oldest
            }
    for (event in drop) events.remove(event.id)
    return drop.isNotEmpty()
  }

  private val temporary
    get() = File(file.path + ".new")

  private fun read(): List<StoredEvent> =
      try {
        Json.decodeFromString(savedEvents, file.readText()).map {
          StoredEvent(it.id, it.time, it.json)
        }
      } catch (_: Exception) {
        emptyList() // There is none, or it's damaged.
      }

  // write puts the new file in the place of the old one only when it's complete.
  private fun write() {
    try {
      if (events.isEmpty()) {
        file.delete()
        return
      }
      file.parentFile?.mkdirs()
      val saved = events.values.map { SavedEvent(it.id, it.time, it.json) }
      FileOutputStream(temporary).use {
        it.write(Json.encodeToString(savedEvents, saved).toByteArray())
        it.fd.sync()
      }
      // Windows, where only tests run, doesn't replace a file.
      if (!temporary.renameTo(file)) {
        file.delete()
        temporary.renameTo(file)
      }
    } catch (_: Exception) {}
  }
}
