// The form editor: a custom text editor that renders the server's form description of a
// workspace file in a webview, and applies the server's edits to the document, so undo, redo
// and the dirty state work as they do in the text editor.
import { randomBytes } from 'node:crypto';
import * as vscode from 'vscode';
import type { WorkspaceEdit as LspWorkspaceEdit } from 'vscode-languageclient/node';
import {
  MethodForm,
  MethodFormEdit,
  ServerCommand,
  type Form,
  type FormChange,
  type FromWebview,
  type ToWebview,
} from './protocol';
import type { Server } from './server';

export const FormViewType = 'eventSpec.form';

export class FormEditorProvider implements vscode.CustomTextEditorProvider {
  constructor(
    private readonly context: vscode.ExtensionContext,
    private readonly server: Server,
  ) {}

  static register(context: vscode.ExtensionContext, server: Server): vscode.Disposable {
    return vscode.window.registerCustomEditorProvider(
      FormViewType,
      new FormEditorProvider(context, server),
      { webviewOptions: { retainContextWhenHidden: true } },
    );
  }

  async resolveCustomTextEditor(
    document: vscode.TextDocument,
    panel: vscode.WebviewPanel,
  ): Promise<void> {
    const media = vscode.Uri.joinPath(this.context.extensionUri, 'media');
    const dist = vscode.Uri.joinPath(this.context.extensionUri, 'dist');
    panel.webview.options = { enableScripts: true, localResourceRoots: [media, dist] };
    panel.webview.html = this.html(panel.webview, media, dist);

    const post = (msg: ToWebview) => void panel.webview.postMessage(msg);
    let timer: ReturnType<typeof setTimeout> | undefined;
    let version = 0;
    const refresh = (delay = 0) => {
      clearTimeout(timer);
      timer = setTimeout(async () => {
        const asked = ++version;
        try {
          const form = await formOf(this.server, document);
          if (asked === version) post({ type: 'form', form, dirty: document.isDirty });
        } catch (err) {
          if (asked === version) post({ type: 'error', message: messageOf(err) });
        }
      }, delay);
    };

    const subscriptions = [
      vscode.workspace.onDidChangeTextDocument((e) => {
        if (e.document.uri.toString() !== document.uri.toString()) return;
        post({ type: 'dirty', dirty: document.isDirty });
        if (e.contentChanges.length) refresh(150);
      }),
      vscode.workspace.onDidSaveTextDocument((d) => {
        if (d.uri.toString() === document.uri.toString()) post({ type: 'dirty', dirty: false });
      }),
      // Findings come from the whole workspace: a change elsewhere can change this file's.
      vscode.languages.onDidChangeDiagnostics((e) => {
        if (e.uris.some((u) => u.toString() === document.uri.toString())) refresh(150);
      }),
      this.server.onCatalogChanged(() => refresh(150)),
      panel.webview.onDidReceiveMessage((msg: FromWebview) => this.receive(document, msg, refresh)),
    ];
    panel.onDidDispose(() => {
      clearTimeout(timer);
      for (const s of subscriptions) s.dispose();
    });
  }

  private async receive(
    document: vscode.TextDocument,
    msg: FromWebview,
    refresh: (delay?: number) => void,
  ): Promise<void> {
    try {
      switch (msg.type) {
        case 'ready':
          refresh();
          return;
        case 'save':
          await document.save();
          return;
        case 'edit':
          if (!(await applyFormChanges(this.server, document, msg.changes))) refresh();
          return;
        case 'run':
          // New version asks which part to bump, and opens the new file in a form too.
          if (msg.action.command === ServerCommand.newVersion) {
            await vscode.commands.executeCommand(
              'eventSpec.newVersion',
              msg.action.arguments[0],
              undefined,
              FormViewType,
            );
          } else {
            const client = await this.server.need();
            await client.sendRequest('workspace/executeCommand', {
              command: msg.action.command,
              arguments: msg.action.arguments,
            });
          }
          return;
        case 'openText': {
          const line = msg.line ? msg.line - 1 : 0;
          await vscode.window.showTextDocument(document, {
            selection: new vscode.Range(line, 0, line, 0),
          });
          return;
        }
      }
    } catch (err) {
      void vscode.window.showErrorMessage(messageOf(err));
      refresh(); // the form shows the file as it is
    }
  }

  private html(webview: vscode.Webview, media: vscode.Uri, dist: vscode.Uri): string {
    const nonce = randomBytes(16).toString('base64');
    const css = webview.asWebviewUri(vscode.Uri.joinPath(media, 'form.css'));
    const js = webview.asWebviewUri(vscode.Uri.joinPath(dist, 'webview.js'));
    return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src ${webview.cspSource}; script-src 'nonce-${nonce}';">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<link rel="stylesheet" href="${css}">
<title>Event Spec Editor</title>
</head>
<body>
<div id="root"></div>
<script nonce="${nonce}" src="${js}"></script>
</body>
</html>`;
  }
}

// formOf is the server's form description of document.
export async function formOf(server: Server, document: vscode.TextDocument): Promise<Form> {
  const client = await server.need();
  return client.sendRequest<Form>(MethodForm, {
    uri: client.code2ProtocolConverter.asUri(document.uri),
  });
}

// applyFormChanges asks the server for the edit that makes changes, and applies it to the
// document as an ordinary edit. It reports whether the document changed.
export async function applyFormChanges(
  server: Server,
  document: vscode.TextDocument,
  changes: FormChange[],
): Promise<boolean> {
  const client = await server.need();
  const result = await client.sendRequest<LspWorkspaceEdit>(MethodFormEdit, {
    uri: client.code2ProtocolConverter.asUri(document.uri),
    changes,
  });
  const edit = await client.protocol2CodeConverter.asWorkspaceEdit(result);
  return edit.size > 0 && (await vscode.workspace.applyEdit(edit));
}

function messageOf(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}
