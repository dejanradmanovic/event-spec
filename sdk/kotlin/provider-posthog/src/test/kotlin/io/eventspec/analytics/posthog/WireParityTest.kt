package io.eventspec.analytics.posthog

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
// provider/posthog/testdata/wire_bodies.json (provider/posthog/wire_golden_test.go builds the same
// inputs). Change both together.
//
// Method, path and the PostHog headers are compared exactly; PostHog-Request-Id is recorded as
// <uuid>, and User-Agent and PostHog-Sdk-Info as <sdk>. JSON bodies are compared by value: Go
// writes
// object keys sorted and 3.0 as 3, so the same value can be spelled differently.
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
  private val malformed = Collections.synchronizedList(mutableListOf<String>())

  private val golden: JsonObject by lazy {
    val path =
        System.getProperty("eventspec.wireBodies")
            ?: fail("system property eventspec.wireBodies is not set (see build.gradle.kts)")
    Json.parseToJsonElement(File(path).readText()).jsonObject
  }

  // The headers the contract sets; the rest are the HTTP client's own.
  private val wireHeaders =
      listOf(
          "authorization",
          "content-type",
          "user-agent",
          "posthog-sdk-info",
          "posthog-request-id",
          "posthog-attempt",
          "posthog-request-timestamp",
      )
  private val uuid = Regex("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
  private val sdk = Regex("^event-spec-kotlin/\\d+\\.\\d+\\.\\d+$")

  @BeforeTest
  fun start() {
    server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.createContext("/") { ex ->
      val all = ex.requestHeaders.map { (k, v) -> k.lowercase() to v.joinToString(", ") }.toMap()
      val headers = linkedMapOf<String, String>()
      for (name in wireHeaders) {
        var v = all[name] ?: continue
        when (name) {
          "posthog-request-id" -> {
            if (!uuid.matches(v)) malformed += "$name: $v"
            v = "<uuid>"
          }
          "user-agent",
          "posthog-sdk-info" -> {
            if (!sdk.matches(v)) malformed += "$name: $v"
            v = "<sdk>"
          }
        }
        headers[name] = v
      }
      val body = ex.requestBody.readBytes().toString(Charsets.UTF_8)
      recorded += Recorded(ex.requestMethod, ex.requestURI.rawPath, headers, body)
      val reply =
          if (ex.requestURI.path.endsWith("/batch/")) """{"status":1}"""
          else {
            val results =
                Json.parseToJsonElement(body).jsonObject.getValue("batch").jsonArray.associate {
                  it.jsonObject.getValue("uuid").jsonPrimitive.content to
                      JsonObject(mapOf("result" to JsonPrimitive("ok")))
                }
            JsonObject(mapOf("results" to JsonObject(results))).toString()
          }
      val bytes = reply.toByteArray()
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
          "\$ip" to "9.9.9.9", // a property wins over the context's value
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
                  "unmapped" to "x",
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
                  "session_id" to "sess-abc",
                  "string" to "context must not override a property",
                  "flags" to mapOf("dark" to true),
              ),
      )

  private suspend fun PostHogProvider.trackMinimal() =
      track(TrackMessage("msg-2", time, "Session Started", emptyMap(), "", "anon-1"))

  private suspend fun PostHogProvider.batch() {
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
      List<Triple<String, (PostHogConfig) -> PostHogConfig, suspend (PostHogProvider) -> Unit>> {
    val none: (PostHogConfig) -> PostHogConfig = { it }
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
        Triple("track_uuid_message_id", none) { p ->
          p.track(
              TrackMessage(
                  "0190F2A4-5B6C-4D7E-8F90-A1B2C3D4E5F6",
                  time,
                  "Signed Up",
                  emptyMap(),
                  "user-1",
                  "",
              ),
          )
        },
        Triple("track_batch", none) { p -> p.batch() },
        Triple("identify", none) { p ->
          p.identify(
              IdentifyMessage(
                  "msg-3",
                  time,
                  "user-42",
                  "anon-99",
                  mapOf("plan" to "pro", "seats" to 5),
                  context(),
              ),
          )
        },
        Triple("identify_no_traits", none) { p ->
          p.identify(IdentifyMessage("msg-4", time, "user-42", "", emptyMap()))
        },
        Triple("group", none) { p ->
          p.group(
              GroupMessage(
                  "msg-5",
                  time,
                  "user-42",
                  "",
                  "acme-corp",
                  mapOf("industry" to "retail", "employees" to 250),
              ),
          )
        },
        Triple("group_without_user", { c: PostHogConfig -> c.copy(groupType = "team") }) { p ->
          p.group(GroupMessage("msg-6", time, "", "", "blue", emptyMap()))
        },
        Triple("page", none) { p ->
          p.page(
              PageMessage(
                  "msg-7",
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
        Triple("alias", none) { p ->
          p.alias(
              AliasMessage("msg-8", time, "user-new", "anon-old", MessageContext(locale = "de-DE")),
          )
        },
        Triple("calls_in_order", none) { p ->
          p.alias(AliasMessage("msg-9", time, "u2", "u1"))
          p.trackMinimal()
          p.identify(IdentifyMessage("msg-10", time, "u2", "", emptyMap()))
        },
        Triple(
            "batch_size",
            { c: PostHogConfig -> c.copy(providerConfig = c.providerConfig.copy(batchSize = 2)) },
        ) { p ->
          p.batch()
        },
        Triple("host_with_path", { c: PostHogConfig -> c.copy(host = "$baseUrl/ingest/") }) { p ->
          p.trackMinimal()
        },
        Triple("legacy_batch", { c: PostHogConfig -> c.copy(api = PostHogApi.BATCH) }) { p ->
          p.trackMinimal()
          p.identify(IdentifyMessage("msg-11", time, "u1", "", mapOf("plan" to "pro")))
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
          PostHogProvider(
              edit(
                  PostHogConfig(
                      apiKey = "phc_wire",
                      host = baseUrl,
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
        val wantHeaders = want[i].getValue("headers").jsonObject
        assertEquals(
            wantHeaders.mapKeys { it.key.lowercase() }.mapValues { it.value.jsonPrimitive.content },
            r.headers,
            "$name: request $i headers",
        )
        val wantBody = want[i].str("body")
        assertEquals(
            normalize(Json.parseToJsonElement(wantBody)),
            normalize(Json.parseToJsonElement(r.body)),
            "$name: request $i body",
        )
        // Strings are written as Go writes them: U+2028 and U+2029 escaped, HTML as is.
        if ("\\u2028" in wantBody) assertContains(r.body, "\\u2028\\u2029")
        if ("<a href" in wantBody) assertContains(r.body, "<a href=\\\"x\\\">&</a>")
      }
    }
    assertEquals(emptyList(), malformed.toList())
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
