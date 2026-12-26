// The form editor's webview: renders what the extension sends and posts the user's edits back.
import type { FromWebview, ToWebview } from '../src/protocol';
import { renderError, renderForm, type Host } from './render';

declare function acquireVsCodeApi(): { postMessage(message: FromWebview): void };

const vscode = acquireVsCodeApi();
const root = document.getElementById('root')!;
const host: Host = {
  edit: (changes) => vscode.postMessage({ type: 'edit', changes }),
  run: (action) => vscode.postMessage({ type: 'run', action }),
  openText: (line) => vscode.postMessage({ type: 'openText', line }),
};

window.addEventListener('message', (event: MessageEvent<ToWebview>) => {
  const msg = event.data;
  if (msg.type === 'form') renderForm(root, msg.form, host);
  else if (msg.type === 'error') renderError(root, msg.message, host);
});
vscode.postMessage({ type: 'ready' });
