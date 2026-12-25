package io.eventspec.analytics.logging

import ch.qos.logback.classic.LoggerContext
import ch.qos.logback.classic.spi.ILoggingEvent
import ch.qos.logback.core.read.ListAppender
import io.eventspec.analytics.AliasMessage
import io.eventspec.analytics.AnalyticsContext
import io.eventspec.analytics.Client
import io.eventspec.analytics.ClientOptions
import io.eventspec.analytics.Event
import io.eventspec.analytics.EventDroppedError
import io.eventspec.analytics.EventEnvelope
import io.eventspec.analytics.GroupMessage
import io.eventspec.analytics.Hook
import io.eventspec.analytics.HookContext
import io.eventspec.analytics.HookHints
import io.eventspec.analytics.IdentifyMessage
import io.eventspec.analytics.NoopProvider
import io.eventspec.analytics.PageMessage
import io.eventspec.analytics.Provider
import io.eventspec.analytics.ProviderMetadata
import io.eventspec.analytics.SamplingHook
import io.eventspec.analytics.SamplingPolicy
import io.eventspec.analytics.SamplingStrategy
import io.eventspec.analytics.TrackMessage
import io.eventspec.analytics.UnimplementedHook
import io.eventspec.analytics.setGlobalContext
import io.eventspec.analytics.setGlobalProvider
import kotlin.test.*
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.test.runTest
import org.slf4j.Logger
import org.slf4j.event.Level

private val TRACE_ID = Regex("^[0-9a-f]{32}$")

// A failing provider, for the error lines.
private class FailingProvider : Provider {
  override fun metadata() = ProviderMetadata("failing", "0.1.0")

  override fun hooks(): List<Hook> = emptyList()

  override suspend fun track(msg: TrackMessage) = throw RuntimeException("backend down")

  override suspend fun identify(msg: IdentifyMessage) = throw RuntimeException("backend down")

  override suspend fun group(msg: GroupMessage) {}

  override suspend fun page(msg: PageMessage) {}

  override suspend fun alias(msg: AliasMessage) {}

  override suspend fun flush() {}

  override suspend fun shutdown() {}
}

// One log line with its key-values.
private data class Line(val level: String, val message: String, val fields: Map<String, Any?>)

class LoggingHookTest {
  private lateinit var appender: ListAppender<ILoggingEvent>
  private lateinit var logger: Logger

  @BeforeTest
  fun setUp() {
    setGlobalContext(AnalyticsContext())
    setGlobalProvider()
    val context = LoggerContext()
    appender =
        ListAppender<ILoggingEvent>().apply {
          this.context = context
          start()
        }
    logger =
        context.getLogger("analytics").apply {
          level = ch.qos.logback.classic.Level.INFO
          addAppender(appender)
        }
  }

  private fun lines(): List<Line> =
      synchronized(appender.list) {
        appender.list.map { e ->
          Line(
              e.level.toString(),
              e.message,
              e.keyValuePairs.orEmpty().associate { it.key to it.value },
          )
        }
      }

  private fun client(vararg hooks: Hook, providers: List<Provider> = listOf(NoopProvider())) =
      Client(ClientOptions(providers = providers, hooks = hooks.toList()))

  private suspend fun trackProductViewed(client: Client) =
      client
          .withTransaction(AnalyticsContext(userId = "user-1", anonymousId = "anon-1"))
          .trackDetailed(
              Event("Product Viewed", mapOf("product_id" to "SKU-1", "email" to "a@example.com")),
          )

  @Test
  fun `logs the dispatch and each delivery, joined by one trace ID`() = runTest {
    trackProductViewed(client(LoggingHook(logger)))

    val (dispatch, delivered) = lines()
    assertEquals(2, lines().size)
    assertEquals(Line("INFO", "analytics event", dispatch.fields), dispatch)
    assertEquals("Product Viewed", dispatch.fields["event"])
    assertEquals("track", dispatch.fields["operation"])
    assertEquals("user-1", dispatch.fields["user_id"])
    assertEquals("anon-1", dispatch.fields["anonymous_id"])
    assertEquals(listOf("email", "product_id"), dispatch.fields["properties"])
    val traceId = dispatch.fields["trace_id"] as String
    assertTrue(TRACE_ID.matches(traceId), traceId)

    assertEquals("INFO", delivered.level)
    assertEquals("analytics event delivered", delivered.message)
    assertEquals(
        mapOf(
            "event" to "Product Viewed",
            "operation" to "track",
            "provider" to "noop",
            "outcome" to "delivered",
            "trace_id" to traceId,
        ),
        delivered.fields - "latency_ms",
    )
    assertTrue((delivered.fields["latency_ms"] as Double) >= 0.0)
  }

  @Test
  fun `logs a provider failure at ERROR with the error`() = runTest {
    trackProductViewed(
        client(LoggingHook(logger), providers = listOf(NoopProvider(), FailingProvider())),
    )

    val failed = lines().single { it.message == "analytics event failed" }
    assertEquals("ERROR", failed.level)
    assertEquals("failing", failed.fields["provider"])
    assertEquals("failed", failed.fields["outcome"])
    assertEquals("backend down", failed.fields["error"])
    assertTrue(failed.fields["latency_ms"] is Double)
    assertEquals(3, lines().size)
    assertEquals(1, lines().map { it.fields["trace_id"] }.toSet().size)
    assertEquals(
        "backend down",
        appender.list.single { it.message == "analytics event failed" }.throwableProxy.message,
    )
  }

  @Test
  fun `gives each call its own trace ID`() = runTest {
    val c = client(LoggingHook(logger))
    trackProductViewed(c)
    trackProductViewed(c)
    val ids = lines().filter { it.message == "analytics event" }.map { it.fields["trace_id"] }
    assertEquals(2, ids.toSet().size)
  }

  @Test
  fun `logs property values only when asked to`() = runTest {
    trackProductViewed(client(LoggingHook(logger, propertyValues = true)))
    assertEquals(
        mapOf("product_id" to "SKU-1", "email" to "a@example.com"),
        lines().first().fields["properties"],
    )
  }

  @Test
  fun `uses the trace ID from traceId, and generates one when it returns nothing`() = runTest {
    var active: String? = "4bf92f3577b34da6a3ce929d0e0e4736"
    val c = client(LoggingHook(logger, traceId = { active }))

    c.track(Event("Clicked"))
    assertEquals(listOf(active, active), lines().map { it.fields["trace_id"] })

    appender.list.clear()
    active = ""
    c.track(Event("Clicked"))
    val (dispatch, delivered) = lines()
    assertTrue(TRACE_ID.matches(dispatch.fields["trace_id"] as String))
    assertEquals(dispatch.fields["trace_id"], delivered.fields["trace_id"])
  }

  @Test
  fun `success lines use the configured level, failures always ERROR`() = runTest {
    // The logger shows INFO and up; the hook logs successes at DEBUG, so only the failure is
    // written. It still has the call's trace ID and latency.
    trackProductViewed(
        client(
            LoggingHook(logger, level = Level.DEBUG),
            providers = listOf(NoopProvider(), FailingProvider()),
        ),
    )
    val only = lines().single()
    assertEquals("analytics event failed", only.message)
    assertTrue(TRACE_ID.matches(only.fields["trace_id"] as String))
    assertTrue("latency_ms" in only.fields)
  }

  @Test
  fun `identify is logged with trait names`() = runTest {
    client(LoggingHook(logger)).identify("user-1", mapOf("plan" to "pro"))
    val dispatch = lines().first()
    assertEquals("\$identify", dispatch.fields["event"])
    assertEquals("identify", dispatch.fields["operation"])
    assertEquals(listOf("plan"), dispatch.fields["properties"])
    assertEquals("analytics event delivered", lines()[1].message)
  }

  private fun dropAll() = SamplingHook { SamplingPolicy(SamplingStrategy.RANDOM, 0.0) }

  @Test
  fun `an event dropped before the hook leaves no line`() = runTest {
    trackProductViewed(client(dropAll(), LoggingHook(logger)))
    assertTrue(lines().isEmpty())
  }

  @Test
  fun `an event dropped after the hook is logged as dropped, never as a failure`() = runTest {
    trackProductViewed(client(LoggingHook(logger), dropAll()))
    assertEquals(
        listOf("analytics event", "analytics event dropped"),
        lines().map { it.message },
    )
    val (dispatch, dropped) = lines()
    assertEquals("INFO", dropped.level)
    assertEquals("Product Viewed", dropped.fields["event"])
    assertEquals("track", dropped.fields["operation"])
    assertEquals("dropped", dropped.fields["outcome"])
    assertEquals("sampling policy", dropped.fields["drop_reason"])
    assertEquals(dispatch.fields["trace_id"], dropped.fields["trace_id"])
    assertFalse("provider" in dropped.fields)
  }

  @Test
  fun `a drop without a reason has no drop_reason field`() = runTest {
    val drop =
        object : UnimplementedHook() {
          override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? =
              throw EventDroppedError()
        }
    trackProductViewed(client(LoggingHook(logger), drop))
    val dropped = lines().last()
    assertEquals("analytics event dropped", dropped.message)
    assertFalse("drop_reason" in dropped.fields)
  }

  @Test
  fun `an error that cancels the call is not logged as a drop`() = runTest {
    val fail =
        object : UnimplementedHook() {
          override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? =
              throw IllegalStateException("invalid event")
        }
    assertFailsWith<IllegalStateException> { trackProductViewed(client(LoggingHook(logger), fail)) }
    assertEquals(listOf("analytics event"), lines().map { it.message })
  }

  @Test
  fun `passes the event on unchanged and keeps earlier hooks' metadata`() = runTest {
    class Tagger : UnimplementedHook() {
      override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? =
          (hc.message as EventEnvelope).copy(metadata = mapOf("consent" to "granted"))
    }
    var seen: EventEnvelope? = null
    class Recorder : UnimplementedHook() {
      override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
        seen = hc.message as EventEnvelope
        return null
      }
    }
    client(Tagger(), LoggingHook(logger), Recorder()).track(Event("Clicked", mapOf("a" to 1)))

    assertEquals("Clicked", seen?.eventName)
    assertEquals(mapOf<String, Any?>("a" to 1), seen?.properties)
    assertEquals("granted", seen?.metadata?.get("consent"))
  }

  @Test
  fun `writes provider lines without latency or a made-up trace ID when a later hook drops its metadata`() =
      runTest {
        class Replacer : UnimplementedHook() {
          override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
            val env = hc.message as EventEnvelope
            return EventEnvelope(env.eventName, env.properties, env.context)
          }
        }
        client(LoggingHook(logger), Replacer()).track(Event("Clicked"))
        val delivered = lines().single { it.message == "analytics event delivered" }
        assertFalse("trace_id" in delivered.fields)
        assertFalse("latency_ms" in delivered.fields)
      }

  @Test
  fun `error never throws, even if the logger does`() = runTest {
    val broken =
        java.lang.reflect.Proxy.newProxyInstance(
            Logger::class.java.classLoader,
            arrayOf(Logger::class.java),
        ) { _, method, _ ->
          when (method.name) {
            "isEnabledForLevel" -> true
            else -> throw IllegalStateException("logger broken")
          }
        } as Logger
    val hook = LoggingHook(logger)
    // before/after use the working logger; error gets the broken one through a second hook.
    val result =
        client(
                hook,
                LoggingHook(broken, level = Level.TRACE).asErrorOnly(),
                providers = listOf(FailingProvider()),
            )
            .trackDetailed(Event("Clicked"))
    assertEquals(listOf("failing"), result.failed.map { it.providerName })
  }

  @Test
  fun `keeps lines of concurrent calls apart`() = runTest {
    val providers = listOf(NoopProvider(), NoopProvider(), FailingProvider())
    val c = client(LoggingHook(logger), providers = providers)
    coroutineScope { (1..20).map { async { trackProductViewed(c) } }.awaitAll() }

    val perTrace = lines().groupingBy { it.fields["trace_id"] }.eachCount()
    assertEquals(20, perTrace.size)
    assertTrue(perTrace.values.all { it == 1 + providers.size }, perTrace.toString())
  }
}

// Wraps a hook so only its error stage runs, to put a throwing logger behind error() alone.
private fun Hook.asErrorOnly(): Hook {
  val inner = this
  return object : UnimplementedHook() {
    override fun error(hc: HookContext, err: Throwable, hints: HookHints) =
        inner.error(hc, err, hints)
  }
}
