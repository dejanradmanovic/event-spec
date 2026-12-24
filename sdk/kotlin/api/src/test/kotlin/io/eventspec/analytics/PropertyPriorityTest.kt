package io.eventspec.analytics

import kotlin.test.*
import kotlinx.coroutines.test.runTest

class PropertyPriorityTest {
  private val attributes =
      mapOf(
          "plan" to "ctx-plan",
          "device" to
              mapOf("model" to "ctx-model", "os" to "ios", "screen" to mapOf("w" to 1, "h" to 2)),
      )
  private val properties =
      mapOf(
          "plan" to "event-plan",
          "device" to mapOf("model" to "event-model", "screen" to mapOf("w" to 9)),
          "label" to "x",
      )

  private suspend fun sent(priority: PropertyPriority?): Map<String, Any?> {
    val p = CaptureProvider()
    val seen = mutableListOf<Map<String, Any?>>()
    val observer =
        object : Hook {
          override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
            seen += (hc.message as EventEnvelope).properties
            return null
          }
        }
    Client(
            ClientOptions(
                providers = listOf(p),
                hooks = listOf(observer),
                context = AnalyticsContext(attributes = attributes),
            ),
        )
        .track(Event("A", properties), TrackOptions(propertyPriority = priority))
    assertEquals(properties, seen.single())
    return p.tracked.single().properties
  }

  @Test
  fun `event wins by default`() = runTest {
    assertEquals(properties, sent(null))
    assertEquals(properties, sent(PropertyPriority.EVENT_WINS))
  }

  @Test
  fun `context wins takes the context value`() = runTest {
    assertEquals(properties + attributes, sent(PropertyPriority.CONTEXT_WINS))
  }

  @Test
  fun `merge merges maps key by key, the event winning`() = runTest {
    assertEquals(
        mapOf(
            "plan" to "event-plan",
            "device" to
                mapOf(
                    "model" to "event-model",
                    "os" to "ios",
                    "screen" to mapOf("w" to 9, "h" to 2),
                ),
            "label" to "x",
        ),
        sent(PropertyPriority.MERGE),
    )
  }
}
