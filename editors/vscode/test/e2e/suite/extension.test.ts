// End to end: the extension in VS Code, with the real event-spec language server, on a copy
// of test/fixture.
import * as assert from 'node:assert/strict';
import * as vscode from 'vscode';
import type { Api } from '../../../src/extension';

const root = () => vscode.workspace.workspaceFolders![0].uri;
const file = (...parts: string[]) => vscode.Uri.joinPath(root(), ...parts);

async function exists(uri: vscode.Uri): Promise<boolean> {
  try {
    await vscode.workspace.fs.stat(uri);
    return true;
  } catch {
    return false;
  }
}

// until polls check until it holds, or fails after timeout.
async function until<T>(
  what: string,
  check: () => T | false | undefined | Promise<T | false | undefined>,
  timeout = 15_000,
): Promise<T> {
  const end = Date.now() + timeout;
  for (;;) {
    const v = await check();
    if (v) return v;
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`);
    await new Promise((r) => setTimeout(r, 100));
  }
}

describe('Event Spec', () => {
  let api: Api;

  before(async () => {
    const ext = vscode.extensions.getExtension<Api>('dejanradmanovic.event-spec')!;
    api = await ext.activate();
  });

  it('starts the language server', () => {
    assert.ok(api.server.capability('catalog'), 'the server offers the catalog');
    assert.ok(api.server.capability('form'), 'the server offers forms');
  });

  it('lists the workspace in the catalog', async () => {
    await api.views.refresh();
    const c = api.views.catalog!;
    assert.equal(c.registry.mode, 'local');
    assert.deepEqual(
      c.events.map((e) => `${e.namespace}/${e.name}`),
      ['shop/order_placed'],
    );
    assert.deepEqual(
      c.sources.map((s) => s.name),
      ['web'],
    );
    assert.deepEqual(
      c.destinations.map((d) => `${d.name}:${d.provider}`),
      ['amp:amplitude'],
    );
  });

  it('reports what validate reports, as diagnostics', async () => {
    const doc = await vscode.workspace.openTextDocument(file('sources', 'web.yaml'));
    const editor = await vscode.window.showTextDocument(doc);
    await editor.edit((e) => {
      const at = doc.getText().indexOf('typescript');
      e.replace(new vscode.Range(doc.positionAt(at), doc.positionAt(at + 10)), 'cobol');
    });
    const diag = await until('a diagnostic on language', () =>
      vscode.languages.getDiagnostics(doc.uri).find((x) => x.message.includes('cobol')),
    );
    assert.equal(diag.range.start.line, 2);
    await vscode.commands.executeCommand('workbench.action.files.revert');
    await until(
      'the diagnostic to clear',
      () => vscode.languages.getDiagnostics(doc.uri).length === 0,
    );
  });

  it('makes a source, a destination and an event, and lists them', async () => {
    await vscode.commands.executeCommand('eventSpec.newSource', { name: 'ios', language: 'swift' });
    await vscode.commands.executeCommand('eventSpec.newDestination', {
      name: 'ph',
      provider: 'posthog',
    });
    await vscode.commands.executeCommand('eventSpec.newEvent', {
      event: 'shop/cart_viewed',
      type: 'track',
    });
    assert.ok(await exists(file('sources', 'ios.yaml')));
    assert.ok(await exists(file('destinations', 'ph.yaml')));
    assert.ok(await exists(file('specs', 'shop', 'cart_viewed', '1-0-0.yaml')));
    const active = vscode.window.activeTextEditor?.document.uri.path ?? '';
    assert.ok(active.endsWith('/specs/shop/cart_viewed/1-0-0.yaml'), `opened ${active}`);
    await api.views.refresh();
    const c = api.views.catalog!;
    assert.deepEqual(c.sources.map((s) => s.name).sort(), ['ios', 'web']);
    assert.deepEqual(c.destinations.map((d) => d.name).sort(), ['amp', 'ph']);
    assert.equal(c.events.length, 2);
  });

  it('makes the next version of an event', async () => {
    await vscode.commands.executeCommand('eventSpec.newVersion', {
      file: file('specs', 'shop', 'order_placed', '1-0-0.yaml').toString(),
      bump: 'minor',
    });
    const next = file('specs', 'shop', 'order_placed', '1-1-0.yaml');
    assert.ok(await exists(next));
    const text = (await vscode.workspace.openTextDocument(next)).getText();
    assert.match(text, /version: 1-1-0/);
    assert.match(text, /status: draft/);
  });

  it('deletes an event as its next major version, with status deleted', async () => {
    const node = {
      id: 'event:shop/cart_viewed',
      label: 'cart_viewed',
      icon: 'symbol-event',
      contextValue: 'event local latest-draft',
    };
    await vscode.commands.executeCommand('eventSpec.deleteEvent', node, { confirmed: true });
    const next = file('specs', 'shop', 'cart_viewed', '2-0-0.yaml');
    assert.ok(await exists(next));
    assert.ok(
      await exists(file('specs', 'shop', 'cart_viewed', '1-0-0.yaml')),
      'earlier versions stay',
    );
    assert.match((await vscode.workspace.openTextDocument(next)).getText(), /status: deleted/);
  });

  it('deletes a version that has not been released', async () => {
    const uri = file('specs', 'shop', 'cart_viewed', '2-0-0.yaml');
    assert.ok(await exists(uri));
    // Open, with changes not saved: deleting drops them without asking to save.
    const editor = await vscode.window.showTextDocument(uri);
    await editor.edit((b) => b.insert(new vscode.Position(0, 0), '# unsaved\n'));
    assert.ok(editor.document.isDirty);
    // Deleting the event just made it, with status deleted: never committed, so the view
    // offers to delete it. The command refreshed the views, and git's status with them.
    const node = await until('2-0-0 to be discardable', () => {
      const n = api.views.node('event:shop/cart_viewed@2-0-0');
      return n && /\bdiscardable\b/.test(n.contextValue) ? n : undefined;
    });
    await vscode.commands.executeCommand('eventSpec.deleteVersion', node, { confirmed: true });
    assert.equal(await exists(uri), false);
    const open = vscode.window.tabGroups.all
      .flatMap((g) => g.tabs)
      .some(
        (t) => t.input instanceof vscode.TabInputText && t.input.uri.toString() === uri.toString(),
      );
    assert.equal(open, false, 'its editor closed');
    assert.ok(await exists(file('specs', 'shop', 'cart_viewed', '1-0-0.yaml')));
  });

  it('deletes a destination file', async () => {
    const uri = file('destinations', 'ph.yaml');
    const node = {
      id: 'destination:ph',
      label: 'ph',
      icon: 'send',
      contextValue: 'destination file',
      uri: uri.toString(),
    };
    await vscode.commands.executeCommand('eventSpec.delete', node, { confirmed: true });
    assert.equal(await exists(uri), false);
    await api.views.refresh();
    assert.deepEqual(
      api.views.catalog!.destinations.map((d) => d.name),
      ['amp'],
    );
  });

  it('searches the events', async () => {
    await vscode.commands.executeCommand('eventSpec.searchEvents', 'order');
    assert.equal(api.views.filter, 'order');
    await vscode.commands.executeCommand('eventSpec.clearSearch');
    assert.equal(api.views.filter, '');
  });

  it('opens the workspace file in the form editor', async () => {
    await vscode.commands.executeCommand('eventSpec.openWorkspace');
    const tab = vscode.window.tabGroups.activeTabGroup.activeTab;
    assert.ok(tab?.input instanceof vscode.TabInputCustom, String(tab?.label));
    assert.equal(tab.input.viewType, 'eventSpec.form');
    assert.ok(tab.input.uri.path.endsWith('/event-spec.yaml'), tab.input.uri.path);
    const form = await api.form(await vscode.workspace.openTextDocument(tab.input.uri));
    assert.equal(form.kind, 'workspace');
  });

  it('validates one source', async () => {
    const node = { id: 'source:web', label: 'web', icon: 'package', contextValue: 'source file' };
    const result = (await vscode.commands.executeCommand('eventSpec.validateSource', node)) as {
      ok: boolean;
    };
    assert.equal(typeof result.ok, 'boolean', JSON.stringify(result));
  });

  it('runs validate', async () => {
    await vscode.commands.executeCommand('eventSpec.validate');
  });

  it('opens a workspace file from the views in the form editor, or as text', async () => {
    const uri = file('sources', 'web.yaml');
    const node = {
      id: 'source:web',
      label: 'web',
      icon: 'package',
      contextValue: 'source file',
      uri: uri.toString(),
    };
    await vscode.commands.executeCommand('eventSpec.openItem', node);
    const form = await until('the form tab', () => {
      const input = vscode.window.tabGroups.activeTabGroup.activeTab?.input;
      return (
        input instanceof vscode.TabInputCustom && input.uri.toString() === uri.toString() && input
      );
    });
    assert.equal(form.viewType, 'eventSpec.form');
    await vscode.commands.executeCommand('eventSpec.openText', node);
    await until('the text tab', () => {
      const input = vscode.window.tabGroups.activeTabGroup.activeTab?.input;
      return input instanceof vscode.TabInputText && input.uri.toString() === uri.toString();
    });
  });

  it('opens a file in the form editor', async () => {
    const uri = file('destinations', 'amp.yaml');
    await vscode.commands.executeCommand('eventSpec.openForm', uri);
    const tab = await until('the form tab', () => {
      const input = vscode.window.tabGroups.activeTabGroup.activeTab?.input;
      return input instanceof vscode.TabInputCustom && input;
    });
    assert.equal(tab.viewType, 'eventSpec.form');
    assert.equal(tab.uri.toString(), uri.toString());
  });

  it('describes a file as a form, with its provider\u2019s config', async () => {
    const doc = await vscode.workspace.openTextDocument(file('destinations', 'amp.yaml'));
    const form = await api.form(doc);
    assert.equal(form.kind, 'destination');
    const config = form.fields.find((f) => f.key === 'config')!;
    const key = config.fields!.find((f) => f.key === 'api_key')!;
    assert.equal(key.secret, true);
    assert.equal(key.required, true);
    assert.equal(key.value, '${AMPLITUDE_API_KEY}');
  });

  it('offers the workspace\u2019s events and destinations in a source\u2019s form', async () => {
    const doc = await vscode.workspace.openTextDocument(file('sources', 'web.yaml'));
    const form = await api.form(doc);
    const events = form.fields.find((f) => f.key === 'events')!;
    assert.equal(events.items![0].allowOther, true);
    assert.ok(events.template!.enum!.includes('shop/order_placed'), String(events.template!.enum));
    const pins = form.fields.find((f) => f.key === 'version_pinning')!;
    assert.ok(pins.keys!.includes('shop/order_placed'), String(pins.keys));
    const dests = form.fields.find((f) => f.key === 'destinations')!;
    assert.ok(dests.template!.enum!.includes('amp'), String(dests.template!.enum));
  });

  it('applies a form edit as an undoable edit that keeps comments', async () => {
    const doc = await vscode.workspace.openTextDocument(file('destinations', 'amp.yaml'));
    const before = doc.getText();
    const changed = await api.formEdit(doc, [
      { path: ['config', 'batch_size'], value: 10 },
      { path: ['config', 'flush_interval'], value: '5s' },
    ]);
    assert.ok(changed);
    assert.equal(
      doc.getText(),
      before.replace('batch_size: 50', 'batch_size: 10') + '  flush_interval: 5s\n',
    );
    assert.ok(doc.isDirty);
    await vscode.window.showTextDocument(doc);
    // Undo acts on the focused editor, which may not have focus yet: try until it has. The
    // form edit is the document's only edit, so a second undo changes nothing.
    await until('the form edit to be undone', async () => {
      await vscode.window.showTextDocument(doc, { preserveFocus: false });
      await vscode.commands.executeCommand('workbench.action.focusActiveEditorGroup');
      await vscode.commands.executeCommand('undo');
      return doc.getText() === before;
    });
  });

  it('refuses a secret that isn\u2019t a reference', async () => {
    const doc = await vscode.workspace.openTextDocument(file('destinations', 'amp.yaml'));
    await assert.rejects(
      api.formEdit(doc, [{ path: ['config', 'api_key'], value: 'sk_live' }]),
      /is a secret/,
    );
  });

  // Last: these put files back as committed, undoing what the tests before them changed.
  it('reverts a source to the last commit, dropping unsaved changes', async () => {
    const uri = file('sources', 'web.yaml');
    const committed = new TextDecoder().decode(await vscode.workspace.fs.readFile(uri));
    await vscode.workspace.fs.writeFile(uri, new TextEncoder().encode(`${committed}# saved\n`));
    const doc = await vscode.workspace.openTextDocument(uri);
    const editor = await vscode.window.showTextDocument(doc);
    await editor.edit((e) => e.insert(new vscode.Position(0, 0), '# unsaved\n'));
    await until('the source to show as changed', async () => {
      await api.git.refresh();
      return api.git.state(uri.toString()) === 'changed';
    });
    const node = {
      id: 'source:web',
      label: 'web',
      icon: 'package',
      contextValue: 'source file changed',
      uri: uri.toString(),
    };
    await vscode.commands.executeCommand('eventSpec.revert', node, { confirmed: true });
    const text = new TextDecoder().decode(await vscode.workspace.fs.readFile(uri));
    assert.equal(text, committed);
    const dirty = vscode.workspace.textDocuments.some(
      (d) => d.uri.toString() === uri.toString() && d.isDirty,
    );
    assert.equal(dirty, false, 'no unsaved changes are left');
    await until('the source to show as committed', async () => {
      await api.git.refresh();
      return !api.git.state(uri.toString());
    });
  });

  it('reverts a destination never committed by deleting it', async () => {
    const uri = file('destinations', 'new.yaml');
    await vscode.workspace.fs.writeFile(
      uri,
      new TextEncoder().encode('provider: amplitude\nconfig:\n  api_key: ${AMP_KEY}\n'),
    );
    await until('the destination to show as uncommitted', async () => {
      await api.git.refresh();
      return api.git.state(uri.toString()) === 'uncommitted';
    });
    const node = {
      id: 'destination:new',
      label: 'new',
      icon: 'send',
      contextValue: 'destination file uncommitted',
      uri: uri.toString(),
    };
    await vscode.commands.executeCommand('eventSpec.revert', node, { confirmed: true });
    assert.equal(await exists(uri), false);
  });
});
