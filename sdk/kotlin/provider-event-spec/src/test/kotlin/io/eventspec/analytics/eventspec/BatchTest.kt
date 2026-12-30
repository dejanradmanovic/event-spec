package io.eventspec.analytics.eventspec

import com.sun.net.httpserver.HttpServer
import io.eventspec.analytics.*
import java.net.InetSocketAddress
import java.time.Instant
import java.util.Collections
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlin.test.*
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.*

class BatchTest {
  private lateinit var server: HttpServer
  // The message IDs of each batch, and every request's path.
  private val batches = Collections.synchronizedList(mutableListOf<List<String>>())
  private val paths = Collections.synchronizedList(mutableListOf<String>())
  private var answer: (List<String>) -> Int = { 202 }

  @BeforeTest
  fun start() {
    server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.createContext("/") { ex ->
      val body = Json.parseToJsonElement(ex.requestBody.readBytes().decodeToString()).jsonObject
      paths += ex.requestURI.path
      var status = 202
      if (ex.requestURI.path == "/v1/batch") {
        val ids =
            body["events"]!!.jsonArray.map { it.jsonObject["message_id"]!!.jsonPrimitive.content }
        batches += ids
        status = answer(ids)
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

  private fun provider(batchSize: Int = 100, flushIntervalMs: Long = 60_000) =
      EventSpecProvider(
          EventSpecConfig(
              baseUrl = "http://127.0.0.1:${server.address.port}",
              apiKey = "k",
              source = "s",
              providerConfig =
                  ProviderConfig(
                      batchSize = batchSize,
                      flushIntervalMs = flushIntervalMs,
                      retryConfig = RetryConfig(maxRetries = 1, initialBackoffMs = 1),
                  ),
          ),
      )

  private suspend fun EventSpecProvider.send(id: String, props: Map<String, Any?> = emptyMap()) =
      track(TrackMessage(id, Instant.EPOCH, "E", props, "u", ""))

  @Test
  fun `different calls share a batch in order`() = runBlocking {
    val p = provider()
    p.send("1")
    p.identify(IdentifyMessage("2", Instant.EPOCH, "u", "", emptyMap()))
    p.group(GroupMessage("3", Instant.EPOCH, "u", "", "g", emptyMap()))
    p.page(PageMessage("4", Instant.EPOCH, "u", "", "Home", emptyMap()))
    p.alias(AliasMessage("5", Instant.EPOCH, "u", "a"))
    assertTrue(paths.isEmpty())
    p.shutdown()
    assertEquals(listOf(listOf("1", "2", "3", "4", "5")), batches)
    assertEquals(listOf("/v1/batch", "/v1/flush"), paths)
  }

  @Test
  fun `a full batch is sent without a flush`() = runBlocking {
    val p = provider(batchSize = 2)
    p.send("1")
    p.send("2")
    assertEquals(listOf(listOf("1", "2")), batches)
    p.shutdown()
  }

  @Test
  fun `shutdown waits for the batch the timer is sending`() = runBlocking {
    val started = CountDownLatch(1)
    var finished = false
    answer = {
      started.countDown()
      Thread.sleep(100)
      finished = true
      202
    }
    val p = provider(flushIntervalMs = 5)
    p.send("1")
    assertTrue(started.await(5, TimeUnit.SECONDS))
    p.shutdown()
    assertTrue(finished)
    assertEquals(listOf(listOf("1")), batches)
  }

  @Test
  fun `a batch is split by bytes`() = runBlocking {
    val p = provider()
    // é is one character and two bytes.
    for (id in listOf("1", "2", "3")) p.send(id, mapOf("text" to "é".repeat(200_000)))
    p.shutdown()
    assertEquals(listOf(listOf("1", "2"), listOf("3")), batches)
  }

  @Test
  fun `a refused batch is sent again in halves`() = runBlocking {
    for (status in listOf(400, 413)) {
      batches.clear()
      answer = { if ("3" in it) status else 202 }
      val p = provider()
      for (id in listOf("1", "2", "3", "4")) p.send(id)
      val e = assertFails { p.flush() }
      assertContains(e.message!!, "$status")
      assertEquals(
          listOf(
              listOf("1", "2", "3", "4"),
              listOf("1", "2"),
              listOf("3", "4"),
              listOf("3"),
              listOf("4"),
          ),
          batches,
      )
      p.shutdown()
    }
  }

  @Test
  fun `a batch refused for another reason is neither split nor retried`() = runBlocking {
    answer = { 401 }
    val p = provider()
    p.send("1")
    p.send("2")
    assertFails { p.shutdown() }
    assertEquals(listOf(listOf("1", "2")), batches)
  }

  @Test
  fun `a server error is retried with the same events`() = runBlocking {
    answer = { if (batches.size == 1) 503 else 202 }
    val p = provider()
    p.send("1")
    p.shutdown()
    assertEquals(listOf(listOf("1"), listOf("1")), batches)
  }
}
