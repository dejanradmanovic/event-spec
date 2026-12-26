// The Event Spec views: Events, Sources and Destinations, from the server's catalog.
import * as vscode from 'vscode';
import {
  destinationNodes,
  eventNodes,
  registryLabel,
  sourceNodes,
  type CatalogNode,
} from './catalogModel';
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
  // workspaceView has no items: its welcome content is the workspace's buttons, and its
  // description the registry.
  private readonly workspaceView: vscode.TreeView<CatalogNode>;
  private readonly disposables: vscode.Disposable[] = [];
  catalog: Catalog | undefined;
  // filter is the Events view's search: only events matching it are listed.
  filter = '';

  constructor(private readonly server: Server) {
    this.eventsView = vscode.window.createTreeView('eventSpec.events', {
      treeDataProvider: this.events,
      showCollapseAll: true,
    });
    this.workspaceView = vscode.window.createTreeView('eventSpec.workspace', {
      treeDataProvider: new NodeProvider(),
    });
    this.disposables.push(
      this.workspaceView,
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
    );
  }

  async refresh(): Promise<void> {
    const client = await this.server.ready();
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
      this.workspaceView.description = undefined;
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
    this.sources.set(sourceNodes(catalog));
    this.destinations.set(destinationNodes(catalog));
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
    const nodes = eventNodes(catalog, this.filter);
    this.workspaceView.description = registryLabel(catalog.registry);
    this.eventsView.description = this.filter ? `\u201c${this.filter}\u201d` : undefined;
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
async function open(node: CatalogNode): Promise<void> {
  if (!node.uri) return;
  const uri = vscode.Uri.parse(node.uri);
  const line = node.line ? node.line - 1 : 0;
  const selection = new vscode.Range(line, 0, line, 0);
  await vscode.window.showTextDocument(uri, { selection, preview: true });
}
