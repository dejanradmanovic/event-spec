package io.eventspec.analytics.ga4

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
// provider/ga4/testdata/wire_bodies.json
// (provider/ga4/wire_golden_test.go builds the same inputs). Change both together.
//
// Method, URL with its query, and the Content-Type header are compared exactly. The body is
// compared by value, with numbers compared as numbers; a value sent as JSON is a string, so it is
// compared exactly.
class WireParityTest {
  private data class Recorded(
      val method: String,
      val url: String,
      val contentType: String?,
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

  @BeforeTest
  fun start() {
    server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.createContext("/") { ex ->
      val body = ex.requestBody.readBytes().toString(Charsets.UTF_8)
      val uri = ex.requestURI.rawPath + (ex.requestURI.rawQuery?.let { "?$it" } ?: "")
      recorded += Recorded(ex.requestMethod, uri, ex.requestHeaders.getFirst("Content-Type"), body)
      if ("/debug/" in ex.requestURI.rawPath) {
        val bytes = """{"validationMessages":[]}""".toByteArray()
        ex.sendResponseHeaders(200, bytes.size.toLong())
        ex.responseBody.use { it.write(bytes) }
      } else {
        ex.sendResponseHeaders(204, -1)
      }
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

  private fun at(i: Int) = time.plusMillis(i.toLong())

  private suspend fun GA4Provider.step(i: Int, name: String, userId: String, anonymousId: String) =
      track(TrackMessage("m-$i", at(i), name, mapOf("index" to i), userId, anonymousId))

  private suspend fun GA4Provider.ping() =
      track(TrackMessage("m", time, "session_ping", emptyMap(), "", "client-1"))

  private fun identify(userId: String, anonymousId: String, traits: Map<String, Any?>) =
      IdentifyMessage("m", time, userId, anonymousId, traits)

  private fun cases():
      List<Triple<String, GA4Config.() -> GA4Config, suspend (GA4Provider) -> Unit>> =
      listOf(
          Triple("track_all_types", { this }) { p ->
            p.track(
                TrackMessage(
                    "m",
                    time,
                    "view_item",
                    mapOf(
                        "string" to "signup",
                        "int" to 3,
                        "big" to 9007199254740993L,
                        "whole" to 3.0,
                        "fraction" to 9.5,
                        "tenth" to 0.1,
                        "huge" to 1e21,
                        "tiny" to 1e-7,
                        "yes" to true,
                        "no" to false,
                        "none" to null,
                        "html" to "<a href=\"x\">&</a>",
                        "unicode" to "\u00e9\ud83d\ude00",
                        "items" to
                            listOf(
                                mapOf(
                                    "item_id" to "SKU-1",
                                    "price" to 9.99,
                                    "quantity" to 2,
                                    "gone" to null,
                                ),
                                mapOf("item_id" to "SKU-2"),
                            ),
                    ),
                    "user-42",
                    "client-99",
                    MessageContext(ipAddress = "1.2.3.4", locale = "en-US"),
                ),
            )
          },
          Triple("track_nested", { this }) { p ->
            p.track(
                TrackMessage(
                    "m",
                    time,
                    "purchase",
                    mapOf(
                        "shipping_address" to
                            mapOf(
                                "zip" to "11000",
                                "city" to "Beograd \u00e9",
                                "line" to "<a & \"b\">",
                                "none" to null,
                            ),
                        "tags" to listOf("gift", 2, 2.5, true, null),
                        "deep" to mapOf("a" to mapOf("b" to listOf(mapOf("c" to 1)))),
                        "empty_object" to emptyMap<String, Any>(),
                        "empty_list" to emptyList<Any>(),
                        "items" to
                            listOf(
                                mapOf(
                                    "item_id" to "SKU-1",
                                    "dims" to mapOf("w" to 2, "h" to 1.5),
                                    "colors" to listOf("red"),
                                ),
                            ),
                    ),
                    "",
                    "client-1",
                ),
            )
          },
          Triple("identify_converted_traits", { this }) { p ->
            p.identify(
                identify(
                    "user-1",
                    "",
                    mapOf(
                        "opt_in" to true,
                        "opt_out" to false,
                        "tags" to listOf("a", "b"),
                        "geo" to mapOf("cc" to "RS"),
                    ),
                ),
            )
            p.step(0, "after", "user-1", "client-1")
          },
          Triple("analytics_360", { copy(analytics360 = true) }) { p ->
            p.track(
                TrackMessage(
                    "m",
                    time,
                    "long_value",
                    mapOf("notes" to listOf("n".repeat(150))),
                    "",
                    "client-1",
                ),
            )
          },
          Triple("track_minimal", { this }) { p -> p.ping() },
          Triple("page", { this }) { p ->
            p.page(
                PageMessage(
                    "m",
                    time,
                    "",
                    "client-1",
                    "Pricing",
                    mapOf(
                        "url" to "https://shop.example/pricing?plan=pro",
                        "referrer" to "https://example.com/",
                        "title" to "Ignored for the name",
                        "path" to "/pricing",
                    ),
                ),
            )
          },
          Triple("page_unnamed", { this }) { p ->
            p.page(PageMessage("m", time, "", "client-1", "", emptyMap()))
          },
          Triple("identify_then_track", { this }) { p ->
            p.step(0, "before", "user-1", "client-1")
            p.identify(identify("user-1", "", mapOf("plan" to "pro", "seats" to 5, "none" to null)))
            p.identify(identify("user-1", "", mapOf("plan" to "team")))
            p.step(1, "after", "user-1", "client-1")
          },
          Triple("identify_anonymous", { this }) { p ->
            p.identify(identify("", "client-7", mapOf("theme" to "dark")))
            p.step(0, "themed", "", "client-7")
          },
          Triple("batch_by_user", { this }) { p ->
            listOf("client-a", "client-b", "client-a", "client-b", "client-a").forEachIndexed {
                i,
                id ->
              p.step(i, "step", "", id)
            }
          },
          Triple("batch_size", { copy(providerConfig = providerConfig.copy(batchSize = 2)) }) { p ->
            for (i in 0 until 3) p.step(i, "step", "", "client-1")
          },
          Triple("batch_max_events", { this }) { p ->
            for (i in 0..GA4Config.MAX_EVENTS_PER_REQUEST) p.step(i, "step", "", "client-1")
          },
          Triple(
              "app_stream",
              { copy(measurementId = "", firebaseAppId = "1:123:android:abc") },
          ) { p ->
            p.track(
                TrackMessage(
                    "m",
                    time,
                    "screen_view",
                    mapOf("screen_name" to "Home"),
                    "user-1",
                    "0123456789abcdef0123456789abcdef",
                ),
            )
          },
          Triple("debug", { copy(debug = true) }) { p -> p.ping() },
          Triple(
              "proxy_with_path",
              { copy(providerConfig = providerConfig.copy(proxyUrl = "$baseUrl/ga/")) },
          ) { p ->
            p.ping()
          },
      )

  @Test
  fun coversEveryRecordedCase() {
    assertEquals(golden.keys.sorted(), cases().map { it.first }.sorted())
  }

  @Test
  fun matchesTheGoProvider() = runTest {
    for ((name, edit, send) in cases()) {
      val config =
          GA4Config(
                  apiKey = "secret-wire",
                  measurementId = "G-WIRE",
                  providerConfig =
                      ProviderConfig(
                          batchSize = 1000,
                          flushIntervalMs = 0,
                          proxyMode = ProxyMode.REVERSE_PROXY,
                          proxyUrl = baseUrl,
                      ),
              )
              .edit()
      val p = GA4Provider(config, backgroundScope)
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
        assertEquals(
            want[i].getValue("headers").jsonObject.getValue("Content-Type").jsonPrimitive.content,
            r.contentType,
            "$name: request $i Content-Type",
        )
        assertEquals(
            normalize(Json.parseToJsonElement(want[i].str("body"))),
            normalize(Json.parseToJsonElement(r.body)),
            "$name: request $i body",
        )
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
