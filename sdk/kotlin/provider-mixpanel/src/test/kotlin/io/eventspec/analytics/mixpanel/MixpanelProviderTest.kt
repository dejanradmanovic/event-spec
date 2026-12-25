package io.eventspec.analytics.mixpanel

import com.sun.net.httpserver.HttpServer
import io.eventspec.analytics.*
import java.net.InetSocketAddress
import java.net.URLDecoder
import java.time.Instant
import java.util.Collections
import kotlin.test.*
import kotlinx.coroutines.delay
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.*

class MixpanelProviderTest {
  private class Req(
      val path: String,
      val query: String,
      val headers: Map<String, String>,
      val body: String,
  )

  /** One reply: a status, and a raw [body]; without one, Mixpanel's answer on success. */
  private class Reply(val status: Int = 200, val body: String? = null)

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
              ex.requestURI.rawQuery.orEmpty(),
              ex.requestHeaders.map { (k, v) -> k.lowercase() to v.joinToString(", ") }.toMap(),
              body,
          )
      val reply = synchronized(replies) { if (replies.isEmpty()) Reply() else replies.removeAt(0) }
      if (reply.status in 300..399) ex.responseHeaders.add("Location", "/elsewhere")
      val text =
          reply.body
              ?: when {
                reply.status != 200 -> ""
                ex.requestURI.path.endsWith("/import") -> """{"code":200,"status":"OK"}"""
                else -> """{"status":1,"error":null}"""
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
  private val token = "token-secret-1"

  private fun track(name: String) = TrackMessage("m-$name", time, name, emptyMap(), "u1", "")

  private val identify = IdentifyMessage("m-i", time, "u1", "", emptyMap())

  private fun config(edit: MixpanelConfig.() -> MixpanelConfig = { this }) =
      MixpanelConfig(
              apiKey = token,
              host = url,
              providerConfig =
                  ProviderConfig(
                      flushIntervalMs = 0,
                      retryConfig =
                          RetryConfig(initialBackoffMs = 1, maxBackoffMs = 1, jitter = false),
                  ),
          )
          .edit()

  private fun reply(vararg r: Reply) {
    replies += r
  }

  // A request's JSON: the body, or for the track API the form's data field.
  private fun payload(r: Req): String =
      if (r.headers["content-type"] == "application/x-www-form-urlencoded")
          URLDecoder.decode(r.body.removePrefix("data="), Charsets.UTF_8)
      else r.body

  private fun events(r: Req) = Json.parseToJsonElement(payload(r)).jsonArray.map { it.jsonObject }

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
    val sa = MixpanelServiceAccount("u", "s", "1")
    val cases: List<Pair<(MixpanelConfig) -> MixpanelConfig, String>> =
        listOf(
            { c: MixpanelConfig -> c.copy(apiKey = "") } to "apiKey is required",
            { c: MixpanelConfig ->
              c.copy(host = "api.mixpanel.com")
            } to "host: want an http or https URL",
            { c: MixpanelConfig ->
              c.copy(host = "https://mp.example?x=1")
            } to "host: want a URL without a query",
            { c: MixpanelConfig ->
              c.copy(host = "https://u:p@mp.example")
            } to "credentials don't go in the host",
            { c: MixpanelConfig ->
              c.copy(serviceAccount = sa.copy(username = ""))
            } to "the username is required",
            { c: MixpanelConfig ->
              c.copy(serviceAccount = sa.copy(secret = ""))
            } to "the secret is required",
            { c: MixpanelConfig ->
              c.copy(serviceAccount = sa.copy(projectId = ""))
            } to "the project ID is required",
            { c: MixpanelConfig ->
              c.copy(api = MixpanelApi.TRACK, serviceAccount = sa)
            } to "service account: it authenticates /import; set api to IMPORT",
        )
    for ((edit, want) in cases) {
      val e = assertFailsWith<IllegalArgumentException> { MixpanelProvider(config(edit)) }
      assertContains(e.message.orEmpty(), want)
      assertFalse("u:p" in e.message.orEmpty())
    }
  }

  @Test
  fun reportsItsCapabilities() {
    val m = MixpanelProvider(config()).metadata()
    assertEquals("mixpanel", m.name)
    assertEquals(
        ProviderCapabilities(
            track = true,
            identify = true,
            group = true,
            page = false,
            alias = false,
        ),
        m.capabilities,
    )
  }

  @Test
  fun redactsTheSecrets() {
    val c = config {
      copy(
          serviceAccount = MixpanelServiceAccount("sa", "sa-secret-1", "1"),
          providerConfig =
              providerConfig.copy(
                  proxyUrl = "https://user:proxy-pass@proxy.example",
                  proxyMode = ProxyMode.REVERSE_PROXY,
              ),
      )
    }
    for (s in
        listOf(c.toString(), MixpanelProvider(c).toString(), c.serviceAccount.toString(), "$c")) {
      for (secret in listOf(token, "sa-secret-1", "proxy-pass")) assertFalse(secret in s, s)
    }
  }

  // --- sending -------------------------------------------------------------------------------

  @Test
  fun pageAndAliasAreUnsupported() = runTest {
    val p = MixpanelProvider(config())
    assertFailsWith<UnsupportedOperationException> {
      p.page(PageMessage("m", time, "u1", "", "Home", emptyMap()))
    }
    assertFailsWith<UnsupportedOperationException> { p.alias(AliasMessage("m", time, "u1", "a")) }
    p.flush()
    assertEquals(0, requests.size)
  }

  @Test
  fun rejectsACallMixpanelWouldReject() = runTest {
    val p = MixpanelProvider(config())
    assertContains(
        assertFailsWith<IllegalArgumentException> { p.identify(identify.copy(userId = "")) }
            .message
            .orEmpty(),
        "identify needs a user ID",
    )
    assertContains(
        assertFailsWith<IllegalArgumentException> {
              p.group(GroupMessage("m", time, "u1", "", "", emptyMap()))
            }
            .message
            .orEmpty(),
        "group needs a group ID",
    )
  }

  @Test
  fun trackApiSendsWhatAnAppCanSend() = runTest {
    val p = MixpanelProvider(config())
    p.track(track("A"))
    p.identify(identify)
    p.flush()
    assertEquals(listOf("/track", "/engage"), requests.map { it.path })
    for (r in requests) {
      assertNull(r.headers["authorization"])
      assertEquals("application/x-www-form-urlencoded", r.headers["content-type"])
      assertEquals("ip=1&verbose=1", r.query)
    }
    val props = events(requests[0])[0].getValue("properties").jsonObject
    assertEquals(token, props.getValue("token").jsonPrimitive.content)
    // /track places the event at the request's address.
    assertFalse("ip" in props)
  }

  @Test
  fun aServiceAccountMeansTheImportApi() = runTest {
    val p =
        MixpanelProvider(
            config { copy(serviceAccount = MixpanelServiceAccount("sa", "sa-secret-1", "7")) },
        )
    p.track(track("A"))
    p.flush()
    assertEquals(listOf("/import?strict=1&project_id=7"), requests.map { "${it.path}?${it.query}" })
    assertTrue(requests[0].headers["authorization"].orEmpty().startsWith("Basic "))
  }

  @Test
  fun sendsThroughAReverseProxy() = runTest {
    val p =
        MixpanelProvider(
            config {
              copy(
                  host = MixpanelConfig.EU_HOST,
                  providerConfig =
                      providerConfig.copy(
                          proxyUrl = "$url/mp",
                          proxyMode = ProxyMode.REVERSE_PROXY,
                      ),
              )
            },
        )
    p.track(track("A"))
    p.flush()
    assertEquals(listOf("/mp/track?ip=1&verbose=1"), requests.map { "${it.path}?${it.query}" })
  }

  @Test
  fun sendsEveryRequestToACustomProxy() = runTest {
    val p =
        MixpanelProvider(
            config {
              copy(
                  host = MixpanelConfig.US_HOST,
                  providerConfig =
                      providerConfig.copy(proxyUrl = "$url/collect", proxyMode = ProxyMode.CUSTOM),
              )
            },
        )
    p.track(track("A"))
    p.identify(identify)
    p.flush()
    assertEquals(listOf("/collect", "/collect"), requests.map { it.path })
  }

  @Test
  fun capsBatchesAtMixpanelsLimit() = runTest {
    val p =
        MixpanelProvider(
            config {
              copy(providerConfig = providerConfig.copy(batchSize = 5000, maxQueueSize = 10_000))
            },
        )
    for (i in 0 until 2001) p.track(track("$i"))
    p.flush()
    assertEquals(listOf(2000, 1), requests.map { events(it).size })
  }

  @Test
  fun retriesRateLimitsAndServerErrorsWithTheSameBody() = runTest {
    reply(Reply(429), Reply(503))
    val p = MixpanelProvider(config())
    p.track(track("A"))
    p.flush()
    assertEquals(3, requests.size)
    assertEquals(1, requests.map { it.body }.toSet().size)
  }

  @Test
  fun clientErrorsFailWithoutARetry() = runTest {
    for ((status, want) in
        listOf(
            401 to "HTTP 401: Mixpanel rejected the credentials",
            403 to
                "HTTP 403: Mixpanel refused the request; check that host is the project's region",
            413 to "HTTP 413: the request is too large; lower batchSize",
            302 to "HTTP 302: redirects are not followed",
            400 to "HTTP 400",
        )) {
      requests.clear()
      reply(Reply(status))
      val p = MixpanelProvider(config())
      p.track(track("A"))
      val e = failure { p.flush() }
      assertContains(e?.message.orEmpty(), want)
      assertFalse(token in e?.message.orEmpty())
      assertEquals(1, requests.size, "$status")
    }
  }

  @Test
  fun reportsTheEventsTheImportApiRejected() = runTest {
    reply(
        Reply(
            400,
            """{"code":400,"error":"some data points in the request failed validation",""" +
                """"failed_records":[{"index":0,"${'$'}insert_id":"m-A","field":"properties.time",""" +
                """"message":"'properties.time' is invalid"},{"index":2,"${'$'}insert_id":"m-C",""" +
                """"field":"properties.time","message":"'properties.time' is invalid"}],""" +
                """"num_records_imported":1,"status":"Bad Request"}""",
        ),
    )
    val p = MixpanelProvider(config { copy(api = MixpanelApi.IMPORT) })
    for (n in listOf("A", "B", "C")) p.track(track(n))
    val e = failure { p.flush() }
    assertEquals(
        "mixpanel: Mixpanel rejected 2 of 3 events: properties.time: 'properties.time' is invalid",
        e?.message,
    )
    assertEquals(1, requests.size)
  }

  @Test
  fun reportsWhatTheTrackAndProfileApisRejected() = runTest {
    for ((body, want) in
        listOf(
            """{"status":0,"error":"${'$'}set must be an object"}""" to
                "user profiles to $url: Mixpanel rejected the updates: \$set must be an object",
            "0" to "user profiles to $url: unexpected response",
            "<html>" to "user profiles to $url: unexpected response",
        )) {
      reply(Reply(200, body))
      val p = MixpanelProvider(config())
      p.identify(identify)
      assertContains(failure { p.flush() }?.message.orEmpty(), want)
    }
    reply(Reply(200, """{"status":0,"error":"bad"}"""))
    val g = MixpanelProvider(config())
    g.group(GroupMessage("m", time, "", "", "g1", emptyMap()))
    assertContains(
        failure { g.flush() }?.message.orEmpty(),
        "group profiles to $url: Mixpanel rejected the updates: bad",
    )
    reply(Reply(200, """{"status":0,"error":"event name is required"}"""))
    val t = MixpanelProvider(config())
    t.track(track("A"))
    assertContains(
        failure { t.flush() }?.message.orEmpty(),
        "events to $url: Mixpanel rejected the events: event name is required",
    )
  }

  @Test
  fun sendsEveryRequestAndJoinsTheErrors() = runTest {
    reply(Reply(401), Reply(200, """{"status":0,"error":"bad"}"""))
    val p = MixpanelProvider(config())
    p.track(track("A"))
    p.group(GroupMessage("m", time, "", "", "g1", emptyMap()))
    p.identify(identify)
    val e = failure { p.flush() }
    val msg = e?.message.orEmpty()
    assertContains(msg, "mixpanel: 2 requests failed")
    assertContains(msg, "HTTP 401")
    assertContains(msg, "rejected the updates: bad")
    assertEquals(3, requests.size)
  }

  @Test
  fun flushesOnShutdown() = runTest {
    val p =
        MixpanelProvider(
            config { copy(providerConfig = providerConfig.copy(flushIntervalMs = 60_000)) },
        )
    p.track(track("A"))
    delay(10)
    assertEquals(0, requests.size)
    p.shutdown()
    assertEquals(1, requests.size)
  }
}
