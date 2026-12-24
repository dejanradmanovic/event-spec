package io.eventspec.analytics.generichttp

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
// provider/generic-http/testdata/wire_bodies.json (provider/generic-http/wire_golden_test.go builds
// the same inputs). Change both together.
//
// Method, path, query, the contract's headers and token request bodies are compared exactly. JSON
// bodies are compared by value: Go writes object keys sorted and 3.0 as 3, so the same value can be
// spelled differently.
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

  // Headers every HTTP client sets on its own; the recording leaves Go's out.
  private val clientHeaders =
      setOf("user-agent", "host", "connection", "content-length", "accept-encoding")

  @BeforeTest
  fun start() {
    server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.createContext("/") { ex ->
      val headers =
          ex.requestHeaders
              .map { (k, v) -> k.lowercase() to v.joinToString(", ") }
              .filter { (k, v) -> k !in clientHeaders && !(k == "accept" && v == "*/*") }
              .toMap()
      recorded +=
          Recorded(
              ex.requestMethod,
              ex.requestURI.rawPath + (ex.requestURI.rawQuery?.let { "?$it" } ?: ""),
              headers,
              ex.requestBody.readBytes().toString(Charsets.UTF_8),
          )
      if (ex.requestURI.path == "/oauth/token") {
        val body =
            """{"access_token":"access-1","token_type":"Bearer","expires_in":3600,"refresh_token":"refresh-2"}"""
                .toByteArray()
        ex.responseHeaders.add("Content-Type", "application/json")
        ex.sendResponseHeaders(200, body.size.toLong())
        ex.responseBody.use { it.write(body) }
      } else {
        ex.sendResponseHeaders(200, -1)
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
          app = mapOf("name" to "Shop", "build" to "42"),
          device = mapOf("model" to "Pixel 9"),
          os = mapOf("name" to "Android", "version" to "15"),
          network = mapOf("wifi" to true),
          screen = mapOf("width" to 1080, "height" to 2400),
          locale = "en-US",
          timezone = "Europe/Belgrade",
          userAgent = "UA/1.0",
          ipAddress = "1.2.3.4",
          extra = mapOf("session_id" to "sess-abc", "flags" to mapOf("dark" to true)),
      )

  private suspend fun GenericHttpProvider.trackMinimal() =
      track(TrackMessage("msg-2", time, "Session Started", emptyMap(), "", "anon-1"))

  private fun cases():
      List<
          Triple<
              String,
              (GenericHttpConfig) -> GenericHttpConfig,
              suspend (GenericHttpProvider) -> Unit,
          >,
      > {
    val none: (GenericHttpConfig) -> GenericHttpConfig = { it }
    val tokenUrl = "$baseUrl/oauth/token"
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
        Triple("track_batch", none) { p ->
          listOf("First", "Second", "Third").forEachIndexed { i, name ->
            p.track(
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
        },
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
        Triple("page", none) { p ->
          p.page(PageMessage("msg-6", time, "", "anon-99", "Pricing", mapOf("path" to "/pricing")))
        },
        Triple("alias", none) { p ->
          p.alias(
              AliasMessage("msg-7", time, "user-new", "anon-old", MessageContext(locale = "de-DE")),
          )
        },
        Triple("flush_several_operations", none) { p ->
          p.alias(AliasMessage("msg-8", time, "u2", "u1"))
          p.trackMinimal()
          p.identify(IdentifyMessage("msg-9", time, "u2", "", emptyMap()))
        },
        Triple(
            "endpoints_overridden",
            { c ->
              c.copy(
                  baseUrl = "$baseUrl/api?tenant=acme",
                  endpoints =
                      Endpoints(track = "/v1/track/custom", alias = "$baseUrl/elsewhere/merge?v=2"),
              )
            },
        ) { p ->
          p.trackMinimal()
          p.identify(IdentifyMessage("msg-10", time, "u1", "", emptyMap()))
          p.alias(AliasMessage("msg-11", time, "u2", "u1"))
        },
        Triple(
            "put_headers_api_key",
            { c ->
              c.copy(
                  method = "PUT",
                  apiKey = "wire-key",
                  headers = mapOf("X-Tenant" to "acme", "X-Source" to "web"),
              )
            },
        ) { p ->
          p.trackMinimal()
        },
        Triple("single_event", { c -> c.copy(singleEvent = true) }) { p ->
          p.trackMinimal()
          p.track(TrackMessage("msg-12", time, "Second", emptyMap(), "u1", ""))
        },
        Triple(
            "oauth2_client_credentials",
            { c ->
              c.copy(
                  auth =
                      OAuth2Config(
                          tokenUrl = tokenUrl,
                          clientId = "client-1",
                          clientSecret = "secret-1",
                          scopes = listOf("events:write"),
                          params = mapOf("audience" to "collector"),
                      ),
              )
            },
        ) { p ->
          p.trackMinimal()
        },
        Triple(
            "oauth2_client_credentials_post",
            { c ->
              c.copy(
                  auth =
                      OAuth2Config(
                          tokenUrl = tokenUrl,
                          clientId = "client-1",
                          clientSecret = "secret-1",
                          clientAuth = ClientAuth.POST,
                      ),
              )
            },
        ) { p ->
          p.trackMinimal()
        },
        Triple(
            "oauth2_refresh_token",
            { c ->
              c.copy(
                  auth =
                      OAuth2Config(
                          tokenUrl = tokenUrl,
                          grantType = GrantType.REFRESH_TOKEN,
                          clientId = "client-1",
                          refreshToken = "refresh-1",
                      ),
              )
            },
        ) { p ->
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
          GenericHttpProvider(
              edit(
                  GenericHttpConfig(
                      baseUrl = baseUrl,
                      providerConfig =
                          ProviderConfig(
                              batchSize = 1000,
                              flushIntervalMs = 0,
                              retryConfig = RetryConfig(maxRetries = 0),
                          ),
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
        val wantHeaders = want[i].getValue("headers").jsonObject
        assertEquals(
            wantHeaders.mapKeys { it.key.lowercase() }.mapValues { it.value.jsonPrimitive.content },
            r.headers,
            "$name: request $i headers",
        )
        val wantBody = want[i].str("body")
        if (wantHeaders["Content-Type"]?.jsonPrimitive?.content == "application/json") {
          assertEquals(
              normalize(Json.parseToJsonElement(wantBody)),
              normalize(Json.parseToJsonElement(r.body)),
              "$name: request $i body",
          )
          // Strings are written as Go writes them: U+2028 and U+2029 escaped, HTML as is.
          if ("\\u2028" in wantBody) assertContains(r.body, "\\u2028\\u2029")
          if ("<a href" in wantBody) assertContains(r.body, "<a href=\\\"x\\\">&</a>")
        } else {
          assertEquals(wantBody, r.body, "$name: request $i body")
        }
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
