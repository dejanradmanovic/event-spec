package io.eventspec.analytics

import kotlin.test.*
import kotlinx.coroutines.test.runTest

class ContextPropertiesTest {
  private val session =
      EventSchema("Session Started", contextProperties = listOf("user_id", "session_id"))

  @Test
  fun `a listed context property the context lacks is a violation`() = runTest {
    val p = CaptureProvider()
    val client =
        Client(
            ClientOptions(
                providers = listOf(p),
                hooks = listOf(SchemaValidationHook({ session })),
                context = AnalyticsContext(attributes = mapOf("locale" to "en")),
            ),
        )
    val err = assertFailsWith<ValidationError> { client.track(Event("Session Started")) }
    assertTrue("context.user_id" in err.message!! && "context.session_id" in err.message!!)
    assertTrue(p.tracked.isEmpty())

    client.track(
        Event("Session Started"),
        TrackOptions(
            contextOverride =
                AnalyticsContext(userId = "u1", attributes = mapOf("session_id" to "s1")),
        ),
    )
    assertEquals(1, p.tracked.size)
  }

  @Test
  fun `warn mode reports the violation and sends the event`() = runTest {
    val p = CaptureProvider()
    val warned = mutableListOf<ValidationViolation>()
    val hook =
        SchemaValidationHook(
            { session.copy(mode = ValidationMode.WARN) },
            onWarn = { _, v -> warned += v },
        )
    Client(ClientOptions(providers = listOf(p), hooks = listOf(hook)))
        .track(
            Event("Session Started"),
            TrackOptions(contextOverride = AnalyticsContext(userId = "u1")),
        )
    assertEquals(1, p.tracked.size)
    assertEquals(listOf("context.session_id"), warned.map { it.field })
  }

  @Test
  fun `contextProperties attaches only the listed attributes and the identity`() = runTest {
    val seen = mutableListOf<AnalyticsContext>()
    val observer =
        object : Hook {
          override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
            seen += hc.context
            return null
          }
        }
    val client =
        Client(
            ClientOptions(
                providers = listOf(CaptureProvider()),
                hooks = listOf(observer),
                context =
                    AnalyticsContext(
                        userId = "u1",
                        anonymousId = "a1",
                        attributes = mapOf("session_id" to "s1", "locale" to "en", "plan" to "pro"),
                    ),
            ),
        )
    client.track(Event("A"), TrackOptions(contextProperties = listOf("session_id", "user_id")))
    client.track(Event("B"))
    val (narrowed, all) = seen
    assertEquals("u1" to "a1", narrowed.userId to narrowed.anonymousId)
    assertEquals(mapOf<String, Any?>("session_id" to "s1"), narrowed.attributes)
    assertEquals(setOf("session_id", "locale", "plan"), all.attributes.keys)
  }
}
