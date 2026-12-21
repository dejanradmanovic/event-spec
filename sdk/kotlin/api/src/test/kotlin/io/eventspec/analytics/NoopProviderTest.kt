package io.eventspec.analytics

import kotlin.test.*
import kotlinx.coroutines.test.runTest

class NoopProviderTest {
  @Test
  fun reportsEveryCapabilityUnderTheNameNoop() {
    val meta = NoopProvider().metadata()
    assertEquals("noop", meta.name)
    assertEquals(ProviderCapabilities(), meta.capabilities)
    assertTrue(NoopProvider().hooks().isEmpty())
  }

  @Test
  fun acceptsEveryOperationThroughAClient() = runTest {
    val client = Client(ClientOptions(providers = listOf(NoopProvider())))
    val result = client.trackDetailed(Event("Order Completed", mapOf("total" to 1)))
    assertEquals(emptyList(), result.failed)
    assertEquals(listOf("noop"), result.success.map { it.providerName })
    client.identify("u1", mapOf("plan" to "pro"))
    client.group("g1")
    client.page("Home")
    client.alias("u1", "anon")
    client.flush()
  }
}
