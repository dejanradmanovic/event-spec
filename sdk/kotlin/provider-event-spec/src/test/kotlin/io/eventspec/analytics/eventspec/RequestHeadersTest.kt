package io.eventspec.analytics.eventspec

import com.sun.net.httpserver.HttpServer
import io.eventspec.analytics.*
import java.net.InetSocketAddress
import java.time.Instant
import java.util.Collections
import kotlin.test.*
import kotlinx.coroutines.test.runTest

// ProviderConfig.requestHeaders adds headers to every request, retries included, without
// replacing the provider's own.
class RequestHeadersTest {
  private lateinit var server: HttpServer
  private val received = Collections.synchronizedList(mutableListOf<Map<String, String?>>())
  private var failFirst = true

  @BeforeTest
  fun start() {
    server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.createContext("/") { ex ->
      ex.requestBody.readBytes()
      received +=
          listOf("traceparent", "Content-Type").associateWith { ex.requestHeaders.getFirst(it) }
      val status = if (failFirst) 500.also { failFirst = false } else 202
      ex.sendResponseHeaders(status, -1)
      ex.close()
    }
    server.start()
  }

  @AfterTest
  fun stop() {
    server.stop(0)
  }

  @Test
  fun `requestHeaders are sent with every attempt`() = runTest {
    var calls = 0
    val pc =
        ProviderConfig(
            batchSize = 1, // sent during the call
            retryConfig = RetryConfig(maxRetries = 1, initialBackoffMs = 1, jitter = false),
            requestHeaders = {
              calls++
              mapOf("traceparent" to "00-trace-$calls-01", "Content-Type" to "text/plain")
            },
        )
    val url = "http://127.0.0.1:${server.address.port}"
    val provider =
        EventSpecProvider(
            EventSpecConfig(baseUrl = url, apiKey = "k", source = "s", providerConfig = pc),
        )
    provider.identify(
        IdentifyMessage(
            messageId = "m",
            timestamp = Instant.now(),
            userId = "user-1",
            anonymousId = "",
            traits = mapOf("plan" to "pro"),
        ),
    )

    assertEquals(
        listOf(
            mapOf("traceparent" to "00-trace-1-01", "Content-Type" to "application/json"),
            mapOf("traceparent" to "00-trace-2-01", "Content-Type" to "application/json"),
        ),
        received,
    )
  }
}
