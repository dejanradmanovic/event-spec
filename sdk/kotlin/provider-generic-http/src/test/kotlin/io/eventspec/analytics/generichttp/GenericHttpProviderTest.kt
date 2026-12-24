package io.eventspec.analytics.generichttp

import com.sun.net.httpserver.HttpServer
import io.eventspec.analytics.*
import java.io.IOException
import java.net.InetSocketAddress
import java.net.URI
import java.time.Instant
import java.util.Collections
import java.util.concurrent.atomic.AtomicInteger
import kotlin.test.*
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.*

class GenericHttpProviderTest {
  private class Req(
      val method: String,
      val path: String,
      val headers: Map<String, String>,
      val body: String,
  )

  private class Reply(
      val status: Int,
      val body: String = "",
      val headers: Map<String, String> = emptyMap(),
  )

  private lateinit var server: HttpServer
  private lateinit var url: String
  private val requests = Collections.synchronizedList(mutableListOf<Req>())
  @Volatile private var handler: (Req) -> Reply = { Reply(200) }

  @BeforeTest
  fun start() {
    server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.executor = java.util.concurrent.Executors.newCachedThreadPool()
    server.createContext("/") { ex ->
      val req =
          Req(
              ex.requestMethod,
              ex.requestURI.rawPath + (ex.requestURI.rawQuery?.let { "?$it" } ?: ""),
              ex.requestHeaders.map { (k, v) -> k.lowercase() to v.joinToString(", ") }.toMap(),
              ex.requestBody.readBytes().toString(Charsets.UTF_8),
          )
      requests += req
      val reply = handler(req)
      reply.headers.forEach { (k, v) -> ex.responseHeaders.add(k, v) }
      val bytes = reply.body.toByteArray()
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

  private fun track(name: String = "Signed Up") =
      TrackMessage("m-$name", time, name, emptyMap(), "u1", "")

  private fun config(retries: Int = 0, edit: GenericHttpConfig.() -> GenericHttpConfig = { this }) =
      GenericHttpConfig(
              baseUrl = url,
              providerConfig =
                  ProviderConfig(
                      flushIntervalMs = 0,
                      retryConfig =
                          RetryConfig(maxRetries = retries, initialBackoffMs = 1, jitter = false),
                  ),
          )
          .edit()

  private fun oauth(edit: OAuth2Config.() -> OAuth2Config = { this }) =
      OAuth2Config(tokenUrl = "$url/oauth/token", clientId = "client-1", clientSecret = "secret-1")
          .edit()

  private var issued = AtomicInteger()

  private fun tokenReply(expiresIn: Int = 3600, refreshToken: String? = null): Reply {
    val n = issued.incrementAndGet()
    val refresh = refreshToken?.let { ",\"refresh_token\":\"$it\"" }.orEmpty()
    return Reply(
        200,
        """{"access_token":"access-$n","token_type":"Bearer","expires_in":$expiresIn$refresh}""",
        mapOf("Content-Type" to "application/json"),
    )
  }

  private fun eventRequests() = requests.filter { it.path != "/oauth/token" }

  // --- configuration -------------------------------------------------------------------------

  private fun assertInvalid(message: String, cfg: GenericHttpConfig) {
    val e = assertFailsWith<IllegalArgumentException> { GenericHttpProvider(cfg) }
    assertContains(e.message.orEmpty(), message)
  }

  @Test
  fun rejectsAnInvalidConfiguration() {
    assertInvalid("baseUrl is required", config { copy(baseUrl = "") })
    assertInvalid(
        "baseUrl: want an absolute http or https URL",
        config { copy(baseUrl = "ftp://x/") },
    )
    assertInvalid(
        "baseUrl: want an absolute http or https URL",
        config { copy(baseUrl = "/relative") },
    )
    assertInvalid(
        "endpoints.track: want a path",
        config { copy(endpoints = Endpoints(track = "mailto:x")) },
    )
    assertInvalid(
        "endpoints.page: want a path",
        config { copy(endpoints = Endpoints(page = "//evil/x")) },
    )
    assertInvalid("method: want POST or PUT", config { copy(method = "PATCH") })
    assertInvalid("only one of", config { copy(apiKey = "k", auth = oauth()) })
    assertInvalid("only one of", config { copy(apiKey = "k", tokenSource = { Token("t") }) })
    assertInvalid("Content-Type", config { copy(headers = mapOf("content-type" to "text/plain")) })
    assertInvalid(
        "Authorization",
        config { copy(apiKey = "k", headers = mapOf("Authorization" to "x")) },
    )
    assertInvalid("not a valid header name", config { copy(headers = mapOf("Bad Name" to "x")) })
    assertInvalid("line break", config { copy(headers = mapOf("X-A" to "a\r\nX-B: b")) })
    assertInvalid("auth.tokenUrl", config { copy(auth = oauth { copy(tokenUrl = "not a url") }) })
    assertInvalid("auth.clientId", config { copy(auth = oauth { copy(clientId = "") }) })
    assertInvalid(
        "auth.refreshToken is required",
        config { copy(auth = oauth { copy(grantType = GrantType.REFRESH_TOKEN) }) },
    )
  }

  @Test
  fun anAuthorizationHeaderIsAllowedWithoutAnotherAuth() {
    GenericHttpProvider(config { copy(headers = mapOf("Authorization" to "Token abc")) })
  }

  @Test
  fun resolvesEndpoints() {
    val base = URI("https://c.example/api/?tenant=acme&v=1")
    assertEquals(
        "https://c.example/api/track?tenant=acme&v=1",
        resolveEndpoint("e", base, "/track").toString(),
    )
    assertEquals(
        "https://c.example/api/v1/t?tenant=acme&v=1",
        resolveEndpoint("e", base, "v1/t").toString(),
    )
    assertEquals(
        "https://c.example/api/t?tenant=acme&v=2&x=a+b",
        resolveEndpoint("e", base, "/t?v=2&x=a%20b").toString(),
    )
    assertEquals(
        "https://other.example/m?k=1",
        resolveEndpoint("e", base, "https://other.example/m?k=1").toString(),
    )
  }

  // --- sending -------------------------------------------------------------------------------

  @Test
  fun sendsOneRequestPerOperationInOrder() = runTest {
    val p = GenericHttpProvider(config())
    p.alias(AliasMessage("a", time, "u2", "u1"))
    p.track(track())
    p.page(PageMessage("p", time, "u1", "", "Home", emptyMap()))
    p.group(GroupMessage("g", time, "u1", "", "acme", emptyMap()))
    p.identify(IdentifyMessage("i", time, "u1", "", emptyMap()))
    p.flush()
    assertEquals(
        listOf("/track", "/identify", "/group", "/page", "/alias"),
        requests.map { it.path },
    )
    assertTrue(requests.all { it.headers["content-type"] == "application/json" })
    assertEquals(
        1,
        Json.parseToJsonElement(requests[0].body).jsonObject.getValue("batch").jsonArray.size,
    )
  }

  @Test
  fun splitsBatchesByBatchSize() = runTest {
    val p =
        GenericHttpProvider(
            config { copy(providerConfig = providerConfig.copy(batchSize = 2)) },
        )
    repeat(5) { p.track(track("e$it")) }
    p.flush()
    assertEquals(
        listOf(2, 2, 1),
        requests.map {
          Json.parseToJsonElement(it.body).jsonObject.getValue("batch").jsonArray.size
        },
    )
  }

  @Test
  fun singleEventModeSendsBareObjects() = runTest {
    val p = GenericHttpProvider(config { copy(singleEvent = true) })
    p.track(track("a"))
    p.track(track("b"))
    p.flush()
    assertEquals(
        listOf("a", "b"),
        requests.map {
          Json.parseToJsonElement(it.body).jsonObject.getValue("event_name").jsonPrimitive.content
        },
    )
  }

  @Test
  fun sendsTheApiKeyAsIs() = runTest {
    val p = GenericHttpProvider(config { copy(apiKey = "Token abc") })
    p.track(track())
    p.flush()
    assertEquals("Token abc", requests.single().headers["authorization"])
  }

  @Test
  fun retriesServerErrorsAndRateLimits() = runTest {
    val n = AtomicInteger()
    handler = { if (n.incrementAndGet() < 3) Reply(if (n.get() == 1) 503 else 429) else Reply(202) }
    val p = GenericHttpProvider(config(retries = 3))
    p.track(track())
    p.flush()
    assertEquals(3, requests.size)
  }

  @Test
  fun doesNotRetryAClientError() = runTest {
    handler = { Reply(400) }
    val p = GenericHttpProvider(config(retries = 3))
    p.track(track())
    val e = assertFailsWith<HttpStatusException> { p.flush() }
    assertEquals(400, e.status)
    assertEquals(1, requests.size)
  }

  @Test
  fun doesNotFollowRedirects() = runTest {
    handler = {
      if (it.path == "/track") Reply(307, headers = mapOf("Location" to "$url/elsewhere"))
      else Reply(200)
    }
    val p = GenericHttpProvider(config { copy(apiKey = "secret-key") })
    p.track(track())
    val e = assertFailsWith<HttpStatusException> { p.flush() }
    assertContains(e.message.orEmpty(), "redirects are not followed")
    assertEquals(listOf("/track"), requests.map { it.path })
  }

  @Test
  fun sendsEveryOperationAndReportsEachFailure() = runTest {
    handler = { if (it.path == "/track" || it.path == "/alias") Reply(500) else Reply(200) }
    val p = GenericHttpProvider(config())
    p.track(track())
    p.identify(IdentifyMessage("i", time, "u1", "", emptyMap()))
    p.alias(AliasMessage("a", time, "u2", "u1"))
    val e = assertFailsWith<IOException> { p.flush() }
    assertEquals(listOf("/track", "/identify", "/alias"), requests.map { it.path })
    assertContains(e.message.orEmpty(), "2 requests failed")
    assertEquals(2, e.suppressed.size)
  }

  @Test
  fun aFailedTimedFlushDoesNotStopTheTimer() = runBlocking {
    val n = AtomicInteger()
    handler = { if (n.incrementAndGet() == 1) Reply(500) else Reply(200) }
    val p =
        GenericHttpProvider(
            config { copy(providerConfig = providerConfig.copy(flushIntervalMs = 50)) },
        )
    p.track(track("a"))
    delay(200)
    p.track(track("b"))
    delay(200)
    // Counted before shutdown, which would send "b" itself.
    assertEquals(2, requests.size)
    p.shutdown()
  }

  // --- tokens --------------------------------------------------------------------------------

  @Test
  fun fetchesATokenOnceAndReusesIt() = runTest {
    handler = { if (it.path == "/oauth/token") tokenReply() else Reply(200) }
    val p = GenericHttpProvider(config { copy(auth = oauth()) })
    p.track(track("a"))
    p.flush()
    p.track(track("b"))
    p.flush()
    assertEquals(listOf("/oauth/token", "/track", "/track"), requests.map { it.path })
    assertTrue(eventRequests().all { it.headers["authorization"] == "Bearer access-1" })
  }

  @Test
  fun refreshesAndResendsOnceOn401() = runTest {
    handler = {
      when {
        it.path == "/oauth/token" -> tokenReply()
        it.headers["authorization"] == "Bearer access-1" ->
            Reply(401, headers = mapOf("WWW-Authenticate" to "Bearer"))
        else -> Reply(200)
      }
    }
    val p = GenericHttpProvider(config { copy(auth = oauth()) })
    p.track(track())
    p.flush()
    assertEquals(
        listOf("/oauth/token", "/track", "/oauth/token", "/track"),
        requests.map { it.path },
    )
    assertEquals("Bearer access-2", requests.last().headers["authorization"])
  }

  @Test
  fun aSecond401FailsAndDropsTheToken() = runTest {
    handler = { if (it.path == "/oauth/token") tokenReply() else Reply(401) }
    val p = GenericHttpProvider(config { copy(auth = oauth()) })
    p.track(track("a"))
    val e = assertFailsWith<HttpStatusException> { p.flush() }
    assertEquals(401, e.status)
    handler = { if (it.path == "/oauth/token") tokenReply() else Reply(200) }
    p.track(track("b"))
    p.flush()
    assertEquals("Bearer access-3", requests.last().headers["authorization"])
  }

  @Test
  fun refreshesBeforeTheTokenExpires() {
    val start = Instant.parse("2026-01-01T00:00:00Z")
    assertEquals(start.plusSeconds(3540), refreshTime(start, start.plusSeconds(3600)))
    assertEquals(start.plusSeconds(90), refreshTime(start, start.plusSeconds(100)))
    assertNull(refreshTime(start, null))

    var now = start
    val fetches = AtomicInteger()
    val cache =
        TokenCache({ Token("t${fetches.incrementAndGet()}", start.plusSeconds(100)) }, { now })
    runBlocking {
      assertEquals("t1", cache.get())
      now = start.plusSeconds(89)
      assertEquals("t1", cache.get())
      now = start.plusSeconds(90)
      assertEquals("t2", cache.get())
    }
  }

  @Test
  fun concurrentCallersShareOneRefresh() = runBlocking {
    val fetches = AtomicInteger()
    val cache =
        TokenCache({
          delay(50)
          Token("t${fetches.incrementAndGet()}")
        })
    val tokens = (1..10).map { async { cache.get() } }.awaitAll()
    assertEquals(1, fetches.get())
    assertEquals(setOf("t1"), tokens.toSet())
    cache.invalidate("stale")
    assertEquals("t1", cache.get())
    cache.invalidate("t1")
    assertEquals("t2", cache.get())
  }

  @Test
  fun usesARotatedRefreshToken() = runTest {
    val seen = mutableListOf<String>()
    handler = {
      if (it.path == "/oauth/token") tokenReply(refreshToken = "refresh-${issued.get() + 2}")
      else Reply(401)
    }
    val p =
        GenericHttpProvider(
            config {
              copy(
                  auth =
                      oauth {
                        copy(
                            grantType = GrantType.REFRESH_TOKEN,
                            refreshToken = "refresh-1",
                            onRefreshToken = { seen += it },
                        )
                      },
              )
            },
        )
    p.track(track())
    assertFailsWith<HttpStatusException> { p.flush() }
    val forms = requests.filter { it.path == "/oauth/token" }.map { it.body }
    assertContains(forms[0], "refresh_token=refresh-1")
    assertContains(forms[1], "refresh_token=refresh-2")
    assertEquals(listOf("refresh-2", "refresh-3"), seen)
  }

  @Test
  fun retriesTheTokenEndpoint() = runTest {
    val n = AtomicInteger()
    handler = {
      if (it.path == "/oauth/token") (if (n.incrementAndGet() == 1) Reply(503) else tokenReply())
      else Reply(200)
    }
    val p = GenericHttpProvider(config(retries = 2) { copy(auth = oauth()) })
    p.track(track())
    p.flush()
    assertEquals(listOf("/oauth/token", "/oauth/token", "/track"), requests.map { it.path })
  }

  @Test
  fun reportsATokenErrorWithoutSecrets() = runTest {
    handler = {
      Reply(
          400,
          """{"error":"invalid_client","error_description":"bad secret-1"}""",
          mapOf("Content-Type" to "application/json"),
      )
    }
    val p = GenericHttpProvider(config { copy(auth = oauth()) })
    p.track(track())
    val e = assertFailsWith<IOException> { p.flush() }
    assertContains(e.message.orEmpty(), "HTTP 400: invalid_client")
    assertEquals(emptyList(), eventRequests())
  }

  @Test
  fun usesAnAppTokenSource() = runTest {
    val p = GenericHttpProvider(config { copy(tokenSource = { Token("mine") }) })
    p.track(track())
    p.flush()
    assertEquals("Bearer mine", requests.single().headers["authorization"])
  }

  // --- the rest ------------------------------------------------------------------------------

  @Test
  fun redactsSecretsInToString() {
    val p =
        GenericHttpProvider(
            config {
              copy(
                  baseUrl = "https://user:pw@c.example/api?sig=s3cret",
                  headers = mapOf("X-Api-Token" to "header-secret"),
                  auth =
                      oauth {
                        copy(
                            refreshToken = "refresh-secret",
                            params = mapOf("audience" to "aud-secret"),
                        )
                      },
              )
            },
        )
    val s = p.toString()
    for (secret in
        listOf("pw", "s3cret", "header-secret", "secret-1", "refresh-secret", "aud-secret")) {
      assertFalse(secret in s, "$secret in $s")
    }
    assertContains(s, "https://redacted@c.example/api?sig=redacted")
    assertEquals("Token(accessToken=[redacted], expiresAt=null)", Token("t").toString())
  }

  @Test
  fun movesUrlCredentialsToBasicAuth() = runTest {
    val p = GenericHttpProvider(config { copy(baseUrl = url.replace("://", "://user:p%40ss@")) })
    p.track(track())
    p.flush()
    assertEquals(
        "Basic " + java.util.Base64.getEncoder().encodeToString("user:p@ss".toByteArray()),
        requests.single().headers["authorization"],
    )
  }

  @Test
  fun rateLimitsWithABurst() = runBlocking {
    val limiter = RateLimiter(requestsPerSecond = 10, burstSize = 2)
    val start = System.nanoTime()
    repeat(4) { limiter.acquire() }
    val ms = (System.nanoTime() - start) / 1_000_000
    assertTrue(ms in 150..1000, "took $ms ms")
  }

  @Test
  fun encodesLikeGo() {
    assertEquals(
        """{"s":"<&>\u2028","t":"2026-01-01T12:00:00.123Z"}""".replace("\u2028", "\\u2028"),
        encode(
            buildJsonObject {
              put("s", "<&>\u2028")
              put("t", timestamp(time))
            },
        ),
    )
    // Go's url.QueryEscape: a space is '+', '*' is escaped and '~' is not.
    assertEquals("a+b%2A~%2F%C3%A9", formEscape("a b*~/\u00e9"))
    assertEquals("a=1&b=x+y", formEncode(mapOf("b" to "x y", "a" to "1")))
  }
}
