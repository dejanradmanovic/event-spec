// Event Spec for VS Code: a client for the `event-spec lsp` language server. What it shows
// comes from the server, so it behaves as the other editors' clients do.
import * as vscode from 'vscode';
import { CatalogViews } from './catalogView';
import { registerCommands } from './commands';
import { applyFormChanges, formOf, FormEditorProvider } from './formEditor';
import { GitChanges } from './git';
import type { Form, FormChange } from './protocol';
import { Server } from './server';

// Api is what activate returns, for other extensions and the end-to-end tests.
export interface Api {
  server: Server;
  views: CatalogViews;
  git: GitChanges;
  form(document: vscode.TextDocument): Promise<Form>;
  formEdit(document: vscode.TextDocument, changes: FormChange[]): Promise<boolean>;
}

export async function activate(context: vscode.ExtensionContext): Promise<Api> {
  const output = vscode.window.createOutputChannel('Event Spec', { log: true });
  const server = new Server(output);
  const git = new GitChanges();
  const views = new CatalogViews(server, git);
  context.subscriptions.push(
    output,
    server,
    git,
    views,
    FormEditorProvider.register(context, server),
    ...registerCommands(server, views, git),
    vscode.workspace.onDidChangeConfiguration(async (e) => {
      if (e.affectsConfiguration('eventSpec.server.path')) {
        await server.restart();
        await views.refresh();
      }
    }),
    vscode.workspace.onDidChangeWorkspaceFolders(async () => {
      await server.restart();
      await views.refresh();
    }),
  );
  await server.ready();
  await git.start();
  await views.refresh();
  return {
    server,
    views,
    git,
    form: (document) => formOf(server, document),
    formEdit: (document, changes) => applyFormChanges(server, document, changes),
  };
}

export function deactivate(): void {
  // The server is stopped by its disposable.
}
