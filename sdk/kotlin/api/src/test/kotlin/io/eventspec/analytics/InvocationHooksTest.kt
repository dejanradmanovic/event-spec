package io.eventspec.analytics

import kotlin.test.*
import kotlinx.coroutines.test.runTest

// TrackOptions.hooks: hooks for one call, which generated code uses for client validation.
class InvocationHooksTest {
  @BeforeTest
  fun setUp() {
    setGlobalContext(AnalyticsContext())
    setGlobalProvider()
  }

  private class Log(private val id: String, private val log: MutableList<String>) :
      UnimplementedHook() {
    override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
      synchronized(log) { log += "$id:before" }
      return null
    }

    override suspend fun after(hc: HookContext, result: HookResult, hints: HookHints) {
      synchronized(log) { log += "$id:after" }
    }
  }

  @Test
  fun `invocation hooks run between client and provider hooks, for that call only`() = runTest {
    val log = mutableListOf<String>()
    val provider =
        object : CaptureProvider() {
          override fun hooks(): List<Hook> = listOf(Log("provider", log))
        }
    val client =
        Client(ClientOptions(providers = listOf(provider), hooks = listOf(Log("client", log))))

    client.track(Event("E"), TrackOptions(hooks = listOf(Log("call", log))))
    assertEquals(
        listOf(
            "client:before",
            "call:before",
            "provider:before",
            "provider:after",
            "call:after",
            "client:after",
        ),
        log,
    )

    log.clear()
    client.track(Event("E"))
    assertEquals(listOf("client:before", "provider:before", "provider:after", "client:after"), log)
  }

  @Test
  fun `a validation hook for the call drops a strict violation and sends a warn one`() = runTest {
    val qty = mapOf("qty" to PropertySchema(PropertyType.INTEGER, required = true))
    val schemas =
        mapOf(
            "Strict" to EventSchema("Strict", properties = qty),
            "Warn" to EventSchema("Warn", properties = qty, mode = ValidationMode.WARN),
        )
    val warnings = mutableListOf<String>()
    val hook = SchemaValidationHook({ schemas[it] }, onWarn = { name, _ -> warnings += name })
    val p = CaptureProvider()
    val client = Client(ClientOptions(providers = listOf(p)))
    val opts = TrackOptions(hooks = listOf(hook))

    assertFailsWith<ValidationError> { client.track(Event("Strict", mapOf("qty" to "two")), opts) }
    client.track(Event("Warn", mapOf("qty" to "two")), opts)
    client.track(Event("Strict", mapOf("qty" to 2)), opts)

    assertEquals(listOf("Warn", "Strict"), p.tracked.map { it.eventName })
    assertEquals(listOf("Warn"), warnings)
  }
}
