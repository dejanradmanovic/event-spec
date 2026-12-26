package io.eventspec.eclipse;

import static io.eventspec.eclipse.CatalogModel.destinationNodes;
import static io.eventspec.eclipse.CatalogModel.eventNodes;
import static io.eventspec.eclipse.CatalogModel.registryLabel;
import static io.eventspec.eclipse.CatalogModel.sourceNodes;
import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;

import io.eventspec.eclipse.CatalogModel.FileStates;
import io.eventspec.eclipse.CatalogModel.Node;
import io.eventspec.eclipse.Protocol.Catalog;
import io.eventspec.eclipse.Protocol.Destination;
import io.eventspec.eclipse.Protocol.Event;
import io.eventspec.eclipse.Protocol.Location;
import io.eventspec.eclipse.Protocol.Registry;
import io.eventspec.eclipse.Protocol.Source;
import io.eventspec.eclipse.Protocol.Usage;
import io.eventspec.eclipse.Protocol.Version;
import java.util.List;
import java.util.Set;
import org.junit.Test;

public class CatalogModelTest {
  private static Version version(String v, String status, Boolean published) {
    return new Version(v, status, "file:///w/specs/ns/ev/" + v + ".yaml", false, published);
  }

  private static Version version(String v, String status) {
    return version(v, status, null);
  }

  private static Registry registry(String mode) {
    return new Registry(mode, null, null, null, null, null);
  }

  private static Catalog catalog(String mode, List<Usage> usage, Version... versions) {
    return new Catalog(
        registry(mode),
        List.of(new Event("checkout", "order_placed", "Order Placed", List.of(versions), usage)),
        List.of(
            new Source(
                "web", "typescript", List.of("checkout/**"), "file:///w/sources/web.yaml", false)),
        List.of(
            new Destination("amp", "amplitude", "event-spec:/server/destinations/amp.yaml", true)));
  }

  private static Catalog catalog(String mode, Version... versions) {
    return catalog(mode, List.of(), versions);
  }

  private static Node onlyEvent(Catalog c, FileStates states) {
    List<Node> namespaces = eventNodes(c, "", states);
    assertEquals(1, namespaces.size());
    assertEquals(1, namespaces.get(0).children().size());
    return namespaces.get(0).children().get(0);
  }

  @Test
  public void groupsEventsByNamespaceWithVersionsNewestFirst() {
    List<Node> namespaces =
        eventNodes(
            catalog("local", version("1-0-0", "active"), version("1-1-0", "draft")),
            "",
            FileStates.NONE);
    Node ns = namespaces.get(0);
    assertEquals("checkout", ns.label());
    assertEquals("1 event", ns.description());
    Node ev = ns.children().get(0);
    assertEquals("order_placed", ev.label());
    assertEquals(List.of("1-1-0", "1-0-0"), ev.children().stream().map(Node::label).toList());
    assertTrue(ev.has("local"));
    assertTrue(ev.has("latest-draft"));
  }

  @Test
  public void aLocalDraftLatestVersionIsDiscardable() {
    Node ev =
        onlyEvent(
            catalog("local", version("1-0-0", "active"), version("1-1-0", "draft")),
            FileStates.NONE);
    assertTrue(ev.children().get(0).has("discardable"));
    assertFalse(ev.children().get(1).has("discardable"));
  }

  @Test
  public void anUncommittedLatestVersionIsDiscardableWhateverItsStatus() {
    Catalog c = catalog("git", version("1-0-0", "active"), version("2-0-0", "deleted"));
    FileStates states = uri -> uri.endsWith("2-0-0.yaml") ? "uncommitted" : null;
    assertTrue(onlyEvent(c, states).children().get(0).has("discardable"));
    assertFalse(onlyEvent(c, FileStates.NONE).children().get(0).has("discardable"));
  }

  @Test
  public void anUnpublishedServerVersionIsDiscardable() {
    Catalog c =
        catalog("server", version("1-0-0", "active", true), version("1-1-0", "active", false));
    Node latest = onlyEvent(c, FileStates.NONE).children().get(0);
    assertEquals("active \u00b7 not published", latest.description());
    assertTrue(latest.has("unpublished"));
    assertTrue(latest.has("discardable"));
  }

  @Test
  public void marksAnEventNoSourceCalls() {
    Catalog c =
        catalog("local", List.of(new Usage("web", false, null)), version("1-0-0", "active"));
    Node ev = onlyEvent(c, FileStates.NONE);
    assertTrue(ev.warning());
    assertEquals("Order Placed \u00b7 unused", ev.description());
    assertEquals("not called", ev.children().get(ev.children().size() - 1).description());
  }

  @Test
  public void listsEachCallWhenThereAreSeveral() {
    var calls =
        List.of(new Location("file:///w/src/a.ts", 3), new Location("file:///w/src/b.ts", 9));
    Catalog c =
        catalog("local", List.of(new Usage("web", true, calls)), version("1-0-0", "active"));
    Node ev = onlyEvent(c, FileStates.NONE);
    Node usage = ev.children().get(ev.children().size() - 1);
    assertEquals("2 calls", usage.description());
    assertEquals(List.of("a.ts:3", "b.ts:9"), usage.children().stream().map(Node::label).toList());
    assertEquals(Integer.valueOf(3), usage.line());
  }

  @Test
  public void filtersByEveryWord() {
    Catalog c = catalog("local", version("1-0-0", "active"));
    assertEquals(1, eventNodes(c, "order checkout", FileStates.NONE).size());
    assertEquals(1, eventNodes(c, "PLACED", FileStates.NONE).size());
    assertEquals(0, eventNodes(c, "order refund", FileStates.NONE).size());
  }

  @Test
  public void sourcesAndDestinationsCarryTheirFileState() {
    Catalog c = catalog("server", version("1-0-0", "active"));
    Node source = sourceNodes(c, uri -> "changed").get(0);
    assertEquals(Set.of("source", "file", "changed"), source.words());
    assertEquals("typescript", source.description());
    Node dest = destinationNodes(c, uri -> "changed").get(0);
    assertEquals(Set.of("destination", "readonly"), dest.words());
  }

  @Test
  public void labelsTheRegistry() {
    assertEquals("local", registryLabel(registry("local")));
    assertEquals(
        "git \u00b7 main @ 3baa54e",
        registryLabel(new Registry("git", null, "main", "3baa54e9f0", null, null)));
    assertEquals(
        "server \u00b7 registry.acme.dev",
        registryLabel(
            new Registry("server", null, null, null, "https://registry.acme.dev/api", null)));
  }
}
