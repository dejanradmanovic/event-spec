package io.eventspec.analytics.otel

import com.sun.net.httpserver.HttpServer
import io.eventspec.analytics.*
import io.eventspec.analytics.eventspec.EventSpecConfig
import io.eventspec.analytics.eventspec.EventSpecProvider
import io.opentelemetry.api.common.AttributeKey
import io.opentelemetry.api.trace.Span
import io.opentelemetry.api.trace.SpanKind
import io.opentelemetry.api.trace.StatusCode
import io.opentelemetry.api.trace.propagation.W3CTraceContextPropagator
import io.opentelemetry.context.Context
import io.opentelemetry.extension.kotlin.asContextElement
import io.opentelemetry.sdk.testing.exporter.InMemorySpanExporter
import io.opentelemetry.sdk.trace.SdkTracerProvider
import io.opentelemetry.sdk.trace.data.SpanData
import io.opentelemetry.sdk.trace.export.SimpleSpanProcessor
import java.net.InetSocketAddress
import java.util.Collections
import kotlin.test.*
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withContext
import kotlinx.coroutines.yield

class OtelHookTest {
  private val exporter = InMemorySpanExporter.create()
  private val tracerProvider =
      SdkTracerProvider.builder().addSpanProcessor(SimpleSpanProcessor.create(exporter)).build()

  @BeforeTest
  fun setUp() {
    setGlobalContext(AnalyticsContext())
    setGlobalProvider()
  }

  @AfterTest
  fun tearDown() {
    tracerProvider.close()
  }

  private open class TestProvider(name: String, private val fails: Boolean = false) : Provider {
    private val meta = ProviderMetadata(name, "0.0.0")

    override fun metadata() = meta

    override fun hooks(): List<Hook> = emptyList()

    private suspend fun outcome() {
      yield()
      if (fails) throw IllegalStateException("backend down")
    }

    override suspend fun track(msg: TrackMessage) = outcome()

    override suspend fun identify(msg: IdentifyMessage) = outcome()

    override suspend fun group(msg: GroupMessage) {}

    override suspend fun page(msg: PageMessage) {}

    override suspend fun alias(msg: AliasMessage) {}

    override suspend fun flush() {}

    override suspend fun shutdown() {}
  }

  private fun spans(): List<SpanData> = exporter.finishedSpanItems

  private fun named(name: String): SpanData =
      spans().find { it.name == name } ?: fail("no span $name in ${spans().map { it.name }}")

  private fun SpanData.attr(key: String): String? = attributes.get(AttributeKey.stringKey(key))

  private fun hook(recordUserId: Boolean = false) = OtelHook(tracerProvider, recordUserId)

  private fun client(vararg providers: Provider, hooks: List<Hook> = listOf(hook())) =
      Client(ClientOptions(providers = providers.toList(), hooks = hooks))

  private val dropAll = SamplingHook { SamplingPolicy(SamplingStrategy.RANDOM, 0.0) }

  @Test
  fun `records a call span under the current span, with a child per provider`() = runTest {
    val client = client(TestProvider("ok"), TestProvider("failing", fails = true))

    val parent = tracerProvider.get("test").spanBuilder("request").startSpan()
    withContext(Context.current().with(parent).asContextElement()) {
      client.track(Event("Product Viewed"), TrackOptions(AnalyticsContext(userId = "user-1")))
    }
    parent.end()

    assertEquals(4, spans().size)
    val call = named("analytics track")
    assertEquals(parent.spanContext.spanId, call.parentSpanId)
    assertEquals(parent.spanContext.traceId, call.traceId)
    assertEquals(SpanKind.INTERNAL, call.kind)
    assertEquals("Product Viewed", call.attr(Attributes.EVENT_NAME))
    assertEquals("track", call.attr(Attributes.OPERATION))
    assertNull(call.attr(Attributes.USER_ID))
    assertEquals(StatusCode.UNSET, call.status.statusCode)

    val ok = named("analytics track ok")
    assertEquals(call.spanId, ok.parentSpanId)
    assertEquals("ok", ok.attr(Attributes.PROVIDER))
    assertEquals("delivered", ok.attr(Attributes.OUTCOME))

    val failed = named("analytics track failing")
    assertEquals(call.spanId, failed.parentSpanId)
    assertEquals("failed", failed.attr(Attributes.OUTCOME))
    assertEquals("java.lang.IllegalStateException", failed.attr(Attributes.ERROR_TYPE))
    assertEquals(StatusCode.ERROR, failed.status.statusCode)
    assertEquals("backend down", failed.status.description)
    assertEquals(listOf("exception"), failed.events.map { it.name })

    // Spans are exported as they end: the call span ends after every provider span.
    assertEquals(listOf("analytics track", "request"), spans().map { it.name }.takeLast(2))
  }

  @Test
  fun `ends every span when every provider fails`() = runTest {
    client(TestProvider("a", fails = true), TestProvider("b", fails = true)).track(Event("Clicked"))
    assertEquals(
        listOf("analytics track", "analytics track a", "analytics track b"),
        spans().map { it.name }.sorted(),
    )
  }

  @Test
  fun `records user id only when asked to`() = runTest {
    client(TestProvider("ok"), hooks = listOf(hook(recordUserId = true)))
        .track(Event("Clicked"), TrackOptions(AnalyticsContext(userId = "user-1")))
    assertEquals("user-1", named("analytics track").attr(Attributes.USER_ID))
  }

  @Test
  fun `traces the other operations`() = runTest {
    client(TestProvider("ok")).identify("user-1", mapOf("plan" to "pro"))
    assertEquals("\$identify", named("analytics identify").attr(Attributes.EVENT_NAME))
    named("analytics identify ok")
  }

  @Test
  fun `records an event dropped after the hook as dropped, not as an error`() = runTest {
    val result =
        client(TestProvider("ok"), hooks = listOf(hook(), dropAll)).trackDetailed(Event("Clicked"))
    assertTrue(result.dropped)
    val call = spans().single()
    assertEquals("dropped", call.attr(Attributes.OUTCOME))
    assertEquals("sampling policy", call.attr(Attributes.DROP_REASON))
    assertEquals(StatusCode.UNSET, call.status.statusCode)
  }

  @Test
  fun `records a hook's drop reason`() = runTest {
    val consent =
        object : UnimplementedHook() {
          override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? =
              throw EventDroppedError("no consent")
        }
    client(TestProvider("ok"), hooks = listOf(hook(), consent)).track(Event("Clicked"))
    assertEquals("no consent", spans().single().attr(Attributes.DROP_REASON))
  }

  @Test
  fun `leaves no span for an event dropped before the hook`() = runTest {
    client(TestProvider("ok"), hooks = listOf(dropAll, hook())).track(Event("Clicked"))
    assertTrue(spans().isEmpty())
  }

  @Test
  fun `records an invalid event as dropped`() = runTest {
    val validation = ValidationHook { _, props ->
      if ("button" in props) null else "button missing"
    }
    assertFailsWith<ValidationError> {
      client(TestProvider("ok"), hooks = listOf(hook(), validation))
          .track(Event("Clicked", mapOf("other" to 1)))
    }
    val call = spans().single()
    assertEquals("dropped", call.attr(Attributes.OUTCOME))
    assertEquals("button missing", call.attr(Attributes.DROP_REASON))
  }

  @Test
  fun `ends its own spans when another hook makes its span the current one`() = runTest {
    val other = tracerProvider.get("other")
    val otherHook =
        object : UnimplementedHook() {
          override suspend fun <T> withCall(hc: HookContext, block: suspend () -> T): T {
            val span = other.spanBuilder("other").startSpan().also { it.end() }
            return withContext(Context.current().with(span).asContextElement()) { block() }
          }

          override suspend fun <T> withProvider(hc: HookContext, block: suspend () -> T): T {
            val span = other.spanBuilder("other provider").startSpan().also { it.end() }
            return withContext(Context.current().with(span).asContextElement()) { block() }
          }
        }
    client(TestProvider("ok"), hooks = listOf(hook(), otherHook)).track(Event("Clicked"))
    named("analytics track")
    assertEquals("delivered", named("analytics track ok").attr(Attributes.OUTCOME))
  }

  @Test
  fun `changes nothing without a registered SDK`() = runTest {
    val received = Collections.synchronizedList(mutableListOf<TrackMessage>())
    val capture =
        object : TestProvider("ok") {
          override suspend fun track(msg: TrackMessage) {
            received += msg
          }
        }
    // No tracerProvider: the global one, a no-op because none is registered.
    client(capture, hooks = listOf(OtelHook())).track(Event("Clicked", mapOf("a" to 1)))
    assertEquals(mapOf<String, Any?>("a" to 1), received.single().properties)
    assertTrue(spans().isEmpty())
  }

  @Test
  fun `the provider's requests carry the provider span's trace context`() = runTest {
    val headers = Collections.synchronizedList(mutableListOf<Pair<String?, String?>>())
    val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.createContext("/") { ex ->
      ex.requestBody.readBytes()
      headers +=
          ex.requestHeaders.getFirst("traceparent") to ex.requestHeaders.getFirst("Authorization")
      ex.sendResponseHeaders(202, -1)
      ex.close()
    }
    server.start()
    val provider =
        EventSpecProvider(
            EventSpecConfig(
                baseUrl = "http://127.0.0.1:${server.address.port}",
                apiKey = "key",
                source = "test",
                providerConfig =
                    ProviderConfig(
                        batchSize = 1, // sent during the call, not in a later batch
                        retryConfig = RetryConfig(maxRetries = 0),
                        requestHeaders =
                            traceContextHeaders(W3CTraceContextPropagator.getInstance()),
                    ),
            ),
        )
    try {
      client(provider).identify("user-1", mapOf("plan" to "pro"))
    } finally {
      server.stop(0)
    }

    val span = named("analytics identify ${provider.metadata().name}")
    val (traceparent, authorization) = headers.single()
    // version-trace-span-flags; the flags carry the sampled bit (and, with newer SDKs, the
    // random-trace-ID bit).
    val parts = traceparent!!.split("-")
    assertEquals(listOf("00", span.traceId, span.spanId), parts.take(3))
    assertEquals(1, parts[3].toInt(16) and 1)
    assertEquals("Bearer key", authorization) // the provider's own headers are kept
  }

  @Test
  fun `traceContextHeaders adds nothing outside a trace`() {
    assertEquals(emptyMap(), traceContextHeaders(W3CTraceContextPropagator.getInstance())())
  }

  @Test
  fun `a call that suspends across threads keeps its spans`() = runTest {
    val seen = mutableListOf<String>()
    val slow =
        object : TestProvider("slow") {
          override suspend fun track(msg: TrackMessage) {
            withContext(Dispatchers.IO) {
              delay(5)
              seen += Span.current().spanContext.spanId
            }
            seen += Span.current().spanContext.spanId
          }
        }
    client(slow).track(Event("Clicked"))
    val span = named("analytics track slow")
    assertEquals(listOf(span.spanId, span.spanId), seen)
    assertEquals("delivered", span.attr(Attributes.OUTCOME))
  }
}
