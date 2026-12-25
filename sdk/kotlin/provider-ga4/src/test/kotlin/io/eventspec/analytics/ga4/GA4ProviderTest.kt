package io.eventspec.analytics.ga4

import com.sun.net.httpserver.HttpServer
import io.eventspec.analytics.*
import java.io.IOException
import java.net.InetSocketAddress
import java.time.Instant
import java.util.Collections
import kotlin.test.*
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.*

class GA4ProviderTest {
  private class Req(val path: String, val query: String, val body: String)

  private lateinit var server: HttpServer
  private lateinit var url: String
  private val requests = Collections.synchronizedList(mutableListOf<Req>())
  private val responses = Collections.synchronizedList(mutableListOf<Pair<Int, String>>())

  @BeforeTest
  fun start() {
    server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.createContext("/") { ex ->
      requests +=
          Req(
              ex.requestURI.rawPath,
              ex.requestURI.rawQuery.orEmpty(),
              ex.requestBody.readBytes().toString(Charsets.UTF_8),
          )
      val (status, body) =
          synchronized(responses) { if (responses.isEmpty()) 204 to "" else responses.removeAt(0) }
      if (status in 300..399) ex.responseHeaders.add("Location", "/elsewhere")
      val bytes = body.toByteArray()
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
  private val secret = "api-secret-1"

  private fun config(edit: GA4Config.() -> GA4Config = { this }) =
      GA4Config(
              apiKey = secret,
              measurementId = "G-TEST",
              providerConfig =
                  ProviderConfig(
                      flushIntervalMs = 0,
                      proxyMode = ProxyMode.REVERSE_PROXY,
                      proxyUrl = url,
                      retryConfig =
                          RetryConfig(initialBackoffMs = 1, maxBackoffMs = 1, jitter = false),
                  ),
          )
          .edit()

  private fun track(
      name: String,
      props: Map<String, Any?> = emptyMap(),
      anonymousId: String = "client-1",
  ) = TrackMessage("m", time, name, props, "", anonymousId)

  private fun identifyMsg(
      traits: Map<String, Any?>,
      userId: String = "u",
      anonymousId: String = "",
  ) = IdentifyMessage("m", time, userId, anonymousId, traits)

  private fun body(i: Int = 0) = Json.parseToJsonElement(requests[i].body).jsonObject

  private fun params(i: Int = 0) =
      body(i).getValue("events").jsonArray[0].jsonObject.getValue("params").jsonObject

  @Test
  fun rejectsAnInvalidConfiguration() {
    for ((edit, message) in
        listOf<Pair<(GA4Config) -> GA4Config, String>>(
            { c: GA4Config -> c.copy(apiKey = "") } to "apiKey is required",
            { c: GA4Config ->
              c.copy(measurementId = "")
            } to "measurementId (a web data stream) or firebaseAppId",
            { c: GA4Config -> c.copy(firebaseAppId = "1:2:android:3") } to "not both",
        )) {
      val e = assertFailsWith<IllegalArgumentException> { GA4Provider(edit(config())) }
      assertContains(e.message.orEmpty(), message)
    }
  }

  @Test
  fun redactsTheSecretAndTheProxyUrl() {
    val p =
        GA4Provider(
            config { copy(providerConfig = providerConfig.copy(proxyUrl = "https://u:pw@proxy")) },
        )
    val s = p.toString()
    assertContains(s, "measurementId=G-TEST")
    assertFalse(secret in s)
    assertFalse("pw@" in s)
    assertFalse(secret in config().toString())
  }

  @Test
  fun reportsItsCapabilities() {
    assertEquals(
        ProviderCapabilities(
            track = true,
            identify = true,
            group = false,
            page = true,
            alias = false,
        ),
        GA4Provider(config()).metadata().capabilities,
    )
    assertFalse(
        GA4Provider(config { copy(disableIdentifyUserProperties = true) })
            .metadata()
            .capabilities
            .identify,
    )
  }

  @Test
  fun sendsToTheStreamAndRegion() = runTest {
    val p = GA4Provider(config(), backgroundScope)
    p.track(track("ok"))
    p.flush()
    assertEquals("/mp/collect", requests[0].path)
    assertEquals("api_secret=api-secret-1&measurement_id=G-TEST", requests[0].query)

    val custom =
        GA4Provider(
            config {
              copy(
                  region = Region.EU,
                  providerConfig =
                      providerConfig.copy(
                          proxyMode = ProxyMode.CUSTOM,
                          proxyUrl = "$url/collect?k=v",
                      ),
              )
            },
            backgroundScope,
        )
    custom.track(track("ok"))
    custom.flush()
    assertEquals("/collect", requests[1].path)
    assertEquals("api_secret=api-secret-1&k=v&measurement_id=G-TEST", requests[1].query)
  }

  @Test
  fun throwsForUnsupportedOperations() = runTest {
    val p = GA4Provider(config(), backgroundScope)
    assertFailsWith<UnsupportedOperationException> {
      p.group(GroupMessage("m", time, "u", "", "g", emptyMap()))
    }
    assertFailsWith<UnsupportedOperationException> { p.alias(AliasMessage("m", time, "u", "p")) }
    val off = GA4Provider(config { copy(disableIdentifyUserProperties = true) }, backgroundScope)
    assertFailsWith<UnsupportedOperationException> {
      off.identify(identifyMsg(mapOf("plan" to "pro")))
    }
  }

  @Test
  fun rejectsWhatGA4Drops() = runTest {
    val p = GA4Provider(config(), backgroundScope)
    val many = (0 until 26).associate { "p$it" to it }
    val cyclic = mutableMapOf<String, Any?>().also { it["self"] = listOf(it) }
    for ((msg, message) in
        listOf(
            track("a".repeat(41)) to "is 41 characters; GA4 takes at most 40",
            track("1abc") to "must start with a letter",
            track("session_start") to "is reserved by GA4",
            track("screen_view") to "only allowed for app data streams",
            track("ok", mapOf("ga_x" to 1)) to "\"ga_x\" is reserved",
            track("ok", mapOf("firebase_conversion" to 1)) to "is reserved",
            track("ok", many) to "has 26 parameters; GA4 takes at most 25",
            track("ok", mapOf("n" to Double.NaN)) to "is not a finite number",
            track("ok", mapOf("t" to time)) to
                "is a Instant; GA4 takes strings, numbers and booleans",
            track("ok", mapOf("o" to mapOf("a" to "x".repeat(100)))) to
                "parameter \"o\" is 108 characters as JSON; GA4 takes at most 100",
            track("ok", mapOf("o" to mapOf("n" to Double.NaN))) to "can't be sent as JSON",
            track("ok", mapOf("items" to mapOf("a" to 1))) to "items parameter is an object",
            track("ok", mapOf("items" to listOf(1.5))) to "items[0] is a number",
            track("ok", mapOf("items" to listOf(mapOf("a" to listOf("x".repeat(100)))))) to
                "items[0].a is 104 characters as JSON",
            track("ok", anonymousId = "") to "needs one as the client_id",
            track(
                "ok",
                (0 until 25).associate { "p$it" to "x".repeat(GA4Config.MAX_REQUEST_BYTES / 25) },
            ) to "a GA4 request must be under 130 kB",
        )) {
      val e = assertFailsWith<IllegalArgumentException>(message) { p.track(msg) }
      assertContains(e.message.orEmpty(), message)
    }
    assertNotNull(cyclic)
    val app =
        GA4Provider(
            config { copy(measurementId = "", firebaseAppId = "1:2:android:3") },
            backgroundScope,
        )
    val e = assertFailsWith<IllegalArgumentException> { app.track(track("ok", anonymousId = "")) }
    assertContains(e.message.orEmpty(), "needs one as the app_instance_id")
  }

  @Test
  fun rejectsTraitsGA4Drops() = runTest {
    val p = GA4Provider(config(), backgroundScope)
    for ((traits, message) in
        listOf(
            mapOf("a".repeat(25) to 1) to "is 25 characters; GA4 takes at most 24",
            mapOf("user_id" to "x") to "is reserved by GA4",
            mapOf("google_x" to "x") to "is reserved by GA4",
            mapOf("plan" to "x".repeat(37)) to "\"plan\" is 37 characters; GA4 takes at most 36",
            mapOf("address" to mapOf("city" to "x".repeat(30))) to "\"address\" is 41 characters",
            (0 until 26).associate { "t$it" to it } to "has 26 user properties",
        )) {
      val e = assertFailsWith<IllegalArgumentException>(message) { p.identify(identifyMsg(traits)) }
      assertContains(e.message.orEmpty(), message)
    }
    val e =
        assertFailsWith<IllegalArgumentException> {
          p.identify(identifyMsg(emptyMap(), userId = ""))
        }
    assertContains(e.message.orEmpty(), "neither a user ID nor an anonymous ID")
  }

  @Test
  fun sendsNestedValuesAsJson() = runTest {
    val p = GA4Provider(config(), backgroundScope)
    p.identify(
        identifyMsg(
            mapOf("opt_in" to true, "tags" to listOf("a", "b"), "plan" to "pro"),
            userId = "",
            anonymousId = "client-1",
        ),
    )
    p.track(
        track(
            "checkout",
            mapOf(
                "address" to mapOf("zip" to "11000", "city" to "Belgrade", "html" to "<&>"),
                "arr" to intArrayOf(1, 2),
                "json" to
                    buildJsonObject {
                      put("b", 1.0)
                      put("a", "x")
                    },
                "items" to listOf(mapOf("item_id" to "a", "dims" to mapOf("w" to 2, "h" to 1))),
            ),
        ),
    )
    p.flush()
    val got = params()
    assertEquals("{\"city\":\"Belgrade\",\"html\":\"<&>\",\"zip\":\"11000\"}", got.str("address"))
    assertEquals("[1,2]", got.str("arr"))
    assertEquals("{\"a\":\"x\",\"b\":1}", got.str("json"))
    assertEquals("{\"h\":1,\"w\":2}", got.getValue("items").jsonArray[0].jsonObject.str("dims"))
    val props = body().getValue("user_properties").jsonObject
    assertEquals("true", props.getValue("opt_in").jsonObject.str("value"))
    assertEquals("[\"a\",\"b\"]", props.getValue("tags").jsonObject.str("value"))
  }

  @Test
  fun allowsLongerJsonFor360() = runTest {
    val long = mapOf("o" to mapOf("a" to "x".repeat(200)))
    assertFailsWith<IllegalArgumentException> {
      GA4Provider(config(), backgroundScope).track(track("ok", long))
    }
    val p360 = GA4Provider(config { copy(analytics360 = true) }, backgroundScope)
    p360.track(track("ok", long))
    val e =
        assertFailsWith<IllegalArgumentException> {
          p360.track(track("ok", mapOf("o" to mapOf("a" to "x".repeat(500)))))
        }
    assertContains(e.message.orEmpty(), "at most 500")
  }

  @Test
  fun writesNumbersAsGoDoes() {
    val cases =
        listOf<Pair<Any, String>>(
            3.0 to "3",
            1e21 to "1e+21",
            1e20 to "100000000000000000000",
            1e-7 to "1e-7",
            1.5e-7 to "1.5e-7",
            1e-6 to "0.000001",
            -2.5e22 to "-2.5e+22",
            0.1 to "0.1",
            -0.0 to "-0",
            0.1f to "0.1",
            9007199254740993L to "9007199254740993",
        )
    for ((v, want) in cases) assertEquals(want, encode(v), "$v")
    assertEquals(
        "\"a\\u2028\\u0001\\b\\f\\uFFFD\"".replace("\\uFFFD", "\uFFFD"),
        encode("a\u2028\u0001\b\u000c\ud800"),
    )
  }

  @Test
  fun retriesThrottlingAndServerErrors() = runTest {
    responses += listOf(429 to "", 500 to "", 503 to "")
    val p = GA4Provider(config(), backgroundScope)
    p.track(track("ok"))
    p.flush()
    assertEquals(4, requests.size)
    assertEquals(1, requests.map { it.body }.toSet().size)
  }

  @Test
  fun failsOther4xxWithoutRetryingOrNamingTheSecret() = runTest {
    responses += 400 to ""
    val p = GA4Provider(config(), backgroundScope)
    p.track(track("ok"))
    val e = assertFailsWith<HttpStatusException> { p.flush() }
    assertEquals("ga4: 1 event to www.google-analytics.com: HTTP 400", e.message)
    assertEquals(1, requests.size)
  }

  @Test
  fun doesNotFollowRedirects() = runTest {
    responses += 302 to ""
    val p = GA4Provider(config(), backgroundScope)
    p.track(track("ok"))
    val e = assertFailsWith<HttpStatusException> { p.flush() }
    assertContains(e.message.orEmpty(), "HTTP 302: redirects are not followed")
    assertEquals(1, requests.size)
  }

  @Test
  fun keepsTheSecretOutOfANetworkError() = runTest {
    val p =
        GA4Provider(
            config {
              copy(
                  providerConfig =
                      providerConfig.copy(
                          proxyUrl = "http://127.0.0.1:1",
                          retryConfig = RetryConfig(maxRetries = 0),
                      ),
              )
            },
            backgroundScope,
        )
    p.track(track("ok"))
    val e = assertFailsWith<IOException> { p.flush() }
    assertContains(e.message.orEmpty(), "request failed")
    assertFalse(secret in e.toString())
  }

  @Test
  fun failsOnValidationMessagesInDebugMode() = runTest {
    responses +=
        200 to
            """{"validationMessages":[{"fieldPath":"events[0].name","description":"bad","validationCode":"NAME_INVALID"}]}"""
    val p = GA4Provider(config { copy(debug = true) }, backgroundScope)
    p.track(track("ok"))
    val e = assertFailsWith<IOException> { p.flush() }
    assertContains(
        e.message.orEmpty(),
        "the validation server reports events[0].name: NAME_INVALID: bad",
    )
    assertEquals("/debug/mp/collect", requests[0].path)
  }

  @Test
  fun attemptsEveryRequestOfAFlush() = runTest {
    responses += listOf(400 to "", 400 to "")
    val p = GA4Provider(config(), backgroundScope)
    p.track(track("a", anonymousId = "c1"))
    p.track(track("b", anonymousId = "c2"))
    val e = assertFailsWith<IOException> { p.flush() }
    assertContains(e.message.orEmpty(), "ga4: 2 requests failed")
    assertEquals(2, e.suppressed.size)
    assertEquals(2, requests.size)
  }

  @Test
  fun sendsTheIpAddressAsIpOverride() = runTest {
    val p = GA4Provider(config(), backgroundScope)
    p.track(track("ok").copy(context = MessageContext(ipAddress = "9.9.9.9")))
    p.flush()
    assertEquals("9.9.9.9", body().str("ip_override"))
  }

  @Test
  fun forgetsTheUserSeenLongestAgo() {
    val u = Users(2)
    u.merge("a", mapOf("x" to 1))
    u.merge("b", mapOf("x" to 2))
    u.get("a")
    u.merge("c", mapOf("x" to 3))
    assertNull(u.get("b"))
    assertEquals(mapOf("x" to 1), u.get("a"))
    assertEquals(2, u.size)
  }

  private fun JsonObject.str(key: String) = getValue(key).jsonPrimitive.content
}
