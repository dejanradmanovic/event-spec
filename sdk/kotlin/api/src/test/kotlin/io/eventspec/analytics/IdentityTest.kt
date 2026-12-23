package io.eventspec.analytics

import kotlin.test.*
import kotlinx.coroutines.test.runTest

// identify and alias give hooks the user they name when no context names one, as in Swift.
class IdentityTest {
  @BeforeTest
  fun setUp() {
    setGlobalContext(AnalyticsContext())
    setGlobalProvider()
  }

  // Records the user ID each stage sees.
  private class UserHook : UnimplementedHook() {
    val seenBefore = mutableListOf<String>()
    val seenMessage = mutableListOf<String>()
    val seenAfter = mutableListOf<String>()

    override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
      seenBefore += hc.context.userId
      seenMessage += (hc.message as EventEnvelope).context.userId
      return null
    }

    override suspend fun after(hc: HookContext, result: HookResult, hints: HookHints) {
      synchronized(seenAfter) { seenAfter += hc.context.userId }
    }
  }

  @Test
  fun `identify and alias give hooks the identified user when no context names one`() = runTest {
    val provider = CaptureProvider()
    val hook = UserHook()
    val client = Client(ClientOptions(providers = listOf(provider), hooks = listOf(hook)))

    client.identify("user-1", mapOf("plan" to "pro"))
    client.alias("user-2", "anon-1")
    client.track(Event("Clicked"))

    val want = listOf("user-1", "user-2", "")
    assertEquals(want, hook.seenBefore)
    assertEquals(want, hook.seenMessage)
    assertEquals(want, hook.seenAfter)
    assertEquals("user-1", provider.identified.single().userId)
    assertEquals("user-2", provider.aliased.single().userId)
  }

  @Test
  fun `an ambient user is kept`() = runTest {
    val provider = CaptureProvider()
    val hook = UserHook()
    val client =
        Client(
            ClientOptions(
                providers = listOf(provider),
                hooks = listOf(hook),
                context = AnalyticsContext(userId = "ambient"),
            ),
        )

    client.identify("user-1")
    client.alias("user-2", "anon-1")

    assertEquals(listOf("ambient", "ambient"), hook.seenBefore)
    // The messages carry the explicit user, as before.
    assertEquals("user-1", provider.identified.single().userId)
    assertEquals("user-2", provider.aliased.single().userId)
  }
}
