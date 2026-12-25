package io.eventspec.analytics

import kotlin.test.*
import kotlinx.coroutines.test.runTest

class ProviderOverridesTest {
  @Test
  fun `renames per destination, the destination name winning over the type name`() = runTest {
    val ga4 = CaptureProvider("ga4")
    val ga4Eu = CaptureProvider("ga4")
    val amp = CaptureProvider("amplitude")
    val seen = mutableListOf<Map<String, Any?>>()
    val observer =
        object : Hook {
          override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
            seen += (hc.message as EventEnvelope).properties
            return null
          }
        }
    val client =
        Client(
            ClientOptions(
                providers = listOf(ga4, amp),
                namedProviders = mapOf("ga4-eu" to ga4Eu),
                hooks = listOf(observer),
            ),
        )
    val props = mapOf("product_id" to "p1", "price" to 9.5)
    client.track(
        Event("Product Viewed", props),
        TrackOptions(
            providerOverrides =
                mapOf(
                    "ga4" to ProviderOverride("view_item", mapOf("product_id" to "item_id")),
                    "ga4-eu" to ProviderOverride("view_item_eu", mapOf("product_id" to "item")),
                ),
        ),
    )
    ga4.tracked.single().let {
      assertEquals("view_item", it.eventName)
      assertEquals(mapOf("item_id" to "p1", "price" to 9.5), it.properties)
    }
    ga4Eu.tracked.single().let {
      assertEquals("view_item_eu", it.eventName)
      assertEquals(mapOf("item" to "p1", "price" to 9.5), it.properties)
    }
    amp.tracked.single().let {
      assertEquals("Product Viewed", it.eventName)
      assertEquals(props, it.properties)
    }
    assertEquals<List<Map<String, Any?>>>(listOf(props), seen)
  }

  @Test
  fun `type name applies to a named provider`() = runTest {
    val eu = CaptureProvider("ga4")
    Client(ClientOptions(namedProviders = mapOf("ga4-eu" to eu)))
        .track(
            Event("A", mapOf("a" to 1)),
            TrackOptions(
                providerOverrides = mapOf("ga4" to ProviderOverride("b", mapOf("a" to "x"))),
            ),
        )
    assertEquals("b", eu.tracked.single().eventName)
    assertEquals(mapOf("x" to 1), eu.tracked.single().properties)
  }

  @Test
  fun `swaps names, and a renamed property replaces one sent under the new name`() = runTest {
    val p = CaptureProvider("ga4")
    val client = Client(ClientOptions(providers = listOf(p)))
    val props = mapOf("a" to 1, "b" to 2, "c" to 3)
    client.track(
        Event("E", props),
        TrackOptions(
            providerOverrides =
                mapOf(
                    "ga4" to
                        ProviderOverride(
                            propertyMap = mapOf("a" to "b", "b" to "a", "missing" to "m"),
                        ),
                ),
        ),
    )
    assertEquals(mapOf("a" to 2, "b" to 1, "c" to 3), p.tracked.single().properties)

    client.track(
        Event("E", props),
        TrackOptions(
            providerOverrides = mapOf("ga4" to ProviderOverride(propertyMap = mapOf("a" to "c"))),
        ),
    )
    assertEquals(mapOf("b" to 2, "c" to 1), p.tracked[1].properties)
  }

  @Test
  fun `renames traits and page properties, not their names`() = runTest {
    val p = CaptureProvider("ga4")
    val client = Client(ClientOptions(providers = listOf(p)))
    val opts =
        TrackOptions(
            providerOverrides =
                mapOf("ga4" to ProviderOverride("ignored", mapOf("plan" to "tier"))),
        )
    client.identify("u1", mapOf("plan" to "pro"), opts)
    client.group("g1", mapOf("plan" to "pro"), opts)
    client.page("Home", mapOf("plan" to "pro"), opts)
    assertEquals(mapOf("tier" to "pro"), p.identified.single().traits)
    assertEquals("g1", p.grouped.single().groupId)
    assertEquals(mapOf("tier" to "pro"), p.grouped.single().traits)
    assertEquals("Home", p.paged.single().name)
    assertEquals(mapOf("tier" to "pro"), p.paged.single().properties)
  }

  @Test
  fun `no overrides leaves the call unchanged`() = runTest {
    val p = CaptureProvider("ga4")
    Client(ClientOptions(providers = listOf(p))).track(Event("E", mapOf("a" to 1)))
    assertEquals("E", p.tracked.single().eventName)
    assertEquals(mapOf("a" to 1), p.tracked.single().properties)
  }
}
