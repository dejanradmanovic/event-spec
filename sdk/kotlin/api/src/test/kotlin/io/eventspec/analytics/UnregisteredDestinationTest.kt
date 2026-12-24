package io.eventspec.analytics

import kotlin.test.*
import kotlinx.coroutines.test.runTest

class UnregisteredDestinationTest {
  @Test
  fun `warns once per name, also across transactions`() = runTest {
    val warnings = mutableListOf<String>()
    val p = CaptureProvider("amplitude")
    val client = Client(ClientOptions(providers = listOf(p), onWarning = { warnings += it }))
    client.track(Event("A"), TrackOptions(destinations = listOf("amplitude", "amp")))
    client.track(Event("A"), TrackOptions(destinations = listOf("amp")))
    client
        .withTransaction(AnalyticsContext())
        .track(Event("B"), TrackOptions(destinations = listOf("amp")))
    assertEquals(1, warnings.size)
    assertContains(warnings.single(), "\"amp\"")
    assertContains(warnings.single(), "\"A\"")
    assertEquals(1, p.tracked.size)
  }

  @Test
  fun `no warning when every name matches or there is no list`() = runTest {
    val warnings = mutableListOf<String>()
    val client =
        Client(
            ClientOptions(
                providers = listOf(CaptureProvider("amplitude")),
                onWarning = { warnings += it },
            ),
        )
    client.track(Event("A"), TrackOptions(destinations = listOf("amplitude")))
    client.track(Event("A"))
    assertEquals(emptyList(), warnings)
  }
}
