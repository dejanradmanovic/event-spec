// Turns the server's catalog into the nodes of the Event Spec view. No Eclipse API, so it is
// tested on its own. It builds the same tree as the VS Code extension's catalogModel.ts and the
// JetBrains plugin's CatalogModel.kt.
package io.eventspec.eclipse;

import static io.eventspec.eclipse.Protocol.orEmpty;

import io.eventspec.eclipse.Protocol.Catalog;
import io.eventspec.eclipse.Protocol.Event;
import io.eventspec.eclipse.Protocol.Location;
import io.eventspec.eclipse.Protocol.Registry;
import io.eventspec.eclipse.Protocol.Usage;
import io.eventspec.eclipse.Protocol.Version;
import java.net.URI;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.function.Function;

public final class CatalogModel {
  private CatalogModel() {}

  /** What a node is, for its icon. */
  public enum NodeIcon {
    NAMESPACE,
    EVENT,
    DRAFT,
    ACTIVE,
    DEPRECATED,
    DELETED,
    VERSION,
    USAGE,
    UNCALLED,
    LOCATION,
    SOURCE,
    DESTINATION,
  }

  /**
   * A node of the view. words say what it is and can do, which commands match: source, file,
   * discardable, … It opens uri, at line (1-based) when set.
   */
  public record Node(
      String id,
      String label,
      String description,
      String tooltip,
      NodeIcon icon,
      boolean warning,
      Set<String> words,
      String uri,
      Integer line,
      List<Node> children,
      boolean expanded) {
    public boolean has(String word) {
      return words.contains(word);
    }

    static Node leaf(
        String id,
        String label,
        String description,
        String tooltip,
        NodeIcon icon,
        Set<String> words,
        String uri) {
      return new Node(
          id, label, description, tooltip, icon, false, words, uri, null, List.of(), false);
    }
  }

  /**
   * How a workspace file differs from the last commit, by its URI: "changed" or "uncommitted", or
   * null. A source's or destination's node carries it, so it can be reverted, and an event's latest
   * version is discardable when it was never committed.
   */
  public interface FileStates extends Function<String, String> {
    FileStates NONE = uri -> null;
  }

  private static final Map<String, NodeIcon> STATUS_ICON =
      Map.of(
          "draft", NodeIcon.DRAFT,
          "active", NodeIcon.ACTIVE,
          "deprecated", NodeIcon.DEPRECATED,
          "deleted", NodeIcon.DELETED);

  /** Describes where the catalog comes from, for the view's status line. */
  public static String registryLabel(Registry r) {
    if (r == null) return "";
    String mode = orEmpty(r.mode());
    switch (mode) {
      case "git" -> {
        var b = new StringBuilder("git");
        if (!orEmpty(r.ref()).isEmpty()) b.append(" · ").append(r.ref());
        String commit = orEmpty(r.commit());
        if (!commit.isEmpty()) b.append(" @ ").append(commit, 0, Math.min(7, commit.length()));
        return b.toString();
      }
      case "server" -> {
        String url = orEmpty(r.url());
        String host;
        try {
          host = URI.create(url).getHost();
        } catch (IllegalArgumentException e) {
          host = null;
        }
        if (host == null) host = url;
        return host.isEmpty() ? "server" : "server · " + host;
      }
      default -> {
        return mode.isEmpty() ? "local" : mode;
      }
    }
  }

  /** Every word of query is in the event's namespace/name or its event name, ignoring case. */
  public static boolean matchesEvent(Event ev, String query) {
    String haystack =
        (orEmpty(ev.namespace()) + "/" + orEmpty(ev.name()) + " " + orEmpty(ev.eventName()))
            .toLowerCase(Locale.ROOT);
    for (String word : query.toLowerCase(Locale.ROOT).split("\\s+")) {
      if (!word.isEmpty() && !haystack.contains(word)) return false;
    }
    return true;
  }

  /**
   * A version is discardable when it has never been released, so its file can go: a version a
   * server registry doesn't have yet, or the latest version while it's a draft in a local registry
   * or its file has never been committed. A released version never changes, so it stays.
   */
  private static Node versionNode(Event ev, Version v, boolean discardable) {
    List<String> notes = new ArrayList<>();
    notes.add(orEmpty(v.status()));
    if (Boolean.FALSE.equals(v.published())) notes.add("not published");
    if (v.readOnly()) notes.add("read-only");
    Set<String> words = new LinkedHashSet<>();
    words.add("version");
    words.add(v.readOnly() ? "readonly" : "file");
    if (Boolean.FALSE.equals(v.published()) && !v.readOnly()) words.add("unpublished");
    if (discardable && !v.readOnly()) words.add("discardable");
    return Node.leaf(
        "event:" + ev.id() + "@" + v.version(),
        orEmpty(v.version()),
        String.join(" · ", notes),
        ev.id() + "@" + v.version(),
        STATUS_ICON.getOrDefault(orEmpty(v.status()), NodeIcon.VERSION),
        words,
        v.uri());
  }

  private static Node eventNode(Event ev, String mode, FileStates states) {
    String id = "event:" + ev.id();
    List<Version> versions = orEmpty(ev.versions());
    int last = versions.size() - 1;
    List<Node> children = new ArrayList<>();
    for (int i = 0; i < versions.size(); i++) {
      Version v = versions.get(i);
      boolean unreleased =
          Boolean.FALSE.equals(v.published())
              || (i == last
                  && !v.readOnly()
                  && (("local".equals(mode) && "draft".equals(v.status()))
                      || "uncommitted".equals(states.apply(v.uri()))));
      children.add(versionNode(ev, v, unreleased));
    }
    Collections.reverse(children);
    for (Usage u : orEmpty(ev.usage())) {
      List<Location> locations = orEmpty(u.locations());
      int calls = locations.size();
      List<Node> callNodes = new ArrayList<>();
      if (calls > 1) {
        for (int i = 0; i < calls; i++) {
          Location l = locations.get(i);
          String uri = orEmpty(l.uri());
          callNodes.add(
              new Node(
                  id + ":usage:" + u.source() + ":" + i,
                  uri.substring(uri.lastIndexOf('/') + 1) + ":" + l.line(),
                  "",
                  uri,
                  NodeIcon.LOCATION,
                  false,
                  Set.of("location"),
                  uri,
                  l.line(),
                  List.of(),
                  false));
        }
      }
      Location first = locations.isEmpty() ? null : locations.get(0);
      children.add(
          new Node(
              id + ":usage:" + u.source(),
              orEmpty(u.source()),
              u.used() ? calls + (calls == 1 ? " call" : " calls") : "not called",
              u.used()
                  ? u.source() + " calls " + ev.id()
                  : u.source() + " includes " + ev.id() + " but its code doesn't call it",
              u.used() ? NodeIcon.USAGE : NodeIcon.UNCALLED,
              !u.used(),
              Set.of("usage"),
              first == null ? null : first.uri(),
              first == null ? null : first.line(),
              callNodes,
              false));
    }
    List<Usage> usage = orEmpty(ev.usage());
    boolean unused = !usage.isEmpty() && usage.stream().noneMatch(Usage::used);
    // "local" when the workspace has a version file to make the next one from, and the latest
    // version's status.
    Set<String> words = new LinkedHashSet<>();
    words.add("event");
    if (versions.stream().anyMatch(v -> !v.readOnly())) words.add("local");
    if (!versions.isEmpty()) words.add("latest-" + versions.get(last).status());
    List<String> description = new ArrayList<>();
    if (!orEmpty(ev.eventName()).isEmpty()) description.add(ev.eventName());
    if (unused) description.add("unused");
    return new Node(
        id,
        orEmpty(ev.name()),
        String.join(" · ", description),
        orEmpty(ev.eventName()).isEmpty() ? ev.id() : ev.id() + ": " + ev.eventName(),
        NodeIcon.EVENT,
        unused,
        words,
        null,
        null,
        children,
        false);
  }

  /** The Events tab: a node per namespace, with its events, filtered by filter when set. */
  public static List<Node> eventNodes(Catalog c, String filter, FileStates states) {
    Map<String, List<Event>> byNamespace = new LinkedHashMap<>();
    for (Event ev : orEmpty(c.events())) {
      if (!filter.isBlank() && !matchesEvent(ev, filter)) continue;
      byNamespace.computeIfAbsent(orEmpty(ev.namespace()), k -> new ArrayList<>()).add(ev);
    }
    String mode = c.registry() == null ? null : c.registry().mode();
    List<Node> nodes = new ArrayList<>();
    byNamespace.forEach((ns, events) ->
        nodes.add(
            new Node(
                "namespace:" + ns,
                ns,
                events.size() + (events.size() == 1 ? " event" : " events"),
                null,
                NodeIcon.NAMESPACE,
                false,
                Set.of("namespace"),
                null,
                null,
                events.stream().map(ev -> eventNode(ev, mode, states)).toList(),
                true)));
    return nodes;
  }

  private static Set<String> fileWords(
      String kind, boolean readOnly, String uri, FileStates states) {
    if (readOnly) return Set.of(kind, "readonly");
    String state = states.apply(uri);
    return state != null ? Set.of(kind, "file", state) : Set.of(kind, "file");
  }

  public static List<Node> sourceNodes(Catalog c, FileStates states) {
    return orEmpty(c.sources()).stream()
        .map(s -> {
          List<String> events = orEmpty(s.events());
          return Node.leaf(
              "source:" + s.name(),
              orEmpty(s.name()),
              orEmpty(s.language()),
              events.isEmpty() ? s.name() : s.name() + " sends " + String.join(", ", events),
              NodeIcon.SOURCE,
              fileWords("source", s.readOnly(), s.uri(), states),
              s.uri());
        })
        .toList();
  }

  public static List<Node> destinationNodes(Catalog c, FileStates states) {
    return orEmpty(c.destinations()).stream()
        .map(d ->
            Node.leaf(
                "destination:" + d.name(),
                orEmpty(d.name()),
                orEmpty(d.provider()),
                null,
                NodeIcon.DESTINATION,
                fileWords("destination", d.readOnly(), d.uri(), states),
                d.uri()))
        .toList();
  }
}
