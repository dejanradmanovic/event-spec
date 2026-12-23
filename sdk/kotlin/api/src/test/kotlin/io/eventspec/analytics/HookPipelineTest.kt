package io.eventspec.analytics

import kotlin.test.*
import kotlinx.coroutines.test.runTest

// Hook pipeline parity with Go and TypeScript: hooks get the event envelope, a replaced envelope
// reaches later hooks and providers, and every operation runs the hooks.
class HookPipelineTest {
  @BeforeTest
  fun setUp() {
    setGlobalContext(AnalyticsContext())
    setGlobalProvider()
  }

  // Adds key=true to the properties of the envelope it is given.
  private class AddProperty(private val key: String) : UnimplementedHook() {
    override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
      val env = hc.message as EventEnvelope
      return env.copy(properties = env.properties + (key to true))
    }
  }

  // Records the message of every stage.
  private class Recorder : UnimplementedHook() {
    val before = mutableListOf<HookContext>()
    val after = mutableListOf<HookContext>()
    val errors = mutableListOf<HookContext>()
    val finally = mutableListOf<HookContext>()

    override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
      before += hc
      return null
    }

    override suspend fun after(hc: HookContext, result: HookResult, hints: HookHints) {
      synchronized(after) { after += hc }
    }

    override fun error(hc: HookContext, err: Throwable, hints: HookHints) {
      synchronized(errors) { errors += hc }
    }

    override fun finally(hc: HookContext, result: HookResult, hints: HookHints) {
      synchronized(finally) { finally += hc }
    }
  }

  private class Cancel : UnimplementedHook() {
    override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? =
        throw IllegalStateException("cancelled")
  }

  @Test
  fun `before receives the event envelope with the properties and merged context`() = runTest {
    val rec = Recorder()
    val client =
        Client(
            ClientOptions(
                providers = listOf(CaptureProvider()),
                hooks = listOf(rec),
                context = AnalyticsContext(userId = "user-1"),
            ),
        )
    client.track(Event("Product Viewed", mapOf("product_id" to "SKU-1")))

    val env = rec.before.single().message as EventEnvelope
    assertEquals("Product Viewed", env.eventName)
    assertEquals(mapOf("product_id" to "SKU-1"), env.properties)
    assertEquals("user-1", env.context.userId)
  }

  @Test
  fun `a replaced envelope is the next hook's message and what providers receive`() = runTest {
    val p = CaptureProvider()
    val client =
        Client(
            ClientOptions(
                providers = listOf(p),
                hooks = listOf(AddProperty("first"), AddProperty("second")),
            ),
        )
    client.track(Event("Clicked", mapOf("a" to 1)))

    assertEquals(mapOf("a" to 1, "first" to true, "second" to true), p.tracked.single().properties)
  }

  @Test
  fun `the caller's properties map is not modified`() = runTest {
    val props = mutableMapOf<String, Any?>("a" to 1)
    val client =
        Client(
            ClientOptions(providers = listOf(CaptureProvider()), hooks = listOf(AddProperty("b"))),
        )
    client.track(Event("Clicked", props))
    assertEquals(mapOf<String, Any?>("a" to 1), props)
  }

  @Test
  fun `a context replaced by a hook reaches the provider message`() = runTest {
    class Reidentify : UnimplementedHook() {
      override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
        val env = hc.message as EventEnvelope
        return env.copy(context = env.context.copy(userId = "rewritten"))
      }
    }
    val p = CaptureProvider()
    val client = Client(ClientOptions(providers = listOf(p), hooks = listOf(Reidentify())))
    client.track(Event("Clicked"))
    assertEquals("rewritten", p.tracked.single().userId)
  }

  @Test
  fun `after, error and finally get the final envelope and the provider name`() = runTest {
    val rec = Recorder()
    val client =
        Client(
            ClientOptions(
                providers = listOf(CaptureProvider("ok"), FailingProvider()),
                hooks = listOf(AddProperty("tagged"), rec),
            ),
        )
    client.track(Event("Clicked"))

    val after = rec.after.single()
    assertEquals("ok", after.provider)
    assertEquals(mapOf<String, Any?>("tagged" to true), (after.message as EventEnvelope).properties)

    val error = rec.errors.single()
    assertEquals("failing", error.provider)
    assertTrue(error.message is EventEnvelope)

    assertEquals(setOf("ok", "failing"), rec.finally.map { it.provider }.toSet())
  }

  @Test
  fun `identify, group, page and alias run the hooks`() = runTest {
    val rec = Recorder()
    val p = CaptureProvider()
    val client = Client(ClientOptions(providers = listOf(p), hooks = listOf(rec, AddProperty("x"))))

    client.identify("user-1", mapOf("plan" to "pro"))
    client.group("acme", mapOf("tier" to "gold"))
    client.page("Home", mapOf("path" to "/"))
    client.alias("user-1", "anon-1")

    assertEquals(
        listOf(
            "identify" to "\$identify",
            "group" to "\$group",
            "page" to "\$page",
            "alias" to "\$alias",
        ),
        rec.before.map { it.operation to it.eventName },
    )
    assertEquals(mapOf("plan" to "pro", "x" to true), p.identified.single().traits)
    assertEquals(mapOf("tier" to "gold", "x" to true), p.grouped.single().traits)
    assertEquals(mapOf("path" to "/", "x" to true), p.paged.single().properties)
    assertEquals("anon-1", p.aliased.single().previousId)
    assertEquals(4, rec.after.size)
  }

  @Test
  fun `a before hook can cancel identify`() = runTest {
    val p = CaptureProvider()
    val client = Client(ClientOptions(providers = listOf(p), hooks = listOf(Cancel())))
    assertFailsWith<IllegalStateException> { client.identify("user-1") }
    assertTrue(p.identified.isEmpty())
  }

  @Test
  fun `identify reaches every provider before throwing a provider failure`() = runTest {
    class FailingIdentify : CaptureProvider("failing") {
      override suspend fun identify(msg: IdentifyMessage) = throw RuntimeException("down")
    }
    val ok = CaptureProvider("ok")
    val rec = Recorder()
    val client =
        Client(ClientOptions(providers = listOf(FailingIdentify(), ok), hooks = listOf(rec)))

    val err = assertFailsWith<RuntimeException> { client.identify("user-1") }
    assertEquals("down", err.message)
    assertEquals(1, ok.identified.size)
    assertEquals("failing", rec.errors.single().provider)
  }

  @Test
  fun `the validation hook validates the event's properties`() = runTest {
    var seen: Map<String, Any?>? = null
    val hook = ValidationHook { _, props ->
      seen = props
      if ("product_id" in props) null else "product_id is required"
    }
    val p = CaptureProvider()
    val client = Client(ClientOptions(providers = listOf(p), hooks = listOf(hook)))

    client.track(Event("Product Viewed", mapOf("product_id" to "SKU-1")))
    assertEquals(mapOf<String, Any?>("product_id" to "SKU-1"), seen)

    assertFailsWith<ValidationError> { client.track(Event("Product Viewed")) }
    assertEquals(1, p.tracked.size)
  }
}
