package io.eventspec.analytics.posthog

import com.sun.net.httpserver.HttpServer
import io.eventspec.analytics.*
import java.net.InetSocketAddress
import java.time.Instant
import java.util.Collections
import kotlin.test.*
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.*

class PostHogProviderTest {
  private class Req(val path: String, val headers: Map<String, String>, val body: String)

  /**
   * One reply: a status, and the result for each event in order ("retry", "drop:events_over_quota",
   * …), events past the list being ok; or a raw [body].
   */
  private class Reply(
      val status: Int = 200,
      val results: List<String> = emptyList(),
      val body: String? = null,
  )

  private lateinit var server: HttpServer
  private lateinit var url: String
  private val requests = Collections.synchronizedList(mutableListOf<Req>())
  private val replies = Collections.synchronizedList(mutableListOf<Reply>())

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
      val reply = synchronized(replies) { if (replies.isEmpty()) Reply() else replies.removeAt(0) }
      if (reply.status in 300..399) ex.responseHeaders.add("Location", "/elsewhere")
      val text =
          reply.body
              ?: if (reply.status != 200 || ex.requestURI.path.endsWith("/batch/")) ""
              else {
                val batch = Json.parseToJsonElement(body).jsonObject.getValue("batch").jsonArray
                val results =
                    batch.withIndex().associate { (i, e) ->
                      val parts = reply.results.getOrElse(i) { "ok" }.split(":", limit = 2)
                      e.jsonObject.getValue("uuid").jsonPrimitive.content to
                          JsonObject(
                              buildMap {
                                put("result", JsonPrimitive(parts[0]))
                                if (parts.size == 2) put("details", JsonPrimitive(parts[1]))
                              },
                          )
                    }
                JsonObject(mapOf("results" to JsonObject(results))).toString()
              }
      val bytes = text.toByteArray()
      ex.sendResponseHeaders(reply.status, if (bytes.isEmpty()) -1 else bytes.size.toLong())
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

  private fun track(name: String) = TrackMessage("m-$name", time, name, emptyMap(), "u1", "")

  private fun config(edit: PostHogConfig.() -> PostHogConfig = { this }) =
      PostHogConfig(
              apiKey = "phc_secret_key",
              host = url,
              providerConfig =
                  ProviderConfig(
                      flushIntervalMs = 0,
                      retryConfig =
                          RetryConfig(initialBackoffMs = 1, maxBackoffMs = 1, jitter = false),
                  ),
          )
          .edit()

  private fun events(r: Req) =
      Json.parseToJsonElement(r.body).jsonObject.getValue("batch").jsonArray

  private fun names(r: Req) =
      events(r).joinToString(" ") { it.jsonObject.getValue("event").jsonPrimitive.content }

  private val uuid = Regex("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

  // --- configuration -------------------------------------------------------------------------

  @Test
  fun rejectsAnInvalidConfiguration() {
    for ((cfg, want) in
        listOf(
            config { copy(apiKey = "") } to "apiKey is required",
            config { copy(host = "us.i.posthog.com") } to "host: want an http or https URL",
            config { copy(host = "https://ph.example?x=1") } to "host: want a URL without a query",
            config { copy(host = "https://u:p@ph.example") } to "credentials don't go in the host",
        )) {
      val e = assertFailsWith<IllegalArgumentException> { PostHogProvider(cfg) }
      assertContains(e.message.orEmpty(), want)
      assertFalse("u:p" in e.message.orEmpty())
    }
  }

  @Test
  fun reportsEveryOperation() {
    val m = PostHogProvider(config()).metadata()
    assertEquals("posthog", m.name)
    assertEquals(ProviderCapabilities(true, true, true, true, true), m.capabilities)
  }

  @Test
  fun redactsTheApiKeyAndProxyUrl() {
    val cfg = config {
      copy(
          providerConfig =
              providerConfig.copy(
                  proxyUrl = "https://user:proxy-pass@proxy.example",
                  proxyMode = ProxyMode.REVERSE_PROXY,
              ),
      )
    }
    for (s in listOf(cfg.toString(), PostHogProvider(cfg).toString())) {
      assertFalse("phc_secret_key" in s, s)
      assertFalse("proxy-pass" in s, s)
      assertContains(s, "[redacted]")
    }
  }

  // --- sending -------------------------------------------------------------------------------

  @Test
  fun sendsToTheDefaultHostThroughAReverseProxy() = runTest {
    val p =
        PostHogProvider(
            config {
              copy(
                  host = PostHogConfig.US_HOST,
                  providerConfig =
                      providerConfig.copy(
                          proxyUrl = "$url/ph",
                          proxyMode = ProxyMode.REVERSE_PROXY,
                      ),
              )
            },
        )
    p.track(track("A"))
    p.flush()
    assertEquals("/ph/i/v1/analytics/events", requests[0].path)
    assertEquals("Bearer phc_secret_key", requests[0].headers["authorization"])
  }

  @Test
  fun sendsCallsInOrderInOneBatch() = runTest {
    val p = PostHogProvider(config())
    p.identify(IdentifyMessage("", time, "u1", "", mapOf("plan" to "pro")))
    p.track(track("A"))
    p.group(GroupMessage("", time, "u1", "", "acme", emptyMap()))
    p.page(PageMessage("", time, "u1", "", "Home", emptyMap()))
    p.alias(AliasMessage("", time, "u1", "anon"))
    p.flush()
    assertEquals(1, requests.size)
    assertEquals("\$identify A \$groupidentify \$pageview \$create_alias", names(requests[0]))
    for (e in events(requests[0])) {
      assertTrue(uuid.matches(e.jsonObject.getValue("uuid").jsonPrimitive.content))
    }
  }

  @Test
  fun rejectsACallPostHogWouldDrop() = runTest {
    val p = PostHogProvider(config())
    for ((call, want) in
        listOf<Pair<suspend () -> Unit, String>>(
            suspend { p.track(TrackMessage("", time, "A", emptyMap(), "", "")) } to
                "neither a user ID nor an anonymous ID",
            suspend { p.page(PageMessage("", time, "", "", "Home", emptyMap())) } to "neither",
            suspend { p.identify(IdentifyMessage("", time, "", "anon", emptyMap())) } to
                "identify needs a user ID",
            suspend { p.group(GroupMessage("", time, "u1", "", "", emptyMap())) } to
                "group needs a group ID",
            suspend { p.alias(AliasMessage("", time, "u1", "")) } to "alias needs",
        )) {
      val e = assertFailsWith<IllegalArgumentException> { call() }
      assertContains(e.message.orEmpty(), want)
    }
  }

  @Test
  fun retriesServerErrorsWithTheSameRequestIdAndUuids() = runTest {
    replies += listOf(Reply(503), Reply(404))
    val p = PostHogProvider(config())
    p.track(track("A"))
    p.flush()
    assertEquals(3, requests.size)
    for ((i, r) in requests.withIndex()) {
      assertEquals("${i + 1}", r.headers["posthog-attempt"])
      assertEquals(requests[0].headers["posthog-request-id"], r.headers["posthog-request-id"])
      assertEquals(events(requests[0])[0].jsonObject["uuid"], events(r)[0].jsonObject["uuid"])
    }
  }

  @Test
  fun givesEachBatchItsOwnRequestId() = runTest {
    val p = PostHogProvider(config())
    for (n in listOf("A", "B")) {
      p.track(track(n))
      p.flush()
    }
    assertEquals(2, requests.size)
    assertNotEquals(
        requests[0].headers["posthog-request-id"],
        requests[1].headers["posthog-request-id"],
    )
  }

  @Test
  fun clientErrorsFailWithoutARetry() = runTest {
    for ((status, want) in
        listOf(
            400 to "HTTP 400",
            401 to "HTTP 401: PostHog rejected the project API key",
            402 to "HTTP 402: the PostHog project is over its billing quota",
            413 to "HTTP 413: the request is too large",
            302 to "HTTP 302: redirects are not followed",
        )) {
      requests.clear()
      replies += Reply(status)
      val p = PostHogProvider(config())
      p.track(track("A"))
      val e = assertFailsWith<HttpStatusException> { p.flush() }
      assertContains(e.message.orEmpty(), want)
      assertFalse("phc_secret_key" in e.message.orEmpty())
      assertEquals(1, requests.size, "status $status")
    }
  }

  @Test
  fun resendsOnlyTheEventsToRetry() = runTest {
    replies += Reply(results = listOf("ok", "retry:not_persisted", "ok"))
    val p = PostHogProvider(config())
    for (n in listOf("A", "B", "C")) p.track(track(n))
    p.flush()
    assertEquals(2, requests.size)
    assertEquals("B", names(requests[1]))
    assertEquals(
        requests[0].headers["posthog-request-id"],
        requests[1].headers["posthog-request-id"],
    )
    assertEquals("2", requests[1].headers["posthog-attempt"])
  }

  @Test
  fun reportsDroppedEvents() = runTest {
    replies +=
        Reply(
            results = listOf("drop:events_over_quota", "ok", "warning:person_processing_disabled"),
        )
    val p = PostHogProvider(config())
    for (n in listOf("A", "B", "C")) p.track(track(n))
    val e = assertFailsWith<java.io.IOException> { p.flush() }
    assertContains(e.message.orEmpty(), "dropped 1 of 3 events: events_over_quota")
    assertEquals(1, requests.size)
  }

  @Test
  fun givesUpOnEventsStillToRetry() = runTest {
    repeat(5) { replies += Reply(results = listOf("retry")) }
    val p =
        PostHogProvider(
            config {
              copy(
                  providerConfig =
                      providerConfig.copy(
                          retryConfig =
                              RetryConfig(
                                  maxRetries = 2,
                                  initialBackoffMs = 1,
                                  maxBackoffMs = 1,
                                  jitter = false,
                              ),
                      ),
              )
            },
        )
    p.track(track("A"))
    val e = assertFailsWith<java.io.IOException> { p.flush() }
    assertContains(e.message.orEmpty(), "1 events were still not stored after 3 attempts")
    assertEquals(3, requests.size)
  }

  @Test
  fun aSuccessWithoutResultsFails() = runTest {
    replies += Reply(body = """{"status":1}""")
    val p = PostHogProvider(config())
    p.track(track("A"))
    val e = assertFailsWith<java.io.IOException> { p.flush() }
    assertContains(e.message.orEmpty(), "no per-event results")
    assertEquals(1, requests.size)
  }

  @Test
  fun legacyBatchSendsTheKeyInTheBody() = runTest {
    replies += listOf(Reply(200), Reply(503))
    val p = PostHogProvider(config { copy(api = PostHogApi.BATCH) })
    p.track(track("A"))
    p.flush()
    p.track(track("B"))
    p.flush()
    assertEquals(3, requests.size)
    val r = requests[0]
    assertEquals("/batch/", r.path)
    assertNull(r.headers["authorization"])
    assertContains(r.body, "\"api_key\":\"phc_secret_key\"")
  }

  @Test
  fun derivesEventUuidsAsTheOtherSdksDo() {
    assertEquals(
        "abcdef01-2345-6789-abcd-ef0123456789",
        eventUuid("ABCDEF01-2345-6789-ABCD-EF0123456789"),
    )
    assertEquals("688f4877-4ce3-5a23-9833-f56cc57e134a", eventUuid("msg-1"))
    val a = eventUuid("")
    assertTrue(uuid.matches(a))
    assertNotEquals(a, eventUuid(""))
  }

  @Test
  fun aReverseProxyKeepsTheQuery() {
    val t =
        Transport(
            ProviderConfig(
                proxyUrl = "https://proxy.example/base",
                proxyMode = ProxyMode.REVERSE_PROXY,
            ),
            1000,
        )
    assertEquals(
        "https://proxy.example/base/batch/?a=1&b=x%20y",
        t.rewrite("https://ph.example/batch/?a=1&b=x%20y"),
    )
    assertEquals("https://proxy.example/base/batch/", t.rewrite("https://ph.example/batch/"))
  }
}
