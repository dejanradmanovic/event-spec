package io.eventspec.analytics

import kotlin.test.*
import kotlinx.coroutines.test.runTest

class DraftTest {
  @BeforeTest
  fun setUp() {
    setGlobalContext(AnalyticsContext())
    setGlobalProvider()
  }

  private suspend fun callAll(client: Client) {
    val draft = TrackOptions(status = EventStatus.DRAFT)
    client.track(Event("Wishlist Shared", status = EventStatus.DRAFT))
    client.identify("u1", mapOf("plan" to "pro"), draft)
    client.group("g1", opts = draft)
    client.page("Pricing", opts = draft)
    client.alias("u1", "anon-1", draft)
  }

  @Test
  fun `draft calls are dropped by default`() = runTest {
    val p = CaptureProvider()
    callAll(Client(ClientOptions(providers = listOf(p))))
    assertEquals(
        0,
        p.tracked.size + p.identified.size + p.grouped.size + p.paged.size + p.aliased.size,
    )
  }

  @Test
  fun `draft calls are sent with allowDraftDispatch`() = runTest {
    val p = CaptureProvider()
    callAll(Client(ClientOptions(providers = listOf(p), allowDraftDispatch = true)))
    assertEquals(
        listOf(1, 1, 1, 1, 1),
        listOf(p.tracked.size, p.identified.size, p.grouped.size, p.paged.size, p.aliased.size),
    )
  }

  @Test
  fun `noop drops a call even with allowDraftDispatch`() = runTest {
    val p = CaptureProvider()
    val client = Client(ClientOptions(providers = listOf(p), allowDraftDispatch = true))
    client.track(Event("Active"), TrackOptions(noop = true))
    client.track(Event("Beta", status = EventStatus.DRAFT), TrackOptions(noop = true))
    assertTrue(p.tracked.isEmpty())
  }

  @Test
  fun `draft calls run no hooks`() = runTest {
    val p = CaptureProvider()
    var ran = false
    val hook =
        object : Hook {
          override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
            ran = true
            return null
          }
        }
    Client(ClientOptions(providers = listOf(p), hooks = listOf(hook)))
        .track(Event("Beta", status = EventStatus.DRAFT))
    assertFalse(ran)
  }
}
