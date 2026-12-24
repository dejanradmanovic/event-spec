package io.eventspec.analytics

import kotlin.test.*
import kotlinx.coroutines.test.runTest

class DestinationsTest {
  @Test
  fun `sends only to providers whose destination name is listed`() = runTest {
    val amp = CaptureProvider("amplitude")
    val eu = CaptureProvider("amplitude")
    val seg = CaptureProvider("segment")
    val client =
        Client(
            ClientOptions(
                providers = listOf(amp, seg),
                namedProviders = mapOf("amplitude-eu" to eu),
            ),
        )
    fun counts() = listOf(amp.tracked.size, eu.tracked.size, seg.tracked.size)

    // Matched by type name, and by the name given at registration.
    client.track(Event("A"), TrackOptions(destinations = listOf("amplitude", "amplitude-eu")))
    assertEquals(listOf(1, 1, 0), counts())

    // A provider registered under a name isn't matched by its type name.
    client.track(Event("B"), TrackOptions(destinations = listOf("segment")))
    assertEquals(listOf(1, 1, 1), counts())

    // No destinations, or an empty list: every provider.
    client.track(Event("C"))
    client.track(Event("D"), TrackOptions(destinations = emptyList()))
    assertEquals(listOf(3, 3, 3), counts())
  }

  @Test
  fun `sends nothing when no provider matches, and applies to identify`() = runTest {
    val amp = CaptureProvider("amplitude")
    val seg = CaptureProvider("segment")
    val client = Client(ClientOptions(providers = listOf(amp, seg)))
    val res = client.trackDetailed(Event("A"), TrackOptions(destinations = listOf("warehouse")))
    assertTrue(res.success.isEmpty())
    assertEquals(0, amp.tracked.size + seg.tracked.size)

    client
        .withTransaction(AnalyticsContext())
        .identify(
            "u1",
            emptyMap(),
            TrackOptions(destinations = listOf("segment")),
        )
    assertEquals(0, amp.identified.size)
    assertEquals(1, seg.identified.size)
  }
}
