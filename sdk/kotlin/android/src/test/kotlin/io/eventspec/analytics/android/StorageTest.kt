package io.eventspec.analytics.android

import io.eventspec.analytics.AnalyticsContext
import io.eventspec.analytics.EventEnvelope
import io.eventspec.analytics.HookContext
import io.eventspec.analytics.StoredEvent
import java.io.File
import java.nio.file.Files
import kotlin.test.*
import kotlinx.coroutines.runBlocking

private const val MINUTE = 60_000L

class StorageTest {
  private val directory = Files.createTempDirectory("event-spec").toFile()
  private val file = File(directory, "queue.json")
  private var time = 1_000_000_000L

  @AfterTest
  fun delete() {
    directory.deleteRecursively()
  }

  private fun store(maxEvents: Int = 1000, maxAgeMs: Long = 100 * MINUTE) =
      FileEventStore(file, maxEvents, maxAgeMs, { time }) {}

  private fun event(id: String, json: String = "{}") = StoredEvent(id, time++, json)

  private suspend fun FileEventStore.ids() = list().map { it.id }

  @Test
  fun `events are kept in the file, once each`() = runBlocking {
    val store = store()
    val a = event("a", """{"text":"\n\"ž"}""")
    store.add(listOf(a))
    assertFalse(file.exists())
    store.allow { true }
    assertTrue(file.exists())
    store.add(listOf(a, event("b")))
    val again = store()
    assertEquals(emptyList(), again.ids())
    again.allow { true }
    assertEquals(listOf("a", "b"), again.ids())
    assertEquals(a, again.list()[0])
    again.remove(again.list())
    assertFalse(file.exists())
  }

  @Test
  fun `the oldest events are dropped when there are too many`() = runBlocking {
    val store = store(maxEvents = 2)
    store.add(listOf(event("a"), event("b"), event("c")))
    assertEquals(listOf("b", "c"), store.ids())
    store.add(listOf(event("d", "x".repeat(600_000)), event("e", "x".repeat(600_000))))
    assertEquals(listOf("e"), store.ids())
  }

  @Test
  fun `events that are too old are dropped`() = runBlocking {
    val store = store(maxAgeMs = MINUTE)
    store.allow { true }
    store.add(listOf(event("a")))
    time += MINUTE - 10
    store.add(listOf(event("b")))
    time += 20
    assertEquals(listOf("b"), store.ids())
    val again = store(maxAgeMs = MINUTE)
    time += MINUTE
    again.allow { true }
    assertEquals(emptyList(), again.ids())
    assertFalse(file.exists())
  }

  @Test
  fun `a damaged file is ignored`() = runBlocking {
    file.writeText("""[{"id":"a","ti""")
    val store = store()
    store.allow { true }
    assertEquals(emptyList(), store.ids())
    store.add(listOf(event("b")))
    assertEquals(listOf("b"), store().apply { allow { true } }.ids())
  }

  @Test
  fun `the file isn't used after forbid, or when enabling was too late`() = runBlocking {
    val store = store()
    store.allow { true }
    store.add(listOf(event("a")))
    store.forbid()
    assertEquals(emptyList(), store.ids())
    store.add(listOf(event("b")))
    store.allow { false }
    assertFalse(file.exists())
    assertEquals(listOf("b"), store.ids())
  }

  private class Map(private val broken: Boolean = false) : Values {
    val all = HashMap<String, String>()

    override fun get(key: String) = if (broken) error("broken") else all[key]

    override fun set(key: String, value: String?) {
      if (broken) error("broken")
      if (value == null) all.remove(key) else all[key] = value
    }
  }

  private suspend fun Identity.next(): AnalyticsContext? {
    val event = EventEnvelope("E", mapOf("a" to 1), AnalyticsContext(userId = "u"))
    return before(HookContext("track", "E", event.context, event))?.context
  }

  @Test
  fun `a session ends after 30 minutes without an event`() = runBlocking {
    val values = Map()
    val identity = Identity(values, 30 * MINUTE) { time }
    assertNull(identity.next())
    identity.enable()
    val session = identity.next()!!.attributes["session_id"]
    time += 29 * MINUTE
    assertEquals(session, identity.next()!!.attributes["session_id"])
    time += 29 * MINUTE
    // Also when the app was started again.
    val again = Identity(values, 30 * MINUTE) { time }
    again.enable()
    assertEquals(session, again.next()!!.attributes["session_id"])
    time += 30 * MINUTE
    assertNull(again.sessionId())
    assertNotEquals(session, again.next()!!.attributes["session_id"])
  }

  @Test
  fun `IDs are kept in memory when they can't be stored`() = runBlocking {
    val identity = Identity(Map(broken = true), MINUTE) { time }
    identity.enable()
    val first = identity.next()!!
    assertTrue(first.anonymousId.isNotEmpty())
    assertEquals(first, identity.next())
    identity.reset()
    assertNotEquals(first.anonymousId, identity.anonymousId())
    identity.disable()
    assertNull(identity.anonymousId())
  }

  @Test
  fun `a damaged session starts a new one`() {
    val values = Map()
    for (bad in listOf("", " ", "x y", "1 2 3")) {
      values.all[SESSION] = bad
      val identity = Identity(values, MINUTE) { time }
      identity.enable()
      assertNull(identity.sessionId(), bad)
      assertNotNull(identity.touchSession())
    }
  }
}
