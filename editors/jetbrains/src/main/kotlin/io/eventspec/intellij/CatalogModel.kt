// Turns the server's catalog into the nodes of the Event Spec tool window. No IDE API, so it is
// tested on its own; CatalogTree makes tree nodes of them. It builds the same tree as the VS
// Code extension's catalogModel.ts.
package io.eventspec.intellij

/** What a node is, for its icon. */
enum class NodeIcon {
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

data class CatalogNode(
    val id: String,
    val label: String,
    val description: String = "",
    val tooltip: String? = null,
    val icon: NodeIcon,
    /** Shown as a warning: an event no source calls, a source that doesn't call one. */
    val warning: Boolean = false,
    /** What the node is and can do, which actions match: source, file, discardable, … */
    val words: Set<String> = emptySet(),
    /** The file or registry item the node opens, at line (1-based) when set. */
    val uri: String? = null,
    val line: Int? = null,
    val children: List<CatalogNode> = emptyList(),
    val expanded: Boolean = false,
) {
  fun has(word: String) = word in words
}

/**
 * How a workspace file differs from the last commit: "changed" or "uncommitted". A source's or
 * destination's node carries it, so it can be reverted, and an event's latest version is
 * discardable when it was never committed.
 */
typealias FileStates = (uri: String) -> String?

private val statusIcon =
    mapOf(
        "draft" to NodeIcon.DRAFT,
        "active" to NodeIcon.ACTIVE,
        "deprecated" to NodeIcon.DEPRECATED,
        "deleted" to NodeIcon.DELETED,
    )

/** Describes where the catalog comes from, for the tool window's title. */
fun registryLabel(r: CatalogRegistry?): String {
  if (r == null) return ""
  return when (r.mode) {
    "git" ->
        buildString {
          append("git")
          r.ref?.takeIf { it.isNotEmpty() }?.let { append(" · ").append(it) }
          r.commit?.takeIf { it.isNotEmpty() }?.let { append(" @ ").append(it.take(7)) }
        }
    "server" -> {
      val url = r.url.orEmpty()
      val host = runCatching { java.net.URI(url).host }.getOrNull() ?: url
      if (host.isEmpty()) "server" else "server · $host"
    }
    else -> r.mode?.takeIf { it.isNotEmpty() } ?: "local"
  }
}

/** Every word of query is in the event's namespace/name or its event name, ignoring case. */
fun matchesEvent(ev: CatalogEvent, query: String): Boolean {
  val haystack = "${ev.namespace}/${ev.name} ${ev.eventName.orEmpty()}".lowercase()
  return query.lowercase().split(Regex("\\s+")).filter { it.isNotEmpty() }.all { it in haystack }
}

/**
 * A version is discardable when it has never been released, so its file can go: a version a server
 * registry doesn't have yet, or the latest version while it's a draft in a local registry or its
 * file has never been committed. A released version never changes, so it stays.
 */
private fun versionNode(ev: CatalogEvent, v: CatalogVersion, discardable: Boolean): CatalogNode {
  val notes = mutableListOf(v.status)
  if (v.published == false) notes += "not published"
  if (v.readOnly) notes += "read-only"
  val words = mutableSetOf("version", if (v.readOnly) "readonly" else "file")
  if (v.published == false && !v.readOnly) words += "unpublished"
  if (discardable && !v.readOnly) words += "discardable"
  return CatalogNode(
      id = "event:${ev.id}@${v.version}",
      label = v.version,
      description = notes.joinToString(" · "),
      tooltip = "${ev.id}@${v.version}",
      icon = statusIcon[v.status] ?: NodeIcon.VERSION,
      words = words,
      uri = v.uri,
  )
}

private fun eventNode(ev: CatalogEvent, mode: String?, states: FileStates?): CatalogNode {
  val id = "event:${ev.id}"
  val versions = ev.versions.orEmpty()
  val last = versions.size - 1
  fun unreleased(v: CatalogVersion, i: Int) =
      v.published == false ||
          (i == last &&
              !v.readOnly &&
              ((mode == "local" && v.status == "draft") || states?.invoke(v.uri) == "uncommitted"))
  val children =
      versions
          .mapIndexed { i, v -> versionNode(ev, v, unreleased(v, i)) }
          .reversed()
          .toMutableList()
  for (u in ev.usage.orEmpty()) {
    val locations = u.locations.orEmpty()
    val calls = locations.size
    children +=
        CatalogNode(
            id = "$id:usage:${u.source}",
            label = u.source,
            description = if (u.used) "$calls call${if (calls == 1) "" else "s"}" else "not called",
            tooltip =
                if (u.used) "${u.source} calls ${ev.id}"
                else "${u.source} includes ${ev.id} but its code doesn't call it",
            icon = if (u.used) NodeIcon.USAGE else NodeIcon.UNCALLED,
            warning = !u.used,
            words = setOf("usage"),
            uri = locations.firstOrNull()?.uri,
            line = locations.firstOrNull()?.line,
            children =
                if (calls > 1)
                    locations.mapIndexed { i, l ->
                      CatalogNode(
                          id = "$id:usage:${u.source}:$i",
                          label = "${l.uri.substringAfterLast('/')}:${l.line}",
                          tooltip = l.uri,
                          icon = NodeIcon.LOCATION,
                          words = setOf("location"),
                          uri = l.uri,
                          line = l.line,
                      )
                    }
                else emptyList(),
        )
  }
  val usage = ev.usage.orEmpty()
  val unused = usage.isNotEmpty() && usage.none { it.used }
  // "local" when the workspace has a version file to make the next one from, and the latest
  // version's status.
  val words = mutableSetOf("event")
  if (versions.any { !it.readOnly }) words += "local"
  versions.lastOrNull()?.let { words += "latest-${it.status}" }
  return CatalogNode(
      id = id,
      label = ev.name,
      description =
          listOfNotNull(ev.eventName?.takeIf { it.isNotEmpty() }, if (unused) "unused" else null)
              .joinToString(" · "),
      tooltip = if (ev.eventName.isNullOrEmpty()) ev.id else "${ev.id}: ${ev.eventName}",
      icon = NodeIcon.EVENT,
      warning = unused,
      words = words,
      children = children,
  )
}

/** The Events tab: a node per namespace, with its events, filtered by filter when set. */
fun eventNodes(c: Catalog, filter: String = "", states: FileStates? = null): List<CatalogNode> {
  val byNamespace = linkedMapOf<String, MutableList<CatalogEvent>>()
  for (ev in c.events.orEmpty()) {
    if (filter.isNotBlank() && !matchesEvent(ev, filter)) continue
    byNamespace.getOrPut(ev.namespace) { mutableListOf() } += ev
  }
  return byNamespace.map { (ns, events) ->
    CatalogNode(
        id = "namespace:$ns",
        label = ns,
        description = "${events.size} event${if (events.size == 1) "" else "s"}",
        icon = NodeIcon.NAMESPACE,
        words = setOf("namespace"),
        children = events.map { eventNode(it, c.registry?.mode, states) },
        expanded = true,
    )
  }
}

private fun fileWords(
    kind: String,
    readOnly: Boolean,
    uri: String,
    states: FileStates?,
): Set<String> {
  if (readOnly) return setOf(kind, "readonly")
  val state = states?.invoke(uri)
  return if (state != null) setOf(kind, "file", state) else setOf(kind, "file")
}

fun sourceNodes(c: Catalog, states: FileStates? = null): List<CatalogNode> =
    c.sources.orEmpty().map { s ->
      val events = s.events.orEmpty()
      CatalogNode(
          id = "source:${s.name}",
          label = s.name,
          description = s.language,
          tooltip =
              if (events.isNotEmpty()) "${s.name} sends ${events.joinToString(", ")}" else s.name,
          icon = NodeIcon.SOURCE,
          words = fileWords("source", s.readOnly, s.uri, states),
          uri = s.uri,
      )
    }

fun destinationNodes(c: Catalog, states: FileStates? = null): List<CatalogNode> =
    c.destinations.orEmpty().map { d ->
      CatalogNode(
          id = "destination:${d.name}",
          label = d.name,
          description = d.provider,
          icon = NodeIcon.DESTINATION,
          words = fileWords("destination", d.readOnly, d.uri, states),
          uri = d.uri,
      )
    }
