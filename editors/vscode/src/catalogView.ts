// The Event Spec views: Events, Sources and Destinations, from the server's catalog.
import * as vscode from 'vscode';
import {
  destinationNodes,
  eventNodes,
  registryLabel,
  sourceNodes,
  type CatalogNode,
} from './catalogModel';
import { FormViewType } from './formEditor';
import type { GitChanges } from './git';
import { DocumentScheme, MethodCatalog, MethodDocument, type Catalog } from './protocol';
import { exists, WorkspaceFile, type Server } from './server';

class NodeProvider implements vscode.TreeDataProvider<CatalogNode> {
  private nodes: CatalogNode[] = [];
  private readonly changed = new vscode.EventEmitter<void>();
  readonly onDidChangeTreeData = this.changed.event;

  set(nodes: CatalogNode[]): void {
    this.nodes = nodes;
    this.changed.fire();
  }

  // find is the node with id, at any depth.
  find(id: string, nodes = this.nodes): CatalogNode | undefined {
    for (const n of nodes) {
      if (n.id === id) return n;
      const found = n.children && this.find(id, n.children);
      if (found) return found;
    }
    return undefined;
  }

  getChildren(node?: CatalogNode): CatalogNode[] {
    return node ? (node.children ?? []) : this.nodes;
  }

  getTreeItem(node: CatalogNode): vscode.TreeItem {
    const state = node.children?.length
      ? node.expanded
        ? vscode.TreeItemCollapsibleState.Expanded
        : vscode.TreeItemCollapsibleState.Collapsed
      : vscode.TreeItemCollapsibleState.None;
    const item = new vscode.TreeItem(node.label, state);
    item.id = node.id;
    item.description = node.description;
    item.tooltip = node.tooltip;
    item.contextValue = node.contextValue;
    item.iconPath = new vscode.ThemeIcon(
      node.icon,
      node.color ? new vscode.ThemeColor(node.color) : undefined,
    );
    if (node.uri) {
      item.resourceUri = vscode.Uri.parse(node.uri);
      item.command = {
        command: 'eventSpec.openItem',
        title: 'Open',
        arguments: [node],
      };
    }
    return item;
  }
}

// CatalogViews keeps the views in step with the server's catalog.
export class CatalogViews implements vscode.Disposable {
  private readonly events = new NodeProvider();
  private readonly sources = new NodeProvider();
  private readonly destinations = new NodeProvider();
  private readonly eventsView: vscode.TreeView<CatalogNode>;
  private readonly disposables: vscode.Disposable[] = [];
  catalog: Catalog | undefined;
  // filter is the Events view's search: only events matching it are listed.
  filter = '';

  constructor(
    private readonly server: Server,
    private readonly git: GitChanges,
  ) {
    this.eventsView = vscode.window.createTreeView('eventSpec.events', {
      treeDataProvider: this.events,
      showCollapseAll: true,
    });
    this.disposables.push(
      this.eventsView,
      vscode.window.createTreeView('eventSpec.sources', { treeDataProvider: this.sources }),
      vscode.window.createTreeView('eventSpec.destinations', {
        treeDataProvider: this.destinations,
      }),
      vscode.workspace.registerTextDocumentContentProvider(DocumentScheme, {
        provideTextDocumentContent: async (uri) => {
          const client = await server.need();
          const result = await client.sendRequest<{ text: string }>(MethodDocument, {
            uri: uri.toString(),
          });
          return result.text;
        },
      }),
      vscode.commands.registerCommand('eventSpec.openItem', (node: CatalogNode) => open(node)),
      server.onCatalogChanged(() => void this.refresh()),
      git.onDidChange(() => {
        this.showEvents();
        this.showFiles();
      }),
    );
  }

  async refresh(): Promise<void> {
    const client = await this.server.ready();
    await this.git.refresh();
    const root = this.server.root;
    const hasWorkspace = !!root && (await exists(vscode.Uri.joinPath(root, WorkspaceFile)));
    await vscode.commands.executeCommand('setContext', 'eventSpec.hasWorkspace', hasWorkspace);
    if (!client || !hasWorkspace || !this.server.capability('catalog')) {
      this.catalog = undefined;
      this.events.set([]);
      this.sources.set([]);
      this.destinations.set([]);
      this.eventsView.description = undefined;
      this.eventsView.message = undefined;
      return;
    }
    let catalog: Catalog;
    try {
      catalog = await client.sendRequest<Catalog>(MethodCatalog);
    } catch (err) {
      this.eventsView.message = `Couldn't read the catalog: ${err instanceof Error ? err.message : err}`;
      return;
    }
    this.catalog = catalog;
    await vscode.commands.executeCommand(
      'setContext',
      'eventSpec.registryMode',
      catalog.registry.mode,
    );
    this.showEvents();
    this.showFiles();
  }

  // showFiles lists the sources and destinations, marking the files changed since the last
  // commit.
  private showFiles(): void {
    const catalog = this.catalog;
    if (!catalog) return;
    const states = (uri: string) => this.git.state(uri);
    this.sources.set(sourceNodes(catalog, states));
    this.destinations.set(destinationNodes(catalog, states));
  }

  // node is the node with id the views show now, for the end-to-end tests.
  node(id: string): CatalogNode | undefined {
    return this.events.find(id) ?? this.sources.find(id) ?? this.destinations.find(id);
  }

  // setFilter lists only the events matching filter; empty lists them all.
  async setFilter(filter: string): Promise<void> {
    this.filter = filter.trim();
    await vscode.commands.executeCommand('setContext', 'eventSpec.eventsFiltered', !!this.filter);
    this.showEvents();
  }

  private showEvents(): void {
    const catalog = this.catalog;
    if (!catalog) return;
    const nodes = eventNodes(catalog, this.filter, (uri) => this.git.state(uri));
    const registry = registryLabel(catalog.registry);
    this.eventsView.description = this.filter
      ? `\u201c${this.filter}\u201d${registry ? ` · ${registry}` : ''}`
      : registry;
    this.eventsView.message =
      catalog.registry.error ??
      (this.filter && nodes.length === 0
        ? `No events match \u201c${this.filter}\u201d.`
        : undefined);
    this.events.set(nodes);
  }

  dispose(): void {
    for (const d of this.disposables) d.dispose();
  }
}

// open shows a node's file, or a registry item's read-only copy, at its line.
// open opens a node: a workspace file in the form editor, a call in the code at its line, and a
// registry item without a file read-only, as text.
async function open(node: CatalogNode): Promise<void> {
  if (!node.uri) return;
  const uri = vscode.Uri.parse(node.uri);
  if (/\bfile\b/.test(node.contextValue)) {
    await vscode.commands.executeCommand('vscode.openWith', uri, FormViewType, { preview: true });
    return;
  }
  const line = node.line ? node.line - 1 : 0;
  const selection = new vscode.Range(line, 0, line, 0);
  await vscode.window.showTextDocument(uri, { selection, preview: true });
}
