package io.eventspec.analytics.mixpanel

import com.sun.net.httpserver.HttpServer
import io.eventspec.analytics.*
import java.io.File
import java.math.BigDecimal
import java.net.InetSocketAddress
import java.net.URLDecoder
import java.time.Instant
import java.util.Collections
import kotlin.test.*
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.*

// The requests match the Go provider's.
//
// The Go provider records its requests for the inputs below in
// provider/mixpanel/testdata/wire_bodies.json (provider/mixpanel/wire_golden_test.go builds the
// same inputs). Change both together.
//
// Method, path, query and the Authorization and Content-Type headers are compared exactly. A track
// API body is a form whose data field holds the JSON; forms are compared by their fields, since
// encoders differ on which characters they escape. JSON is compared by value: Go writes object keys
// sorted and 3.0 as 3, so the same value can be spelled differently.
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
      val reply =
          if (ex.requestURI.path.endsWith("/import")) {
            val n = Json.parseToJsonElement(body).jsonArray.size
            """{"code":200,"num_records_imported":$n,"status":"OK"}"""
          } else """{"status":1,"error":null}"""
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
          "ip" to "9.9.9.9", // a property wins over the context's value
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
                  "session_id" to "sess-abc",
                  "string" to "context must not override a property",
                  "flags" to mapOf("dark" to true),
              ),
      )

  private suspend fun MixpanelProvider.trackAll() =
      track(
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

  private suspend fun MixpanelProvider.trackMinimal() =
      track(TrackMessage("msg-2", time, "Session Started", emptyMap(), "", "anon-1"))

  private suspend fun MixpanelProvider.signedUp(messageId: String) =
      track(TrackMessage(messageId, time, "Signed Up", emptyMap(), "user-1", ""))

  private suspend fun MixpanelProvider.identify(
      messageId: String,
      userId: String,
      traits: Map<String, Any?> = emptyMap(),
  ) = identify(IdentifyMessage(messageId, time, userId, "", traits))

  private suspend fun MixpanelProvider.batch() {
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

  private suspend fun MixpanelProvider.callsInOrder() {
    identify("msg-8", "u1", mapOf("plan" to "pro"))
    trackMinimal()
    group(GroupMessage("msg-9", time, "u1", "", "acme", emptyMap()))
    identify("msg-10", "u2")
  }

  private fun cases():
      List<Triple<String, (MixpanelConfig) -> MixpanelConfig, suspend (MixpanelProvider) -> Unit>> {
    val none: (MixpanelConfig) -> MixpanelConfig = { it }
    val import: (MixpanelConfig) -> MixpanelConfig = { it.copy(api = MixpanelApi.IMPORT) }
    return listOf(
        Triple("track_all_types", none) { p -> p.trackAll() },
        Triple("track_minimal", none) { p -> p.trackMinimal() },
        Triple("track_user_only", none) { p -> p.signedUp("msg-3") },
        Triple("track_uuid_message_id", none) { p ->
          p.signedUp("0190F2A4-5B6C-4D7E-8F90-A1B2C3D4E5F6")
        },
        Triple("track_derived_insert_id", none) { p ->
          p.signedUp("order:2026/01/01#a-message-id-longer-than-36")
        },
        Triple("track_insert_ids", none) { p ->
          p.signedUp("abcdefghijklmnopqrstuvwxyz0123456789")
          p.signedUp("abcdefghijklmnopqrstuvwxyz0123456789a")
          p.signedUp("order:1")
          p.signedUp("NULL")
        },
        Triple("track_batch", none) { p -> p.batch() },
        Triple("identify", none) { p ->
          p.identify(
              IdentifyMessage(
                  "msg-4",
                  time,
                  "user-42",
                  "anon-99",
                  mapOf("plan" to "pro", "seats" to 5, "address" to mapOf("city" to "Belgrade")),
                  context(),
              ),
          )
        },
        Triple("identify_no_traits", none) { p -> p.identify("msg-5", "user-42") },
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
        Triple("group_without_user", { c: MixpanelConfig -> c.copy(groupKey = "team") }) { p ->
          p.group(GroupMessage("msg-7", time, "", "anon-1", "blue", emptyMap()))
        },
        Triple("calls_in_order", none) { p -> p.callsInOrder() },
        Triple(
            "batch_size",
            { c: MixpanelConfig -> c.copy(providerConfig = c.providerConfig.copy(batchSize = 2)) },
        ) { p ->
          p.batch()
        },
        Triple("host_with_path", { c: MixpanelConfig -> c.copy(host = "$baseUrl/mixpanel/") }) { p
          ->
          p.trackMinimal()
          p.identify("msg-11", "u1")
        },
        Triple("import_all_types", import) { p -> p.trackAll() },
        Triple("import_minimal", import) { p -> p.trackMinimal() },
        Triple("import_calls_in_order", import) { p ->
          p.identify("msg-13", "u1", mapOf("plan" to "pro"))
          p.trackMinimal()
          p.group(GroupMessage("msg-14", time, "u1", "", "acme", emptyMap()))
        },
        // A service account means the import API.
        Triple(
            "service_account",
            { c: MixpanelConfig ->
              c.copy(
                  serviceAccount =
                      MixpanelServiceAccount("sa-user.mp-service-account", "sa-secret", "12345"),
              )
            },
        ) { p ->
          p.trackMinimal()
          p.identify("msg-12", "u1")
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
          MixpanelProvider(
              edit(
                  MixpanelConfig(
                      apiKey = "token-wire",
                      host = baseUrl,
                      providerConfig = ProviderConfig(batchSize = 1000, flushIntervalMs = 0),
                  ),
              ),
          )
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
                .mapValues {
                  it.value.jsonPrimitive.content
                }
        assertEquals(wantHeaders, r.headers, "$name: request $i headers")
        val wantJson = payload(want[i].str("body"), wantHeaders)
        val gotJson = payload(r.body, r.headers)
        assertEquals(
            normalize(Json.parseToJsonElement(wantJson)),
            normalize(Json.parseToJsonElement(gotJson)),
            "$name: request $i body",
        )
        // Strings are written as Go writes them: U+2028 and U+2029 escaped, HTML as is.
        if ("\\u2028" in wantJson) assertContains(gotJson, "\\u2028\\u2029")
        if ("<a href" in wantJson) assertContains(gotJson, "<a href=\\\"x\\\">&</a>")
      }
    }
  }

  // A body's JSON: the body, or for a form its only field, data.
  private fun payload(body: String, headers: Map<String, String>): String {
    if (headers["content-type"] != "application/x-www-form-urlencoded") return body
    val fields = body.split("&").map { it.split("=", limit = 2) }
    assertEquals(listOf("data"), fields.map { it[0] })
    return URLDecoder.decode(fields[0][1], Charsets.UTF_8)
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
