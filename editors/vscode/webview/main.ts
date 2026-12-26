// The form editor's webview: renders what the extension sends and posts the user's edits back.
import type { FromWebview, ToWebview } from '../src/protocol';
import { renderError, renderForm, setDirty, type Host } from './render';

declare function acquireVsCodeApi(): { postMessage(message: FromWebview): void };

const vscode = acquireVsCodeApi();
const root = document.getElementById('root')!;
const host: Host = {
  edit: (changes) => vscode.postMessage({ type: 'edit', changes }),
  run: (action) => vscode.postMessage({ type: 'run', action }),
  openText: (line) => vscode.postMessage({ type: 'openText', line }),
  save: () => vscode.postMessage({ type: 'save' }),
};

// A form that arrives while a dropdown has focus waits until it loses it: rendering replaces
// the dropdown, which would close it under the user.
let waiting: ToWebview | undefined;
function show(msg: ToWebview) {
  if (msg.type === 'dirty') {
    setDirty(root, msg.dirty);
    if (waiting?.type === 'form') waiting = { ...waiting, dirty: msg.dirty };
    return;
  }
  const active = document.activeElement;
  if (active instanceof HTMLSelectElement && root.contains(active)) {
    waiting = msg;
    return;
  }
  waiting = undefined;
  if (msg.type === 'form') renderForm(root, msg.form, host, msg.dirty);
  else renderError(root, msg.message, host);
}
// A choice made, the dropdown lets go, so the form can show what follows from it, such as a
// registry mode's settings.
root.addEventListener('change', (e) => {
  if (e.target instanceof HTMLSelectElement) e.target.blur();
});
root.addEventListener('focusout', () => {
  // After focus has moved, so activeElement is where it went.
  setTimeout(() => {
    if (waiting) show(waiting);
  });
});
window.addEventListener('message', (event: MessageEvent<ToWebview>) => show(event.data));
vscode.postMessage({ type: 'ready' });
