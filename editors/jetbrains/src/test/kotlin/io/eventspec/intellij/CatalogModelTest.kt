package io.eventspec.intellij

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class CatalogModelTest {
  private fun version(
      v: String,
      status: String,
      readOnly: Boolean = false,
      published: Boolean? = null,
  ) =
      CatalogVersion(
          version = v,
          status = status,
          uri = "file:///w/specs/ns/ev/$v.yaml",
          readOnly = readOnly,
          published = published,
      )

  private fun catalog(
      mode: String,
      vararg versions: CatalogVersion,
      usage: List<CatalogUsage> = emptyList(),
  ) =
      Catalog(
          registry = CatalogRegistry(mode = mode),
          events =
              listOf(
                  CatalogEvent(
                      "checkout",
                      "order_placed",
                      "Order Placed",
                      versions.toList(),
                      usage,
                  ),
              ),
          sources =
              listOf(
                  CatalogSource(
                      "web",
                      "typescript",
                      listOf("checkout/**"),
                      "file:///w/sources/web.yaml",
                  ),
              ),
          destinations =
              listOf(
                  CatalogDestination(
                      "amp",
                      "amplitude",
                      "event-spec:/server/destinations/amp.yaml",
                      readOnly = true,
                  ),
              ),
      )

  @Test
  fun groupsEventsByNamespaceWithVersionsNewestFirst() {
    val ns =
        eventNodes(catalog("local", version("1-0-0", "active"), version("1-1-0", "draft"))).single()
    assertEquals("checkout", ns.label)
    assertEquals("1 event", ns.description)
    val ev = ns.children.single()
    assertEquals("order_placed", ev.label)
    assertEquals(listOf("1-1-0", "1-0-0"), ev.children.map { it.label })
    assertTrue(ev.has("local"))
    assertTrue(ev.has("latest-draft"))
  }

  @Test
  fun aLocalDraftLatestVersionIsDiscardable() {
    val ev =
        eventNodes(catalog("local", version("1-0-0", "active"), version("1-1-0", "draft")))
            .single()
            .children
            .single()
    assertTrue(ev.children[0].has("discardable"))
    assertFalse(ev.children[1].has("discardable"))
  }

  @Test
  fun anUncommittedLatestVersionIsDiscardableWhateverItsStatus() {
    val c = catalog("git", version("1-0-0", "active"), version("2-0-0", "deleted"))
    val states: FileStates = { if (it.endsWith("2-0-0.yaml")) "uncommitted" else null }
    val ev = eventNodes(c, states = states).single().children.single()
    assertTrue(ev.children[0].has("discardable"))
    assertFalse(eventNodes(c).single().children.single().children[0].has("discardable"))
  }

  @Test
  fun anUnpublishedServerVersionIsDiscardable() {
    val c =
        catalog(
            "server",
            version("1-0-0", "active", published = true),
            version("1-1-0", "active", published = false),
        )
    val latest = eventNodes(c).single().children.single().children[0]
    assertEquals("active · not published", latest.description)
    assertTrue(latest.has("unpublished"))
    assertTrue(latest.has("discardable"))
  }

  @Test
  fun marksAnEventNoSourceCalls() {
    val c =
        catalog(
            "local",
            version("1-0-0", "active"),
            usage = listOf(CatalogUsage("web", used = false)),
        )
    val ev = eventNodes(c).single().children.single()
    assertTrue(ev.warning)
    assertEquals("Order Placed · unused", ev.description)
    assertEquals("not called", ev.children.last().description)
  }

  @Test
  fun listsEachCallWhenThereAreSeveral() {
    val calls =
        listOf(CatalogLocation("file:///w/src/a.ts", 3), CatalogLocation("file:///w/src/b.ts", 9))
    val c =
        catalog(
            "local",
            version("1-0-0", "active"),
            usage = listOf(CatalogUsage("web", true, calls)),
        )
    val usage = eventNodes(c).single().children.single().children.last()
    assertEquals("2 calls", usage.description)
    assertEquals(listOf("a.ts:3", "b.ts:9"), usage.children.map { it.label })
  }

  @Test
  fun filtersByEveryWord() {
    val c = catalog("local", version("1-0-0", "active"))
    assertEquals(1, eventNodes(c, "order checkout").size)
    assertEquals(1, eventNodes(c, "PLACED").size)
    assertEquals(0, eventNodes(c, "order refund").size)
  }

  @Test
  fun sourcesAndDestinationsCarryTheirFileState() {
    val c = catalog("server", version("1-0-0", "active"))
    val source = sourceNodes(c) { "changed" }.single()
    assertEquals(setOf("source", "file", "changed"), source.words)
    assertEquals("typescript", source.description)
    val dest = destinationNodes(c) { "changed" }.single()
    assertEquals(setOf("destination", "readonly"), dest.words)
  }

  @Test
  fun labelsTheRegistry() {
    assertEquals("local", registryLabel(CatalogRegistry(mode = "local")))
    assertEquals(
        "git · main @ 3baa54e",
        registryLabel(CatalogRegistry(mode = "git", ref = "main", commit = "3baa54e9f0")),
    )
    assertEquals(
        "server · registry.acme.dev",
        registryLabel(CatalogRegistry(mode = "server", url = "https://registry.acme.dev/api")),
    )
  }
}
