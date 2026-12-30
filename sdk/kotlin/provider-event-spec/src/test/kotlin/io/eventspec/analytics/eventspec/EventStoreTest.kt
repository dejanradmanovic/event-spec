package io.eventspec.analytics.eventspec

import com.sun.net.httpserver.HttpServer
import io.eventspec.analytics.*
import java.net.InetSocketAddress
import java.time.Instant
import java.util.Collections
import java.util.concurrent.CountDownLatch
import kotlin.test.*
import kotlinx.coroutines.*
import kotlinx.serialization.json.*

class EventStoreTest {
  private class MemoryStore : EventStore {
    val events: MutableMap<String, StoredEvent> = Collections.synchronizedMap(LinkedHashMap())
    lateinit var sender: StoredEventSender

    override fun connect(sender: StoredEventSender) {
      this.sender = sender
    }

    override suspend fun add(events: List<StoredEvent>) {
      for (event in events) this.events.putIfAbsent(event.id, event)
    }

    override suspend fun remove(events: List<StoredEvent>) {
      for (event in events) this.events.remove(event.id)
    }

    override suspend fun list() = synchronized(events) { events.values.sortedBy { it.time } }
  }

  private lateinit var server: HttpServer
  private val store = MemoryStore()
  private val arrived = Collections.synchronizedList(mutableListOf<String>())
  private val times = Collections.synchronizedList(mutableListOf<String>())
  @Volatile private var answer: (List<String>) -> Int = { 503 }

  @BeforeTest
  fun start() {
    server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.executor = java.util.concurrent.Executors.newCachedThreadPool()
    server.createContext("/") { ex ->
      val body = Json.parseToJsonElement(ex.requestBody.readBytes().decodeToString()).jsonObject
      var status = 202
      if (ex.requestURI.path == "/v1/batch") {
        val events = body["events"]!!.jsonArray.map { it.jsonObject }
        val ids = events.map { it["message_id"]!!.jsonPrimitive.content }
        status = answer(ids)
        if (status == 202) {
          arrived += ids
          times += events.map { it["timestamp"]!!.jsonPrimitive.content }
        }
      }
      ex.sendResponseHeaders(status, -1)
      ex.close()
    }
    server.start()
  }

  @AfterTest
  fun stop() {
    server.stop(0)
  }

  private fun provider(flushIntervalMs: Long = 60_000, batchSize: Int = 100) =
      EventSpecProvider(
          EventSpecConfig(
              baseUrl = "http://127.0.0.1:${server.address.port}",
              apiKey = "k",
              source = "s",
              providerConfig =
                  ProviderConfig(
                      batchSize = batchSize,
                      flushIntervalMs = flushIntervalMs,
                      retryConfig = RetryConfig(maxRetries = 0),
                  ),
              eventStore = store,
          ),
      )

  private suspend fun EventSpecProvider.send(vararg ids: String) {
    for (id in ids) track(TrackMessage(id, Instant.EPOCH, "E", emptyMap(), "u", ""))
  }

  private suspend fun eventually(condition: () -> Boolean) =
      withTimeout(5_000) { while (!condition()) delay(5) }

  @Test
  fun `events that can't be sent are kept, and sent once later`() = runBlocking {
    val p = provider()
    p.send("1", "2")
    assertFails { p.flush() }
    assertEquals(setOf("1", "2"), store.events.keys)
    answer = { 202 }
    store.sender.resume()
    store.sender.resume()
    assertEquals(listOf("1", "2"), arrived)
    assertEquals(List(2) { "1970-01-01T00:00:00Z" }, times)
    assertTrue(store.events.isEmpty())
  }

  @Test
  fun `they are tried again by themselves`() = runBlocking {
    val p = provider(flushIntervalMs = 20)
    p.send("1")
    eventually { store.events.isNotEmpty() }
    answer = { 202 }
    eventually { arrived.toList() == listOf("1") && store.events.isEmpty() }
  }

  @Test
  fun `an event that arrives takes them along`() = runBlocking {
    val p = provider()
    p.send("1")
    assertFails { p.flush() }
    answer = { 202 }
    p.send("2")
    p.flush()
    assertEquals(setOf("1", "2"), arrived.toSet())
    assertEquals(2, arrived.size)
  }

  @Test
  fun `what the server refuses is not kept`() = runBlocking {
    val p = provider()
    answer = { ids -> if ("bad" in ids) 400 else 503 }
    p.send("1", "bad", "2", "3")
    assertFails { p.flush() }
    assertEquals(setOf("1", "2", "3"), store.events.keys)
    answer = { ids -> if ("2" in ids) 400 else 202 }
    runCatching { p.flush() }
    eventually { store.events.isEmpty() }
    assertEquals(listOf("1", "3"), arrived)
  }

  @Test
  fun `save keeps what waits, and a request on its way until it is answered`() = runBlocking {
    val answered = CountDownLatch(1)
    val asked = CountDownLatch(1)
    answer = {
      asked.countDown()
      answered.await()
      202
    }
    val p = provider()
    p.send("1")
    val flush = launch(Dispatchers.IO) { p.flush() }
    withContext(Dispatchers.IO) { asked.await() }
    p.send("2")
    store.sender.save()
    assertEquals(setOf("1", "2"), store.events.keys)
    val resume = launch(Dispatchers.IO) { store.sender.resume() }
    answered.countDown()
    joinAll(flush, resume)
    eventually { store.events.isEmpty() }
    assertEquals(listOf("1", "2"), arrived.sorted())
  }

  @Test
  fun `a cancelled call doesn't lose the batch it was sending`() = runBlocking {
    val asked = CountDownLatch(1)
    val answered = CountDownLatch(1)
    answer = {
      asked.countDown()
      answered.await()
      503
    }
    val p = provider(batchSize = 2)
    val call = launch(Dispatchers.IO) { runCatching { p.send("1", "2") } }
    withContext(Dispatchers.IO) { asked.await() }
    call.cancel()
    answered.countDown()
    call.join()
    assertEquals(setOf("1", "2"), store.events.keys)
  }

  @Test
  fun `discard forgets a request that fails after it`() = runBlocking {
    val asked = CountDownLatch(1)
    val answered = CountDownLatch(1)
    answer = {
      asked.countDown()
      answered.await()
      503
    }
    val p = provider()
    p.send("1")
    val flush = launch(Dispatchers.IO) { runCatching { p.flush() } }
    withContext(Dispatchers.IO) { asked.await() }
    p.send("2")
    store.sender.discard()
    answered.countDown()
    flush.join()
    assertTrue(store.events.isEmpty())
    answer = { 202 }
    p.flush()
    assertTrue(arrived.isEmpty())
  }

  @Test
  fun `shutdown leaves what it can't send in the store`() = runBlocking {
    val p = provider(flushIntervalMs = 20)
    p.send("1")
    assertFails { p.shutdown() }
    answer = { 202 }
    store.sender.resume()
    delay(100)
    assertEquals(setOf("1"), store.events.keys)
    assertTrue(arrived.isEmpty())
    // The next start of the app sends it.
    provider()
    store.sender.resume()
    assertEquals(listOf("1"), arrived)
  }
}
