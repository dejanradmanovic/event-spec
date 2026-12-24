package io.eventspec.analytics

import kotlin.test.*
import kotlinx.coroutines.test.runTest

class MessageContextTest {
  private val attributes =
      mapOf(
          "ip" to "1.2.3.4",
          "user_agent" to "ua",
          "locale" to "en-US",
          "timezone" to "Europe/Belgrade",
          "app" to mapOf("name" to "shop", "build" to null),
          "device" to mapOf("model" to "Pixel 8"),
          "os" to "android",
          "session_id" to "s1",
          "missing" to null,
      )

  @Test
  fun `known attributes go to their fields and the rest to extra`() {
    assertEquals(
        MessageContext(
            ipAddress = "1.2.3.4",
            userAgent = "ua",
            locale = "en-US",
            timezone = "Europe/Belgrade",
            app = mapOf("name" to "shop"),
            device = mapOf("model" to "Pixel 8"),
            extra = mapOf("os" to "android", "session_id" to "s1"),
        ),
        buildMessageContext(AnalyticsContext(attributes = attributes)),
    )
  }

  @Test
  fun `no attributes give an empty context`() {
    assertEquals(MessageContext(), buildMessageContext(AnalyticsContext(userId = "u1")))
  }

  @Test
  fun `every operation passes the context to its provider`() = runTest {
    val p = CaptureProvider()
    val client =
        Client(
            ClientOptions(
                providers = listOf(p),
                context =
                    AnalyticsContext(attributes = mapOf("locale" to "en", "session_id" to "s1")),
            ),
        )
    client.track(Event("A"))
    client.identify("u1")
    client.group("g1")
    client.page("Home")
    client.alias("u1", "a1")
    val contexts =
        listOf(
            p.tracked.single().context,
            p.identified.single().context,
            p.grouped.single().context,
            p.paged.single().context,
            p.aliased.single().context,
        )
    val want = MessageContext(locale = "en", extra = mapOf("session_id" to "s1"))
    contexts.forEach { assertEquals(want, it) }
  }
}
