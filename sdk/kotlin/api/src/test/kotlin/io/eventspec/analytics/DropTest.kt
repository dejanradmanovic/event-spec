package io.eventspec.analytics

import java.io.File
import kotlin.test.*
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.*

// Runs the cases of hooks/testdata/drop_vectors.json, which every SDK runs
// (analytics/drop_vectors_test.go in Go). Change them there, for every SDK.
class DropTest {
  @BeforeTest
  fun setUp() {
    setGlobalContext(AnalyticsContext())
    setGlobalProvider()
  }

  private val vectors: JsonArray by lazy {
    val path =
        System.getProperty("eventspec.dropVectors")
            ?: fail("system property eventspec.dropVectors is not set (see build.gradle.kts)")
    Json.parseToJsonElement(File(path).readText()).jsonArray
  }

  // Acts out one of a vector's hooks, and counts the before calls of the call.
  private class VectorHook(private val action: String, private val calls: IntArray) :
      UnimplementedHook() {
    override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
      calls[0]++
      if (action.startsWith("drop:")) throw EventDroppedError(action.removePrefix("drop:"))
      if (action.startsWith("fail:")) throw IllegalStateException(action.removePrefix("fail:"))
      return null
    }
  }

  // Keeps the error its complete received.
  private class CompleteRecorder : UnimplementedHook() {
    var error: Throwable? = null

    override fun complete(hc: HookContext, error: Throwable?) {
      this.error = error
    }
  }

  @Test
  fun `drop vectors`() = runTest {
    assertTrue(vectors.isNotEmpty())
    for (v in vectors.map { it.jsonObject }) {
      val name = v.getValue("name").jsonPrimitive.content
      val operation = v.getValue("operation").jsonPrimitive.content
      val expect = v.getValue("expect").jsonObject
      val wantError = expect.getValue("error").jsonPrimitive.boolean
      val wantDropped = expect.getValue("dropped").jsonPrimitive.boolean
      val wantReason = expect.getValue("reason").jsonPrimitive.content

      val calls = IntArray(1)
      val completed = CompleteRecorder()
      val hooks =
          listOf(completed) +
              v.getValue("hooks").jsonArray.map { VectorHook(it.jsonPrimitive.content, calls) }
      val capture = CaptureProvider()
      val client = Client(ClientOptions(providers = listOf(capture), hooks = hooks))

      val thrown = runCatching {
        when (operation) {
          "track" -> {
            val res = client.trackDetailed(Event("Order Completed"))
            assertEquals(wantDropped, res.dropped, "$name: result dropped")
            assertEquals(wantReason, res.dropReason, "$name: result drop reason")
          }
          "identify" -> client.identify("user-1")
          else -> fail("$name: unknown operation $operation")
        }
      }
          .exceptionOrNull()
      if (thrown is AssertionError) throw thrown
      assertEquals(wantError, thrown != null, "$name: error $thrown")
      val drop = completed.error as? EventDroppedError
      assertEquals(wantDropped, drop != null, "$name: complete saw a drop")
      assertEquals(wantReason, drop?.reason.orEmpty(), "$name: complete saw drop reason")
      assertEquals(
          expect.getValue("before_calls").jsonPrimitive.int,
          calls[0],
          "$name: before calls",
      )
      assertEquals(
          expect.getValue("provider_calls").jsonPrimitive.int,
          capture.tracked.size + capture.identified.size,
          "$name: provider calls",
      )
    }
  }

  @Test
  fun `the drop error's message carries its reason`() {
    assertEquals("event dropped", EventDroppedError().message)
    assertEquals("event dropped: no consent", EventDroppedError("no consent").message)
  }

  @Test
  fun `a sampled-out event is a drop`() = runTest {
    val err: Throwable = SampledError()
    assertIs<EventDroppedError>(err)
    assertEquals("sampling policy", (err as EventDroppedError).reason)

    val capture = CaptureProvider()
    val sampling = SamplingHook { SamplingPolicy(SamplingStrategy.RANDOM, 0.0) }
    val client = Client(ClientOptions(providers = listOf(capture), hooks = listOf(sampling)))
    client.track(Event("Clicked"))
    val res = client.trackDetailed(Event("Clicked"))
    assertTrue(res.dropped)
    assertEquals("sampling policy", res.dropReason)
    assertTrue(res.success.isEmpty() && res.failed.isEmpty())
    assertTrue(capture.tracked.isEmpty())
  }
}
