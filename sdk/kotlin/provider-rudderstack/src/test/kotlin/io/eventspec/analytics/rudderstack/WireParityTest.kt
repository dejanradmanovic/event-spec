package io.eventspec.analytics.rudderstack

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

// The requests match the Go provider's.
//
// The Go provider records its requests for the inputs below in
// provider/rudderstack/testdata/wire_bodies.json (provider/rudderstack/wire_golden_test.go builds
// the same
// inputs). Change both together.
//
// Method, path and the Authorization and Content-Type headers are compared exactly. JSON is
// compared by value: Go writes object keys sorted and 3.0 as 3, so the same value can be spelled
// differently.
class WireParityTest {
  private data class Recorded(
      val method: String,
      val url: String,
      val headers: Map<String, String>,
      val body: String,
  )

  private lateinit var server: HttpServer
  private lateinit var baseUrl: String
  private val recorded = Collections.synchronizedList(mutableListOf<Recorded>())

  private val golden: JsonObject by lazy {
    val path =
        System.getProperty("eventspec.wireBodies")
            ?: fail("system property eventspec.wireBodies is not set (see build.gradle.kts)")
    Json.parseToJsonElement(File(path).readText()).jsonObject
  }

  // The headers the contract sets; the rest are the HTTP client's own.
  private val wireHeaders = listOf("authorization", "content-type")

  @BeforeTest
  fun start() {
    server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.createContext("/") { ex ->
      val all = ex.requestHeaders.map { (k, v) -> k.lowercase() to v.joinToString(", ") }.toMap()
      val headers = linkedMapOf<String, String>()
      for (name in wireHeaders) all[name]?.let { headers[name] = it }
      val body = ex.requestBody.readBytes().toString(Charsets.UTF_8)
      val uri = ex.requestURI.rawPath + (ex.requestURI.rawQuery?.let { "?$it" } ?: "")
      recorded += Recorded(ex.requestMethod, uri, headers, body)
      val bytes = """{"success":true}""".toByteArray()
      ex.sendResponseHeaders(200, bytes.size.toLong())
      ex.responseBody.use { it.write(bytes) }
      ex.close()
    }
    server.start()
    baseUrl = "http://127.0.0.1:${server.address.port}"
  }

  @AfterTest
  fun stop() {
    server.stop(0)
  }

  private val time = Instant.parse("2026-01-01T12:00:00.123Z")
  // The clock the provider reads for sentAt.
  private val wireNow = Instant.parse("2026-01-01T12:00:05.000Z")

  private fun properties(): Map<String, Any?> =
      mapOf(
          "string" to "signup",
          "int" to 3,
          "big" to 9007199254740993L,
          "whole" to 3.0,
          "fraction" to 9.5,
          "tenth" to 0.1,
          "huge" to 1e21,
          "tiny" to 1e-7,
          "negzero" to -0.0,
          "true" to true,
          "false" to false,
          "none" to null,
          "html" to "<a href=\"x\">&</a>",
          "controls" to "tab\tnl\ncr\r\u0001\u001f\u007f\u2028\u2029",
          "unicode" to "\u00e9\ud83d\ude00",
          "list" to listOf("x", 1, 2.5, false, null),
          "nested" to mapOf("z" to mapOf("deep" to "b"), "a" to emptyList<Any>()),
          "empty" to emptyMap<String, Any>(),
      )

  private fun context() =
      MessageContext(
          library = mapOf("name" to "event-spec", "version" to "1.0.0"),
          app =
              mapOf(
                  "name" to "Shop",
                  "version" to "2.1.0",
                  "build" to "42",
                  "namespace" to "com.example.shop",
              ),
          device =
              mapOf(
                  "manufacturer" to "Google",
                  "model" to "Pixel 9",
                  "name" to "pixel",
                  "type" to "Mobile",
              ),
          os = mapOf("name" to "Android", "version" to "15"),
          network = mapOf("wifi" to true, "cellular" to false, "carrier" to "Carrier"),
          screen = mapOf("width" to 1080, "height" to 2400),
          locale = "en-US",
          timezone = "Europe/Belgrade",
          userAgent = "UA/1.0",
          ipAddress = "1.2.3.4",
          extra =
              mapOf(
                  "campaign" to mapOf("source" to "newsletter"),
                  "locale" to "context must not override a collected key",
              ),
      )

  private suspend fun RudderStackProvider.trackMinimal() =
      track(TrackMessage("msg-2", time, "Session Started", emptyMap(), "", "anon-1"))

  private suspend fun RudderStackProvider.batch() {
    for ((i, name) in listOf("First", "Second", "Third").withIndex()) {
      track(
          TrackMessage(
              "batch-$name",
              time.plusMillis(i.toLong()),
              name,
              mapOf("index" to i),
              "user-1",
              "",
          ),
      )
    }
  }

  private fun cases():
      List<
          Triple<
              String,
              (RudderStackConfig) -> RudderStackConfig,
              suspend (RudderStackProvider) -> Unit,
          >,
      > {
    val none: (RudderStackConfig) -> RudderStackConfig = { it }
    return listOf(
        Triple("track_all_types", none) { p ->
          p.track(
              TrackMessage(
                  "msg-1",
                  time,
                  "Product Viewed",
                  properties(),
                  "user-42",
                  "anon-99",
                  context(),
              ),
          )
        },
        Triple("track_minimal", none) { p -> p.trackMinimal() },
        Triple("track_batch", none) { p -> p.batch() },
        Triple("identify", none) { p ->
          p.identify(
              IdentifyMessage(
                  "msg-3",
                  time,
                  "user-42",
                  "anon-99",
                  mapOf("plan" to "pro", "seats" to 5, "address" to mapOf("city" to "Belgrade")),
                  context(),
              ),
          )
        },
        Triple("identify_no_traits", none) { p ->
          p.identify(IdentifyMessage("msg-4", time, "user-42", "", emptyMap()))
        },
        Triple("identify_anonymous", none) { p ->
          p.identify(IdentifyMessage("msg-5", time, "", "anon-1", mapOf("theme" to "dark")))
        },
        Triple("group", none) { p ->
          p.group(
              GroupMessage(
                  "msg-6",
                  time,
                  "user-42",
                  "",
                  "acme-corp",
                  mapOf("industry" to "retail", "employees" to 250),
              ),
          )
        },
        Triple("group_no_traits", none) { p ->
          p.group(GroupMessage("msg-7", time, "", "anon-1", "blue", emptyMap()))
        },
        Triple("page", none) { p ->
          p.page(
              PageMessage(
                  "msg-8",
                  time,
                  "",
                  "anon-99",
                  "Pricing",
                  mapOf(
                      "url" to "https://shop.example/pricing?plan=pro",
                      "path" to "/pricing",
                      "title" to "Pricing",
                  ),
              ),
          )
        },
        Triple("page_unnamed", none) { p ->
          p.page(PageMessage("msg-9", time, "user-1", "", "", emptyMap()))
        },
        Triple("alias", none) { p ->
          p.alias(
              AliasMessage(
                  "msg-10",
                  time,
                  "user-new",
                  "anon-old",
                  MessageContext(locale = "de-DE"),
              ),
          )
        },
        Triple("calls_in_order", none) { p ->
          p.alias(AliasMessage("msg-11", time, "u2", "u1"))
          p.trackMinimal()
          p.group(GroupMessage("msg-12", time, "u2", "", "acme", emptyMap()))
          p.page(PageMessage("msg-13", time, "u2", "", "Home", emptyMap()))
          p.identify(IdentifyMessage("msg-14", time, "u2", "", emptyMap()))
        },
        Triple(
            "batch_size",
            { c: RudderStackConfig ->
              c.copy(providerConfig = c.providerConfig.copy(batchSize = 2))
            },
        ) { p ->
          p.batch()
        },
        Triple(
            "data_plane_with_path",
            { c: RudderStackConfig -> c.copy(dataPlaneUrl = "$baseUrl/rudderstack/") },
        ) { p ->
          p.trackMinimal()
        },
        Triple("channel", { c: RudderStackConfig -> c.copy(channel = "web") }) { p ->
          p.trackMinimal()
        },
    )
  }

  @Test
  fun coversEveryRecordedCase() {
    assertEquals(golden.keys.sorted(), cases().map { it.first }.sorted())
  }

  @Test
  fun requestsMatchTheGoProvider() = runTest {
    for ((name, edit, send) in cases()) {
      val p =
          RudderStackProvider(
              edit(
                  RudderStackConfig(
                      apiKey = "write-key-wire",
                      dataPlaneUrl = baseUrl,
                      providerConfig = ProviderConfig(batchSize = 1000, flushIntervalMs = 0),
                  ),
              ),
          )
      p.now = { wireNow }
      recorded.clear()
      send(p)
      p.shutdown()

      val want = golden.getValue(name).jsonArray.map { it.jsonObject }
      val got = recorded.toList()
      assertEquals(
          want.map { "${it.str("method")} ${it.str("url")}" },
          got.map { "${it.method} ${it.url}" },
          "$name: requests",
      )
      for ((i, r) in got.withIndex()) {
        val wantHeaders =
            want[i]
                .getValue("headers")
                .jsonObject
                .mapKeys { it.key.lowercase() }
                .mapValues { it.value.jsonPrimitive.content }
        assertEquals(wantHeaders, r.headers, "$name: request $i headers")
        val wantJson = want[i].str("body")
        assertEquals(
            normalize(Json.parseToJsonElement(wantJson)),
            normalize(Json.parseToJsonElement(r.body)),
            "$name: request $i body",
        )
        // Strings are written as Go writes them: U+2028 and U+2029 escaped, HTML as is.
        if ("\\u2028" in wantJson) assertContains(r.body, "\\u2028\\u2029")
        if ("<a href" in wantJson) assertContains(r.body, "<a href=\\\"x\\\">&</a>")
      }
    }
  }

  private fun JsonObject.str(key: String) = getValue(key).jsonPrimitive.content

  // Compares numbers by value and keeps strings apart from other literals.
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
