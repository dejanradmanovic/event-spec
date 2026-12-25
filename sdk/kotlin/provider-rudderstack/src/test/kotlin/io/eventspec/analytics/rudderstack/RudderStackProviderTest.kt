package io.eventspec.analytics.rudderstack

import com.sun.net.httpserver.HttpServer
import io.eventspec.analytics.*
import java.net.InetSocketAddress
import java.time.Instant
import java.util.Base64
import java.util.Collections
import kotlin.test.*
import kotlinx.coroutines.delay
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.*

class RudderStackProviderTest {
  private class Req(val path: String, val headers: Map<String, String>, val body: String)

  private lateinit var server: HttpServer
  private lateinit var url: String
  private val requests = Collections.synchronizedList(mutableListOf<Req>())
  private val statuses = Collections.synchronizedList(mutableListOf<Int>())

  @BeforeTest
  fun start() {
    server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.createContext("/") { ex ->
      val body = ex.requestBody.readBytes().toString(Charsets.UTF_8)
      requests +=
          Req(
              ex.requestURI.rawPath,
              ex.requestHeaders.map { (k, v) -> k.lowercase() to v.joinToString(", ") }.toMap(),
              body,
          )
      val status = synchronized(statuses) { if (statuses.isEmpty()) 200 else statuses.removeAt(0) }
      if (status in 300..399) ex.responseHeaders.add("Location", "/elsewhere")
      val bytes = if (status == 200) """{"success":true}""".toByteArray() else ByteArray(0)
      ex.sendResponseHeaders(status, if (bytes.isEmpty()) -1 else bytes.size.toLong())
      if (bytes.isNotEmpty()) ex.responseBody.use { it.write(bytes) }
      ex.close()
    }
    server.start()
    url = "http://127.0.0.1:${server.address.port}"
  }

  @AfterTest
  fun stop() {
    server.stop(0)
  }

  private val time = Instant.parse("2026-01-01T12:00:00.123Z")
  private val writeKey = "write-key-secret-1"

  private fun track(name: String) = TrackMessage("m-$name", time, name, emptyMap(), "u1", "")

  /** A track call whose message is exactly [size] bytes as JSON. */
  private fun sized(i: Int, size: Int): TrackMessage {
    val base =
        """{"type":"track","messageId":"m-00","channel":"server","originalTimestamp":"2026-01-01T12:00:00.123Z","sentAt":"2026-01-01T12:00:05.000Z","userId":"u1","event":"A","properties":{"s":""},"context":{}}"""
            .length
    return TrackMessage(
        "m-%02d".format(i),
        time,
        "A",
        mapOf("s" to "x".repeat(size - base)),
        "u1",
        "",
    )
  }

  // 17 messages of 30,116 bytes, with the commas between them and the body around them, make
  // exactly MAX_REQUEST_BYTES.
  private val fill = 30_116
  private val perRequest = 17

  private fun config(edit: RudderStackConfig.() -> RudderStackConfig = { this }) =
      RudderStackConfig(
              apiKey = writeKey,
              dataPlaneUrl = url,
              providerConfig =
                  ProviderConfig(
                      flushIntervalMs = 0,
                      retryConfig =
                          RetryConfig(initialBackoffMs = 1, maxBackoffMs = 1, jitter = false),
                  ),
          )
          .edit()

  private fun RudderStackConfig.pc(edit: ProviderConfig.() -> ProviderConfig) =
      copy(providerConfig = providerConfig.edit())

  private fun reply(vararg s: Int) {
    statuses += s.toList()
  }

  private fun batchOf(r: Req) =
      Json.parseToJsonElement(r.body).jsonObject.getValue("batch").jsonArray.map { it.jsonObject }

  private fun JsonObject.str(key: String) = getValue(key).jsonPrimitive.content

  private suspend fun failure(block: suspend () -> Unit): Exception? =
      try {
        block()
        null
      } catch (e: Exception) {
        e
      }

  // --- configuration -------------------------------------------------------------------------

  @Test
  fun rejectsAnInvalidConfiguration() {
    val cases: List<Pair<(RudderStackConfig) -> RudderStackConfig, String>> =
        listOf(
            { c: RudderStackConfig -> c.copy(apiKey = "") } to "apiKey is required",
            { c: RudderStackConfig -> c.copy(dataPlaneUrl = "") } to "dataPlaneUrl is required",
            { c: RudderStackConfig -> c.copy(dataPlaneUrl = " ") } to "dataPlaneUrl is required",
            { c: RudderStackConfig ->
              c.copy(dataPlaneUrl = "dp.example")
            } to "dataPlaneUrl: want an http or https URL",
            { c: RudderStackConfig ->
              c.copy(dataPlaneUrl = "https://dp.example?x=1")
            } to "dataPlaneUrl: want a URL without a query",
            { c: RudderStackConfig ->
              c.copy(dataPlaneUrl = "https://u:p@dp.example")
            } to "credentials don't go in the URL",
        )
    for ((edit, want) in cases) {
      val e = assertFailsWith<IllegalArgumentException> { RudderStackProvider(edit(config())) }
      assertContains(e.message.orEmpty(), want)
      assertFalse("u:p" in e.message.orEmpty())
    }
  }

  @Test
  fun reportsItsCapabilities() {
    val m = RudderStackProvider(config()).metadata()
    assertEquals("rudderstack", m.name)
    assertEquals(
        ProviderCapabilities(
            track = true,
            identify = true,
            group = true,
            page = true,
            alias = true,
        ),
        m.capabilities,
    )
  }

  @Test
  fun redactsTheSecrets() {
    val c = config {
      copy(dataPlaneUrl = "https://u:host-pass@dp.example").pc {
        copy(
            proxyUrl = "https://user:proxy-pass@proxy.example",
            proxyMode = ProxyMode.REVERSE_PROXY,
        )
      }
    }
    val p =
        RudderStackProvider(
            config {
              pc {
                copy(
                    proxyUrl = "https://user:proxy-pass@proxy.example",
                    proxyMode = ProxyMode.REVERSE_PROXY,
                )
              }
            },
        )
    for (s in listOf(c.toString(), p.toString())) {
      for (secret in listOf(writeKey, "proxy-pass", "host-pass")) assertFalse(secret in s, s)
    }
    assertTrue(p.toString().startsWith("RudderStackProvider("))
  }

  // --- sending -------------------------------------------------------------------------------

  @Test
  fun authenticatesWithTheWriteKeyAsTheBasicUsername() = runTest {
    val p = RudderStackProvider(config())
    p.track(track("A"))
    p.flush()
    val r = requests.single()
    assertEquals("/v1/batch", r.path)
    val want = "Basic " + Base64.getEncoder().encodeToString("$writeKey:".toByteArray())
    assertEquals(want, r.headers["authorization"])
    assertEquals("application/json", r.headers["content-type"])
  }

  @Test
  fun rejectsACallRudderStackWouldReject() = runTest {
    val p = RudderStackProvider(config())
    val cases: List<Pair<suspend () -> Unit, String>> =
        listOf(
            suspend { p.track(TrackMessage("m", time, "A", emptyMap(), "", "")) } to
                "neither a user ID nor an anonymous ID",
            suspend { p.identify(IdentifyMessage("m", time, "", "", emptyMap())) } to
                "neither a user ID nor an anonymous ID",
            suspend { p.page(PageMessage("m", time, "", "", "Home", emptyMap())) } to
                "neither a user ID nor an anonymous ID",
            suspend { p.group(GroupMessage("m", time, "u1", "", "", emptyMap())) } to
                "group needs a group ID",
            suspend { p.group(GroupMessage("m", time, "", "", "g1", emptyMap())) } to
                "neither a user ID nor an anonymous ID",
            suspend { p.alias(AliasMessage("m", time, "u1", "")) } to
                "alias needs a user ID and a previous ID",
            suspend { p.track(TrackMessage("m", time, "A", mapOf("n" to Double.NaN), "u1", "")) } to
                "cannot encode properties.n",
        )
    for ((call, want) in cases) {
      val e = assertFailsWith<IllegalArgumentException> { call() }
      assertContains(e.message.orEmpty(), want)
    }
    p.flush()
    assertEquals(0, requests.size)
  }

  @Test
  fun rejectsAMessageOverTheLimit() = runTest {
    val p = RudderStackProvider(config())
    val e =
        assertFailsWith<IllegalArgumentException> {
          p.track(sized(0, RudderStackConfig.MAX_MESSAGE_BYTES + 1))
        }
    assertContains(
        e.message.orEmpty(),
        "rudderstack: the track call is 32769 bytes as JSON; the most a message may be is 32768",
    )
    p.track(sized(0, RudderStackConfig.MAX_MESSAGE_BYTES))
    p.flush()
    assertEquals(1, requests.size)
  }

  @Test
  fun measuresAMessageInUtf8Bytes() = runTest {
    val p = RudderStackProvider(config())
    // 'é' is 2 bytes in UTF-8: MAX_MESSAGE_BYTES / 2 of them are over the limit.
    val big = "\u00e9".repeat(RudderStackConfig.MAX_MESSAGE_BYTES / 2)
    assertFailsWith<IllegalArgumentException> {
      p.track(TrackMessage("m", time, "A", mapOf("s" to big), "u1", ""))
    }
  }

  @Test
  fun fillsARequestToTheLimitExactly() = runTest {
    val p = RudderStackProvider(config { pc { copy(batchSize = 1000) } })
    for (i in 0 until 2 * perRequest) p.track(sized(i, fill))
    p.flush()
    assertEquals(
        listOf(RudderStackConfig.MAX_REQUEST_BYTES, RudderStackConfig.MAX_REQUEST_BYTES),
        requests.map { it.body.toByteArray().size },
    )
  }

  @Test
  fun splitsARequestOneByteOverTheLimit() = runTest {
    val p = RudderStackProvider(config { pc { copy(batchSize = 1000) } })
    for (i in 0 until perRequest) p.track(sized(i, if (i == perRequest - 1) fill + 1 else fill))
    p.flush()
    assertEquals(listOf(perRequest - 1, 1), requests.map { batchOf(it).size })
  }

  @Test
  fun splitsBatchesBySizeAndKeepsTheCallOrder() = runTest {
    val p = RudderStackProvider(config { pc { copy(batchSize = 1000) } })
    for (i in 0 until 40) p.track(sized(i, 30_000))
    p.flush()
    assertEquals(3, requests.size)
    assertEquals(
        (0 until 40).map { "m-%02d".format(it) },
        requests.flatMap { r -> batchOf(r).map { it.str("messageId") } },
    )
    for (r in requests) assertTrue(r.body.toByteArray().size <= RudderStackConfig.MAX_REQUEST_BYTES)
  }

  @Test
  fun sendsInBatchesOfBatchSize() = runTest {
    val p = RudderStackProvider(config { pc { copy(batchSize = 2) } })
    for (name in listOf("A", "B", "C", "D", "E")) p.track(track(name))
    p.flush()
    assertEquals(listOf(2, 2, 1), requests.map { batchOf(it).size })
  }

  @Test
  fun sendsEmptyTraitsAndLeavesOutEmptyContext() = runTest {
    val p = RudderStackProvider(config())
    val context = MessageContext(app = emptyMap(), os = mapOf("name" to "iOS"), locale = "")
    p.identify(IdentifyMessage("m", time, "u1", "", emptyMap(), context))
    p.flush()
    val m = batchOf(requests.single()).single()
    assertEquals(JsonObject(emptyMap()), m["traits"])
    assertEquals(
        buildJsonObject { putJsonObject("os") { put("name", "iOS") } },
        m["context"],
    )
  }

  @Test
  fun givesACallWithoutAMessageIdARandomOne() = runTest {
    val p = RudderStackProvider(config())
    p.track(TrackMessage("", time, "A", emptyMap(), "u1", ""))
    p.track(TrackMessage("", time, "B", emptyMap(), "u1", ""))
    p.flush()
    val (a, b) = batchOf(requests.single()).map { it.str("messageId") }
    val uuid = Regex("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")
    assertTrue(uuid.matches(a), a)
    assertTrue(uuid.matches(b), b)
    assertNotEquals(a, b)
  }

  @Test
  fun sendsTheChannelSetOrServer() = runTest {
    for ((channel, want) in
        listOf(RudderStackConfig.DEFAULT_CHANNEL to "server", " " to "server", "web" to "web")) {
      requests.clear()
      val p = RudderStackProvider(config { copy(channel = channel) })
      p.track(track("A"))
      p.flush()
      assertEquals(want, batchOf(requests.single()).single().str("channel"), "channel $channel")
    }
  }

  @Test
  fun sendsTheCallTimeAndTheSendTimeAndNoTimestamp() = runTest {
    val p = RudderStackProvider(config())
    val sent = Instant.parse("2026-01-01T12:00:05.000Z")
    p.now = { sent }
    p.track(track("A"))
    p.track(track("B"))
    p.flush()
    val body = Json.parseToJsonElement(requests.single().body).jsonObject
    assertEquals(setOf("batch"), body.keys)
    for (m in batchOf(requests.single())) {
      assertEquals("2026-01-01T12:00:00.123Z", m.str("originalTimestamp"))
      assertEquals("2026-01-01T12:00:05.000Z", m.str("sentAt"))
      assertFalse("timestamp" in m)
    }
  }

  @Test
  fun keepsTheDataPlanePath() = runTest {
    val p = RudderStackProvider(config { copy(dataPlaneUrl = "$url/rs//") })
    p.track(track("A"))
    p.flush()
    assertEquals(listOf("/rs/v1/batch"), requests.map { it.path })
  }

  @Test
  fun sendsThroughAReverseProxy() = runTest {
    val p =
        RudderStackProvider(
            config {
              copy(dataPlaneUrl = "https://dp.example").pc {
                copy(proxyUrl = "$url/rs", proxyMode = ProxyMode.REVERSE_PROXY)
              }
            },
        )
    p.track(track("A"))
    p.flush()
    assertEquals(listOf("/rs/v1/batch"), requests.map { it.path })
  }

  @Test
  fun sendsEveryRequestToACustomProxy() = runTest {
    val p =
        RudderStackProvider(
            config {
              copy(dataPlaneUrl = "https://dp.example").pc {
                copy(proxyUrl = "$url/collect", proxyMode = ProxyMode.CUSTOM, batchSize = 1)
              }
            },
        )
    p.track(track("A"))
    p.identify(IdentifyMessage("m", time, "u1", "", emptyMap()))
    p.flush()
    assertEquals(listOf("/collect", "/collect"), requests.map { it.path })
  }

  @Test
  fun retriesRateLimitingAndServerErrorsWithTheSameBody() = runTest {
    reply(429, 500, 502, 503)
    val p =
        RudderStackProvider(
            config { pc { copy(retryConfig = retryConfig.copy(maxRetries = 4)) } },
        )
    p.track(track("A"))
    p.flush()
    assertEquals(5, requests.size)
    for (r in requests) assertEquals(requests[0].body, r.body)
  }

  @Test
  fun givesUpAfterTheRetries() = runTest {
    reply(503, 503, 503, 503)
    val p = RudderStackProvider(config())
    p.track(track("A"))
    assertContains(failure { p.flush() }?.message.orEmpty(), "HTTP 503")
    assertEquals(4, requests.size)
  }

  @Test
  fun clientErrorsFailWithoutARetry() = runTest {
    val cases =
        listOf(
            400 to "HTTP 400: RudderStack rejected the batch as malformed",
            401 to "HTTP 401: RudderStack rejected the write key",
            404 to "HTTP 404: the source is disabled, or the URL is not a RudderStack data plane",
            413 to "HTTP 413: the request is too large; lower batchSize",
            403 to "HTTP 403",
            408 to "HTTP 408",
            422 to "HTTP 422",
            501 to "HTTP 501",
            302 to "HTTP 302: redirects are not followed",
        )
    for ((status, want) in cases) {
      requests.clear()
      reply(status)
      val p = RudderStackProvider(config())
      p.track(track("A"))
      val e = failure { p.flush() }
      assertIs<HttpStatusException>(e)
      assertContains(e.message.orEmpty(), "rudderstack: batch to $url: $want")
      assertFalse(writeKey in e.message.orEmpty())
      assertEquals(1, requests.size, "$status")
    }
  }

  @Test
  fun sendsEveryBatchAndJoinsTheErrors() = runTest {
    reply(401, 200, 400)
    val p = RudderStackProvider(config())
    for (i in 0 until 40) p.track(sized(i, 30_000))
    val msg = failure { p.flush() }?.message.orEmpty()
    assertContains(msg, "rudderstack: 2 requests failed")
    assertContains(msg, "HTTP 401")
    assertContains(msg, "HTTP 400")
    assertEquals(3, requests.size)
  }

  @Test
  fun flushesOnShutdown() = runTest {
    val p = RudderStackProvider(config { pc { copy(flushIntervalMs = 60_000) } })
    p.track(track("A"))
    delay(10)
    assertEquals(0, requests.size)
    p.shutdown()
    assertEquals(1, requests.size)
  }
}
