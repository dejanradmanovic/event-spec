// Turns the server's catalog into the nodes of the Event Spec views. No vscode import, so it
// is tested on its own; catalogView.ts makes TreeItems of the nodes.
import type { Catalog, CatalogEvent, CatalogRegistry, CatalogVersion } from './protocol';

export interface CatalogNode {
  id: string;
  label: string;
  description?: string;
  tooltip?: string;
  // A codicon name, and optionally a theme colour for it.
  icon: string;
  color?: string;
  // Space-separated words that menus match with viewItem =~ /\bword\b/.
  contextValue: string;
  // The file or registry item the node opens, at line (1-based) when set.
  uri?: string;
  line?: number;
  children?: CatalogNode[];
  expanded?: boolean;
}

// FileStates says how a workspace file differs from the last commit: 'changed' or
// 'uncommitted', which a source's or destination's
// contextValue carries so it can be reverted, and which makes an event's latest version
// discardable when it was never committed.
export type FileStates = (uri: string) => string | undefined;

const statusIcon: Record<string, { icon: string; color?: string }> = {
  draft: { icon: 'edit' },
  active: { icon: 'pass', color: 'testing.iconPassed' },
  deprecated: { icon: 'warning', color: 'list.warningForeground' },
  deleted: { icon: 'trash', color: 'disabledForeground' },
};

// registryLabel describes where the catalog comes from, for the Events view's description.
export function registryLabel(r: CatalogRegistry): string {
  switch (r.mode) {
    case 'git': {
      const at = r.commit ? ` @ ${r.commit.slice(0, 7)}` : '';
      return `git${r.ref ? ` · ${r.ref}` : ''}${at}`;
    }
    case 'server': {
      let host = r.url ?? '';
      try {
        host = new URL(host).host;
      } catch {
        // keep the URL as given
      }
      return host ? `server · ${host}` : 'server';
    }
    default:
      return r.mode || 'local';
  }
}

// versionNode is a version of ev; discardable when it has never been released, so its file
// can go: a version a server registry doesn't have yet, or the latest version while it's a
// draft in a local registry or its file has never been committed, as when deprecating or
// deleting the event just made it. A released version never changes, so it stays.
function versionNode(ev: CatalogEvent, v: CatalogVersion, discardable: boolean): CatalogNode {
  const notes = [v.status];
  if (v.published === false) notes.push('not published');
  if (v.readOnly) notes.push('read-only');
  const words = ['version', v.readOnly ? 'readonly' : 'file'];
  if (v.published === false && !v.readOnly) words.push('unpublished');
  if (discardable && !v.readOnly) words.push('discardable');
  const look = statusIcon[v.status] ?? { icon: 'circle-outline' };
  return {
    id: `event:${ev.namespace}/${ev.name}@${v.version}`,
    label: v.version,
    description: notes.join(' · '),
    tooltip: `${ev.namespace}/${ev.name}@${v.version}`,
    icon: look.icon,
    color: look.color,
    contextValue: words.join(' '),
    uri: v.uri,
  };
}

function eventNode(ev: CatalogEvent, mode: string, states?: FileStates): CatalogNode {
  const id = `event:${ev.namespace}/${ev.name}`;
  const last = ev.versions.length - 1;
  const unreleased = (v: CatalogVersion, i: number) =>
    v.published === false ||
    (i === last &&
      !v.readOnly &&
      ((mode === 'local' && v.status === 'draft') || states?.(v.uri) === 'uncommitted'));
  const children = ev.versions.map((v, i) => versionNode(ev, v, unreleased(v, i))).reverse(); // newest first
  for (const u of ev.usage) {
    const calls = u.locations.length;
    children.push({
      id: `${id}:usage:${u.source}`,
      label: u.source,
      description: u.used ? `${calls} call${calls === 1 ? '' : 's'}` : 'not called',
      tooltip: u.used
        ? `${u.source} calls ${ev.namespace}/${ev.name}`
        : `${u.source} includes ${ev.namespace}/${ev.name} but its code doesn't call it`,
      icon: u.used ? 'references' : 'circle-slash',
      color: u.used ? undefined : 'list.warningForeground',
      contextValue: 'usage',
      uri: u.locations[0]?.uri,
      line: u.locations[0]?.line,
      children:
        calls > 1
          ? u.locations.map((l, i) => ({
              id: `${id}:usage:${u.source}:${i}`,
              label: `${l.uri.split('/').pop()}:${l.line}`,
              tooltip: l.uri,
              icon: 'location',
              contextValue: 'location',
              uri: l.uri,
              line: l.line,
            }))
          : undefined,
    });
  }
  const unused = ev.usage.length > 0 && ev.usage.every((u) => !u.used);
  // Menus match these: "local" when the workspace has a version file to make the next one
  // from, and the latest version's status.
  const words = ['event'];
  if (ev.versions.some((v) => !v.readOnly)) words.push('local');
  const latest = ev.versions[ev.versions.length - 1];
  if (latest) words.push(`latest-${latest.status}`);
  return {
    id,
    label: ev.name,
    description: [ev.eventName, unused ? 'unused' : undefined].filter(Boolean).join(' · '),
    tooltip: ev.eventName
      ? `${ev.namespace}/${ev.name}: ${ev.eventName}`
      : `${ev.namespace}/${ev.name}`,
    icon: 'symbol-event',
    color: unused ? 'list.warningForeground' : undefined,
    contextValue: words.join(' '),
    children,
  };
}

// matchesEvent: every word of query is in the event's namespace/name or its event name,
// ignoring case.
export function matchesEvent(ev: CatalogEvent, query: string): boolean {
  const text = `${ev.namespace}/${ev.name} ${ev.eventName ?? ''}`.toLowerCase();
  return query
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((word) => text.includes(word));
}

// eventNodes groups the events by namespace, only those matching filter when it is set.
export function eventNodes(c: Catalog, filter = '', states?: FileStates): CatalogNode[] {
  const byNamespace = new Map<string, CatalogEvent[]>();
  for (const ev of c.events) {
    if (filter && !matchesEvent(ev, filter)) continue;
    const list = byNamespace.get(ev.namespace) ?? [];
    list.push(ev);
    byNamespace.set(ev.namespace, list);
  }
  return [...byNamespace].map(([ns, events]) => ({
    id: `namespace:${ns}`,
    label: ns,
    description: `${events.length} event${events.length === 1 ? '' : 's'}`,
    icon: 'symbol-namespace',
    contextValue: 'namespace',
    children: events.map((ev) => eventNode(ev, c.registry.mode, states)),
    expanded: true,
  }));
}

function fileWords(kind: string, readOnly: boolean, uri: string, states?: FileStates): string {
  if (readOnly) return `${kind} readonly`;
  const state = states?.(uri);
  return state ? `${kind} file ${state}` : `${kind} file`;
}

export function sourceNodes(c: Catalog, states?: FileStates): CatalogNode[] {
  return c.sources.map((s) => ({
    id: `source:${s.name}`,
    label: s.name,
    description: s.language,
    tooltip: s.events.length ? `${s.name} sends ${s.events.join(', ')}` : s.name,
    icon: 'package',
    contextValue: fileWords('source', s.readOnly, s.uri, states),
    uri: s.uri,
  }));
}

export function destinationNodes(c: Catalog, states?: FileStates): CatalogNode[] {
  return c.destinations.map((d) => ({
    id: `destination:${d.name}`,
    label: d.name,
    description: d.provider,
    icon: 'send',
    contextValue: fileWords('destination', d.readOnly, d.uri, states),
    uri: d.uri,
  }));
}
