// Starts `event-spec lsp` and gives the rest of the extension its client.
import * as path from 'node:path';
import * as vscode from 'vscode';
import {
  LanguageClient,
  State,
  type LanguageClientOptions,
  type ServerOptions,
} from 'vscode-languageclient/node';
import { MethodCatalogChanged } from './protocol';

export const WorkspaceFile = 'event-spec.yaml';

// workspaceRoot is the folder the server works on: the first folder with an event-spec.yaml,
// which may be below a workspace folder in a monorepo, else the first workspace folder.
export async function workspaceRoot(): Promise<vscode.Uri | undefined> {
  const folders = vscode.workspace.workspaceFolders ?? [];
  for (const folder of folders) {
    const at = vscode.Uri.joinPath(folder.uri, WorkspaceFile);
    if (await exists(at)) return folder.uri;
  }
  const [found] = await vscode.workspace.findFiles(`**/${WorkspaceFile}`, '**/node_modules/**', 1);
  if (found) return vscode.Uri.joinPath(found, '..');
  return folders[0]?.uri;
}

export async function exists(uri: vscode.Uri): Promise<boolean> {
  try {
    await vscode.workspace.fs.stat(uri);
    return true;
  } catch {
    return false;
  }
}

function serverPath(): string {
  const configured = vscode.workspace.getConfiguration('eventSpec').get<string>('server.path');
  return configured?.trim() || 'event-spec';
}

// Server owns the language client: it starts it, restarts it, and tells listeners when the
// catalog may have changed.
export class Server implements vscode.Disposable {
  private client: LanguageClient | undefined;
  private starting: Promise<LanguageClient | undefined> | undefined;
  private readonly catalogChanged = new vscode.EventEmitter<void>();
  private readonly started = new vscode.EventEmitter<LanguageClient>();
  readonly onCatalogChanged = this.catalogChanged.event;
  readonly onStarted = this.started.event;
  root: vscode.Uri | undefined;

  constructor(private readonly output: vscode.LogOutputChannel) {}

  // ready is the running client, starting it if it isn't; undefined when it can't start.
  ready(): Promise<LanguageClient | undefined> {
    if (this.client?.state === State.Running) return Promise.resolve(this.client);
    this.starting ??= this.start().finally(() => (this.starting = undefined));
    return this.starting;
  }

  // need is ready, for a command: it says why there is no client.
  async need(): Promise<LanguageClient> {
    const client = await this.ready();
    if (!client) throw new Error('The Event Spec language server isn\u2019t running.');
    return client;
  }

  private async start(): Promise<LanguageClient | undefined> {
    this.root = await workspaceRoot();
    const command = serverPath();
    const serverOptions: ServerOptions = {
      command,
      args: ['lsp'],
      options: { cwd: this.root?.fsPath },
    };
    const folder = this.root
      ? {
          uri: this.root,
          name: path.basename(this.root.fsPath),
          index: 0,
        }
      : undefined;
    const clientOptions: LanguageClientOptions = {
      documentSelector: [{ scheme: 'file', language: 'yaml' }],
      synchronize: {
        fileEvents: vscode.workspace.createFileSystemWatcher('**/*.{yaml,yml}'),
      },
      workspaceFolder: folder,
      outputChannel: this.output,
      traceOutputChannel: this.output,
    };
    const client = new LanguageClient('eventSpec', 'Event Spec', serverOptions, clientOptions);
    client.onNotification(MethodCatalogChanged, () => this.catalogChanged.fire());
    try {
      await client.start();
    } catch (err) {
      await vscode.commands.executeCommand('setContext', 'eventSpec.serverFailed', true);
      const message = err instanceof Error ? err.message : String(err);
      this.output.error(`Couldn't start ${command} lsp: ${message}`);
      const choice = await vscode.window.showErrorMessage(
        `Event Spec couldn't start its language server, \u201c${command} lsp\u201d. Install event-spec, or set eventSpec.server.path to it.`,
        'Install',
        'Open Settings',
      );
      if (choice === 'Install') {
        await vscode.env.openExternal(
          vscode.Uri.parse('https://event-spec.io/docs/getting-started/installation'),
        );
      } else if (choice === 'Open Settings') {
        await vscode.commands.executeCommand(
          'workbench.action.openSettings',
          'eventSpec.server.path',
        );
      }
      return undefined;
    }
    await vscode.commands.executeCommand('setContext', 'eventSpec.serverFailed', false);
    await vscode.commands.executeCommand('setContext', 'eventSpec.started', true);
    this.client = client;
    this.started.fire(client);
    return client;
  }

  // capability reports whether the server offers an experimental eventSpec feature.
  capability(name: 'catalog' | 'form' | 'choices' | 'versionStatus'): boolean {
    const experimental = this.client?.initializeResult?.capabilities.experimental as
      { eventSpec?: Record<string, boolean> } | undefined;
    return experimental?.eventSpec?.[name] === true;
  }

  // version is the running event-spec's version, as it reports it.
  get version(): string | undefined {
    return this.client?.initializeResult?.serverInfo?.version;
  }

  async restart(): Promise<void> {
    const old = this.client;
    this.client = undefined;
    await old?.stop();
    await this.ready();
    this.catalogChanged.fire();
  }

  async dispose(): Promise<void> {
    this.catalogChanged.dispose();
    this.started.dispose();
    await this.client?.stop();
  }
}
