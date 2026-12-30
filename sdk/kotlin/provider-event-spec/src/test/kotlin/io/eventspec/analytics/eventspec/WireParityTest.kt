package io.eventspec.analytics.eventspec

import com.sun.net.httpserver.HttpServer
import io.eventspec.analytics.*
import java.io.File
import java.math.BigDecimal
import java.net.InetSocketAddress
import java.time.Instant
import java.util.Collections
import kotlin.test.*
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.*

// Sends the same inputs as provider/event-spec/wire_golden_test.go through a real HTTP server
// and compares each request body with the one the Go provider sent, stored in
// provider/event-spec/testdata/wire_bodies.json. Keep the inputs here and there in step.
class WireParityTest {

  private data class Captured(val path: String, val body: String)

  private lateinit var server: HttpServer
  private val requests = Collections.synchronizedList(mutableListOf<Captured>())
  private lateinit var provider: EventSpecProvider

  private val golden: JsonObject by lazy {
    val path =
        System.getProperty("eventspec.wireBodies")
            ?: fail("system property eventspec.wireBodies is not set (see build.gradle.kts)")
    Json.parseToJsonElement(File(path).readText()).jsonObject
  }

  @BeforeTest
  fun start() {
    server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.createContext("/") { ex ->
      requests += Captured(ex.requestURI.path, ex.requestBody.readBytes().toString(Charsets.UTF_8))
      ex.sendResponseHeaders(202, -1)
      ex.close()
    }
    server.start()
    provider =
        EventSpecProvider(
            EventSpecConfig(
                baseUrl = "http://127.0.0.1:${server.address.port}",
                apiKey = "k",
                source = "android-app",
                providerConfig = ProviderConfig(retryConfig = RetryConfig(maxRetries = 0)),
            ),
        )
  }

  @AfterTest
  fun stop() {
    server.stop(0)
  }

  private val time = Instant.parse("2026-01-01T12:00:00.123Z")
  private val long = "é".repeat(1500)

  private fun allTypes(): Map<String, Any?> =
      mapOf(
          "button" to "signup",
          "count" to 3,
          "big" to 9007199254740993L,
          "price" to 9.5,
          "ok" to true,
          "none" to null,
          "list" to listOf("x", "y"),
          "nested" to mapOf("tags" to listOf("a", 1, false), "depth" to mapOf("x" to 1)),
          "long" to long,
      )

  @Suppress("UNCHECKED_CAST")
  private fun context() =
      MessageContext(
          ipAddress = "1.2.3.4",
          userAgent = "UA/1.0",
          locale = "en-US",
          timezone = "Europe/Belgrade",
          library = mapOf("name" to "event-spec", "version" to "1.0.0"),
          app = mapOf("name" to "Shop", "version" to "2.1.0", "build" to "210"),
          device = mapOf("model" to "Pixel 9", "manufacturer" to "Google"),
          os = mapOf("name" to "Android", "version" to "16"),
          network = mapOf("wifi" to true, "carrier" to "Telenor"),
          screen = mapOf("width" to 1080, "height" to 2400, "density" to 2.75),
          extra =
              mapOf(
                  "session_id" to "sess-abc",
                  "build" to 42,
                  "beta" to true,
                  "flags" to mapOf("dark" to true),
                  "ids" to listOf(1, 2),
                  // MessageContext.extra is Map<String, Any>, so a null needs a cast to get in.
                  "none" to (null as Any?),
              )
                  as Map<String, Any>,
      )

  // lastBody is the body of the last batch, after sending what is queued.
  private suspend fun lastBody(): JsonObject {
    provider.flush()
    return Json.parseToJsonElement(requests.last { it.path == "/v1/batch" }.body).jsonObject
  }

  private suspend fun lastEvent(): JsonObject = lastBody()["events"]!!.jsonArray.single().jsonObject

  private suspend fun assertMatchesGo(case: String) {
    val want = golden[case] ?: fail("no '$case' body in wire_bodies.json")
    val got = if (case == "flush") Json.parseToJsonElement(requests.last().body) else lastBody()
    assertEquals(normalize(want), normalize(got), "$case body differs from the Go provider's")
  }

  // ── bodies match the Go provider ──────────────────────────────────────────

  @Test
  fun `track body matches Go`() = runTest {
    provider.track(
        TrackMessage("m1", time, "Button Clicked", allTypes(), "user-42", "anon-99", context()),
    )
    assertMatchesGo("track")
  }

  @Test
  fun `bare track body matches Go`() = runTest {
    provider.track(TrackMessage("m2", time.plusSeconds(1), "Bare", emptyMap(), "", ""))
    assertMatchesGo("track_bare")
  }

  @Test
  fun `identify body matches Go`() = runTest {
    provider.identify(IdentifyMessage("m3", time, "user-1", "anon-1", allTypes(), context()))
    assertMatchesGo("identify")
  }

  @Test
  fun `group body matches Go`() = runTest {
    provider.group(GroupMessage("m4", time, "user-1", "anon-1", "acme-corp", allTypes(), context()))
    assertMatchesGo("group")
  }

  @Test
  fun `page body matches Go`() = runTest {
    provider.page(PageMessage("m5", time, "", "anon-1", "Home", allTypes(), context()))
    assertMatchesGo("page")
  }

  @Test
  fun `alias body matches Go`() = runTest {
    provider.alias(AliasMessage("m6", time, "user-new", "anon-old", context()))
    assertMatchesGo("alias")
  }

  @Test
  fun `flush body matches Go`() = runTest {
    provider.flush()
    assertEquals("/v1/flush", requests.last().path)
    assertMatchesGo("flush")
  }

  // ── value by value ────────────────────────────────────────────────────────

  private fun assertTyped(values: JsonObject) {
    assertEquals(JsonPrimitive("signup"), values["button"])
    assertNumber("3", values["count"])
    assertNumber("9007199254740993", values["big"])
    assertNumber("9.5", values["price"])
    assertEquals(JsonPrimitive(true), values["ok"])
    assertEquals(JsonNull, values["none"])
    assertEquals(JsonArray(listOf(JsonPrimitive("x"), JsonPrimitive("y"))), values["list"])
    val nested = assertIs<JsonObject>(values["nested"])
    assertEquals(
        JsonArray(listOf(JsonPrimitive("a"), JsonPrimitive(1), JsonPrimitive(false))),
        nested["tags"],
    )
    assertEquals(JsonObject(mapOf("x" to JsonPrimitive(1))), nested["depth"])
    // Not truncated: the 1024-code-point limit is Amplitude's, not the server's.
    assertEquals(long, values["long"]?.jsonPrimitive?.content)
  }

  private fun assertTypedAttributes(body: JsonObject) {
    val attrs = body["context"]!!.jsonObject["attributes"]!!.jsonObject
    assertEquals(JsonPrimitive("UA/1.0"), attrs["user_agent"])
    assertEquals(JsonPrimitive("1.2.3.4"), attrs["ip_address"])
    assertEquals(JsonPrimitive("sess-abc"), attrs["session_id"])
    assertNumber("42", attrs["build"])
    assertEquals(JsonPrimitive(true), attrs["beta"])
    assertEquals(JsonObject(mapOf("dark" to JsonPrimitive(true))), attrs["flags"])
    assertEquals(JsonArray(listOf(JsonPrimitive(1), JsonPrimitive(2))), attrs["ids"])
    assertEquals(JsonNull, attrs["none"])
  }

  @Test
  fun `track keeps every property and attribute type`() = runTest {
    provider.track(TrackMessage("m1", time, "Typed", allTypes(), "u", "", context()))
    val body = lastEvent()
    assertTyped(body["properties"]!!.jsonObject)
    assertTypedAttributes(body)
  }

  @Test
  fun `identify group and page keep every value type`() = runTest {
    provider.identify(IdentifyMessage("m3", time, "u", "", allTypes(), context()))
    assertTyped(lastEvent()["traits"]!!.jsonObject)
    assertTypedAttributes(lastEvent())

    provider.group(GroupMessage("m4", time, "u", "", "g", allTypes(), context()))
    assertTyped(lastEvent()["traits"]!!.jsonObject)
    assertTypedAttributes(lastEvent())

    provider.page(PageMessage("m5", time, "u", "", "Home", allTypes(), context()))
    assertTyped(lastEvent()["properties"]!!.jsonObject)
    assertTypedAttributes(lastEvent())
  }

  @Test
  fun `other collection types become arrays`() = runTest {
    val props =
        mapOf<String, Any?>(
            "set" to linkedSetOf("a", "b"),
            "array" to arrayOf<Any>(1, "two"),
            "ints" to intArrayOf(1, 2),
        )
    provider.track(TrackMessage("m7", time, "Collections", props, "u", ""))
    val out = lastEvent()["properties"]!!.jsonObject
    assertEquals(JsonArray(listOf(JsonPrimitive("a"), JsonPrimitive("b"))), out["set"])
    assertEquals(JsonArray(listOf(JsonPrimitive(1), JsonPrimitive("two"))), out["array"])
    assertEquals(JsonArray(listOf(JsonPrimitive(1), JsonPrimitive(2))), out["ints"])
  }

  // ── values JSON cannot represent ──────────────────────────────────────────

  @Test
  fun `non-finite numbers are rejected before anything is sent`() = runTest {
    val cases =
        listOf<Pair<Map<String, Any?>, String>>(
            mapOf("ratio" to Double.NaN) to "properties.ratio",
            mapOf("n" to mapOf("x" to Double.POSITIVE_INFINITY)) to "properties.n.x",
            mapOf("l" to listOf(1, Float.NEGATIVE_INFINITY)) to "properties.l[1]",
        )
    for ((props, path) in cases) {
      val e =
          assertFailsWith<UnencodableValueException> {
            provider.track(TrackMessage("m8", time, "Bad", props, "u", ""))
          }
      assertEquals(path, e.path)
    }
    val e =
        assertFailsWith<UnencodableValueException> {
          provider.identify(
              IdentifyMessage(
                  "m9",
                  time,
                  "u",
                  "",
                  emptyMap(),
                  MessageContext(extra = mapOf("score" to Double.NaN)),
              ),
          )
        }
    assertEquals("context.extra.score", e.path)
    assertTrue(requests.isEmpty(), "no request may be sent for an unencodable value")
  }

  private fun assertNumber(expected: String, actual: JsonElement?) {
    val p = assertIs<JsonPrimitive>(actual)
    assertFalse(p.isString, "expected a JSON number, got the string \"${p.content}\"")
    assertEquals(BigDecimal(expected).compareTo(BigDecimal(p.content)), 0, p.content)
  }

  // normalize compares numbers by value (Go writes 3 where a Kotlin Double would write 3.0) and
  // keeps strings apart from other literals.
  private fun normalize(e: JsonElement): Any? =
      when (e) {
        JsonNull -> null
        is JsonObject -> e.mapValues { normalize(it.value) }
        is JsonArray -> e.map { normalize(it) }
        is JsonPrimitive ->
            when {
              e.isString -> "string:" + e.content
              e.booleanOrNull != null -> e.boolean
              else -> BigDecimal(e.content).stripTrailingZeros()
            }
      }
}
