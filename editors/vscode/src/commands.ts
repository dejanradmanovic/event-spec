// The extension's commands. Each runs one of the server's commands; the New commands ask for
// what the server needs, unless they are given it, and open the file it writes.
import * as path from 'node:path';
import * as vscode from 'vscode';
import { ExecuteCommandRequest } from 'vscode-languageclient/node';
import type { CatalogNode } from './catalogModel';
import type { CatalogViews } from './catalogView';
import type { GitChanges } from './git';
import { MethodChoices, ServerCommand, type Choices, type ScaffoldResult } from './protocol';
import { exists, workspaceRoot, WorkspaceFile, type Server } from './server';

type Args = Record<string, string>;

// A node from the views, a URI from the explorer, or prompts' answers from a caller.
type Target = CatalogNode | vscode.Uri | Args | undefined;

const eventRef = /^[a-z0-9_-]+\/[a-z0-9_-]+$/i;

export function registerCommands(
  server: Server,
  views: CatalogViews,
  git: GitChanges,
): vscode.Disposable[] {
  const run = async (command: string, args: unknown[] = []): Promise<unknown> => {
    const client = await server.need();
    return client.sendRequest(ExecuteCommandRequest.type, { command, arguments: args });
  };

  let choices: Choices | undefined;
  const getChoices = async (): Promise<Choices> => {
    if (choices) return choices;
    const client = await server.need();
    choices = await client.sendRequest<Choices>(MethodChoices);
    return choices;
  };

  // scaffold runs a scaffolding command and opens the file it wrote.
  const scaffold = async (command: string, args: Args, openWith?: string): Promise<vscode.Uri> => {
    const result = (await run(command, [args])) as ScaffoldResult;
    const uri = vscode.Uri.parse(result.uri);
    if (openWith) await vscode.commands.executeCommand('vscode.openWith', uri, openWith);
    else await vscode.window.showTextDocument(uri);
    await views.refresh();
    return uri;
  };

  const register = (id: string, fn: (...a: never[]) => Promise<unknown>) =>
    vscode.commands.registerCommand(id, async (...a: never[]) => {
      try {
        return await fn(...a);
      } catch (err) {
        if (err instanceof Cancelled) return undefined;
        const message = err instanceof Error ? err.message : String(err);
        void vscode.window.showErrorMessage(message);
        return undefined;
      }
    });

  return [
    // On a source, validates what concerns it alone; otherwise the whole workspace.
    register('eventSpec.validate', (target?: Target) =>
      isNode(target) && /\bsource\b/.test(target.contextValue)
        ? run(ServerCommand.validate, [target.label])
        : run(ServerCommand.validate),
    ),

    // A source's own buttons, titled for it.
    register('eventSpec.validateSource', async (target?: Target) =>
      vscode.commands.executeCommand('eventSpec.validate', target),
    ),
    register('eventSpec.generateSource', async (target?: Target) =>
      vscode.commands.executeCommand('eventSpec.generate', target),
    ),

    register('eventSpec.generate', async (target?: Target) => {
      if (isNode(target) && target.contextValue.includes('source')) {
        return run(ServerCommand.generate, [target.label]);
      }
      const sources = views.catalog?.sources ?? [];
      if (sources.length <= 1) return run(ServerCommand.generate);
      const picked = await vscode.window.showQuickPick(
        sources.map((s) => ({ label: s.name, description: s.language, picked: true })),
        { canPickMany: true, title: 'Generate code for which sources?' },
      );
      if (!picked?.length) return undefined;
      const names = picked.length === sources.length ? [] : picked.map((p) => p.label);
      return run(ServerCommand.generate, names);
    }),

    register('eventSpec.pull', () => run(ServerCommand.pull)),

    register('eventSpec.publish', async (target?: Target, all?: vscode.Uri[]) => {
      let files: string[] = [];
      if (all?.length) files = all.map((u) => u.toString());
      else if (isNode(target) && target.uri) files = [target.uri];
      else if (target instanceof vscode.Uri) files = [target.toString()];
      else {
        const unpublished = (views.catalog?.events ?? []).flatMap((ev) =>
          ev.versions
            .filter((v) => v.published === false && !v.readOnly)
            .map((v) => ({
              label: `${ev.namespace}/${ev.name}@${v.version}`,
              description: v.status,
              uri: v.uri,
            })),
        );
        const active = vscode.window.activeTextEditor?.document.uri;
        if (!unpublished.length && active) files = [active.toString()];
        else {
          const picked = await vscode.window.showQuickPick(unpublished, {
            canPickMany: true,
            title: 'Publish which versions?',
          });
          files = picked?.map((p) => p.uri) ?? [];
        }
      }
      if (!files.length) return undefined;
      // The server publishes the saved files.
      for (const doc of vscode.workspace.textDocuments) {
        if (doc.isDirty && files.includes(doc.uri.toString())) await doc.save();
      }
      return run(ServerCommand.publish, files);
    }),

    register('eventSpec.refresh', () => views.refresh()),

    // Filters the Events view as the user types; Escape puts the filter back as it was.
    register('eventSpec.searchEvents', async (query?: string) => {
      if (typeof query === 'string') return views.setFilter(query);
      const before = views.filter;
      const box = vscode.window.createInputBox();
      box.title = 'Search events';
      box.placeholder = 'namespace/name or event name';
      box.prompt = 'Lists only the events whose namespace/name or event name has every word.';
      box.value = before;
      let accepted = false;
      box.onDidChangeValue((v) => void views.setFilter(v));
      box.onDidAccept(() => {
        accepted = true;
        box.hide();
      });
      box.onDidHide(() => {
        if (!accepted) void views.setFilter(before);
        box.dispose();
      });
      box.show();
    }),
    register('eventSpec.clearSearch', () => views.setFilter('')),

    register('eventSpec.restartServer', async () => {
      await server.restart();
      await views.refresh();
    }),

    register('eventSpec.newWorkspace', async (target?: Target) => {
      const given = argsOf(target);
      const c = await getChoices();
      const folder = server.root ? path.basename(server.root.fsPath) : '';
      const name = given.name ?? (await ask({ title: 'Workspace name', value: folder }));
      const registry =
        given.registry ??
        (await pick(c.registryModes, 'Where are the event specs kept?', {
          local: 'In this repository',
          git: 'In a tracking plan repository, read through git',
          server: 'On an event-spec registry server',
        }));
      const args: Args = { name, registry };
      if (registry === 'git') {
        args.remote = given.remote ?? (await ask({ title: 'Git remote of the tracking plan' }));
      } else if (registry === 'server') {
        args.url =
          given.url ?? (await ask({ title: 'Registry server URL', placeHolder: 'https://' }));
      }
      await scaffold(ServerCommand.init, args);
      await server.restart();
      await views.refresh();
    }),

    register('eventSpec.newEvent', async (target?: Target) => {
      const given = argsOf(target);
      const c = await getChoices();
      const event =
        given.event ??
        (await ask({
          title: 'New event',
          prompt: 'namespace/name, such as checkout/order_placed',
          validateInput: (v) => (eventRef.test(v.trim()) ? undefined : 'Enter namespace/name'),
        }));
      const type = given.type ?? (await pick(c.eventTypes, 'Event type'));
      return scaffold(ServerCommand.newEvent, { ...given, event: event.trim(), type });
    }),

    register('eventSpec.newSource', async (target?: Target) => {
      const given = argsOf(target);
      const c = await getChoices();
      const name =
        given.name ?? (await ask({ title: 'New source', prompt: 'Its name, such as web-app' }));
      const language = given.language ?? (await pick(c.languages, 'The source\u2019s language'));
      return scaffold(ServerCommand.newSource, { name, language });
    }),

    register('eventSpec.newDestination', async (target?: Target) => {
      const given = argsOf(target);
      const c = await getChoices();
      const name =
        given.name ??
        (await ask({ title: 'New destination', prompt: 'Its name, such as amplitude-prod' }));
      const provider = given.provider ?? (await pick(c.providers, 'Provider'));
      return scaffold(ServerCommand.newDestination, { name, provider });
    }),

    register('eventSpec.newVersion', async (target?: Target, _all?: unknown, openWith?: string) => {
      const given = argsOf(target);
      const args: Args = {};
      if (given.event) args.event = given.event;
      else if (given.file) args.file = given.file;
      else if (isNode(target) && target.contextValue.includes('event')) {
        args.event = target.id.replace(/^event:/, '');
      } else if (isNode(target) && target.uri) args.file = target.uri;
      else if (target instanceof vscode.Uri) args.file = target.toString();
      else {
        const active = activeFile();
        if (!active) throw new Error('Open an event spec version to make the next one from.');
        args.file = active.toString();
      }
      if (given.status) args.status = given.status;
      const c = await getChoices();
      args.bump =
        given.bump ??
        (await pick(c.bumps, 'Which part of the version?', {
          major: 'A breaking change, such as a removed or retyped property',
          minor: 'A compatible addition, such as a new optional property',
          patch: 'A fix that changes no property, such as a description',
        }));
      return scaffold(ServerCommand.newVersion, args, openWith);
    }),

    // Deprecating or deleting an event is its next version with that status, by the bump the
    // status change needs: the files of the versions before it stay.
    register('eventSpec.deprecateEvent', (target?: Target, options?: Confirm) =>
      retire(target, 'deprecated', 'minor', options),
    ),
    register('eventSpec.deleteEvent', (target?: Target, options?: Confirm) =>
      retire(target, 'deleted', 'major', options),
    ),

    // Deletes a version that has never been released, to the trash.
    register('eventSpec.deleteVersion', async (target?: Target, options?: Confirm) => {
      if (!isNode(target) || !target.uri || !/\bdiscardable\b/.test(target.contextValue)) return;
      const uri = vscode.Uri.parse(target.uri);
      const version = target.tooltip ?? target.label;
      const choice = options?.confirmed
        ? 'Delete'
        : await vscode.window.showWarningMessage(
            `Delete ${version}?`,
            {
              modal: true,
              detail: `It hasn't been released, so its file, ${vscode.workspace.asRelativePath(uri)}, moves to the trash, and the event's versions before it stay as they are.`,
            },
            'Delete',
          );
      if (choice !== 'Delete') return;
      await discardEditors(uri);
      try {
        await vscode.workspace.fs.delete(uri, { useTrash: true });
      } catch {
        await vscode.workspace.fs.delete(uri, { useTrash: false });
      }
      await views.refresh();
    }),

    // Deletes a source's or destination's file, to the trash.
    register('eventSpec.delete', async (target?: Target, options?: Confirm) => {
      if (!isNode(target) || !target.uri || target.contextValue.includes('readonly')) return;
      const kind = target.contextValue.split(' ')[0];
      const uri = vscode.Uri.parse(target.uri);
      const choice = options?.confirmed
        ? 'Delete'
        : await vscode.window.showWarningMessage(
            `Delete ${kind} “${target.label}”?`,
            {
              modal: true,
              detail: `Its file, ${vscode.workspace.asRelativePath(uri)}, moves to the trash. Event specs and sources that refer to it will show an error until you change them.`,
            },
            'Delete',
          );
      if (choice !== 'Delete') return;
      await discardEditors(uri);
      try {
        await vscode.workspace.fs.delete(uri, { useTrash: true });
      } catch {
        await vscode.workspace.fs.delete(uri, { useTrash: false });
      }
      await views.refresh();
    }),

    // Puts a source's or destination's file back as it was in the last commit, dropping its
    // changes since, saved or not. A file never committed has nothing to go back to, so
    // reverting it deletes it, to the trash.
    register('eventSpec.revert', async (target?: Target, options?: Confirm) => {
      if (!isNode(target) || !target.uri) return;
      const uncommitted = /\buncommitted\b/.test(target.contextValue);
      if (!uncommitted && !/\bchanged\b/.test(target.contextValue)) return;
      const kind = target.contextValue.split(' ')[0];
      const uri = vscode.Uri.parse(target.uri);
      const file = vscode.workspace.asRelativePath(uri);
      const action = uncommitted ? 'Delete' : 'Revert';
      const choice = options?.confirmed
        ? action
        : await vscode.window.showWarningMessage(
            `Revert ${kind} \u201c${target.label}\u201d?`,
            {
              modal: true,
              detail: uncommitted
                ? `${file} has never been committed, so there is no earlier version to go back to: reverting it moves the file to the trash.`
                : `${file} goes back to how it was in the last commit. Its changes since, saved or not, are lost.`,
            },
            action,
          );
      if (choice !== action) return;
      await discardEditors(uri);
      if (uncommitted) {
        try {
          await vscode.workspace.fs.delete(uri, { useTrash: true });
        } catch {
          await vscode.workspace.fs.delete(uri, { useTrash: false });
        }
      } else {
        await git.restore(uri);
      }
      await views.refresh();
    }),

    register('eventSpec.openForm', async (target?: Target) => {
      const uri =
        target instanceof vscode.Uri
          ? target
          : isNode(target) && target.uri
            ? vscode.Uri.parse(target.uri)
            : activeFile();
      if (!uri) throw new Error('Open a workspace file to edit it in a form.');
      await vscode.commands.executeCommand('vscode.openWith', uri, 'eventSpec.form');
    }),

    // Opens the workspace file, event-spec.yaml, in the form editor.
    register('eventSpec.openWorkspace', async () => {
      const root = server.root ?? (await workspaceRoot());
      const uri = root && vscode.Uri.joinPath(root, WorkspaceFile);
      if (!uri || !(await exists(uri))) {
        throw new Error(`No ${WorkspaceFile}: make one with Event Spec: New Workspace.`);
      }
      await vscode.commands.executeCommand('vscode.openWith', uri, 'eventSpec.form');
    }),

    register('eventSpec.openText', async (target?: Target) => {
      const uri =
        target instanceof vscode.Uri
          ? target
          : isNode(target) && target.uri
            ? vscode.Uri.parse(target.uri)
            : activeFile();
      if (uri) await vscode.commands.executeCommand('vscode.openWith', uri, 'default');
    }),
  ];

  async function retire(
    target: Target,
    status: 'deprecated' | 'deleted',
    bump: string,
    options?: Confirm,
  ) {
    if (!isNode(target)) return undefined;
    // An older event-spec ignores the status, and would make a draft.
    await server.need();
    if (!server.capability('versionStatus')) {
      throw new Error(
        `Deprecating and deleting an event need a newer event-spec than ${server.version ?? 'the one running'}. Update it, or set Event Spec: Server Path to a newer one.`,
      );
    }
    const event = target.id.replace(/^event:/, '');
    const choice = options?.confirmed
      ? true
      : await vscode.window.showWarningMessage(
          status === 'deleted' ? `Delete ${event}?` : `Deprecate ${event}?`,
          {
            modal: true,
            detail:
              status === 'deleted'
                ? `This makes the event's next major version, with status deleted: the versions before it stay, so sources that pin one keep working. Generated code leaves a deleted event out.`
                : `This makes the event's next minor version, with status deprecated. Tracking it still works, with a warning.`,
          },
          status === 'deleted' ? 'Delete' : 'Deprecate',
        );
    if (!choice) return undefined;
    return vscode.commands.executeCommand('eventSpec.newVersion', { event, bump, status });
  }
}

class Cancelled extends Error {}

// discardEditors closes every editor showing uri, text or form, dropping changes not saved:
// the user has confirmed the file is to go, so VS Code shouldn't ask to save it.
async function discardEditors(uri: vscode.Uri): Promise<void> {
  for (const group of vscode.window.tabGroups.all) {
    for (const tab of [...group.tabs]) {
      const input = tab.input;
      if (
        !(input instanceof vscode.TabInputText || input instanceof vscode.TabInputCustom) ||
        input.uri.toString() !== uri.toString()
      ) {
        continue;
      }
      if (!tab.isDirty) {
        await vscode.window.tabGroups.close(tab);
        continue;
      }
      // Revert and close acts on the active editor: make this tab it.
      if (input instanceof vscode.TabInputCustom) {
        await vscode.commands.executeCommand(
          'vscode.openWith',
          uri,
          input.viewType,
          group.viewColumn,
        );
      } else {
        await vscode.window.showTextDocument(uri, { viewColumn: group.viewColumn, preview: false });
      }
      await vscode.commands.executeCommand('workbench.action.revertAndCloseActiveEditor');
    }
  }
}

// Confirm, from a caller that has already asked, such as a test, skips the confirmation.
interface Confirm {
  confirmed?: boolean;
}

function isNode(t: Target): t is CatalogNode {
  return !!t && typeof t === 'object' && 'contextValue' in t && 'id' in t;
}

function argsOf(t: Target): Partial<Args> {
  if (!t || t instanceof vscode.Uri || isNode(t)) return {};
  return t;
}

// activeFile is the file in the active editor, text or form.
function activeFile(): vscode.Uri | undefined {
  const tab = vscode.window.tabGroups.activeTabGroup.activeTab?.input;
  if (tab instanceof vscode.TabInputCustom || tab instanceof vscode.TabInputText) return tab.uri;
  return vscode.window.activeTextEditor?.document.uri;
}

async function ask(options: vscode.InputBoxOptions): Promise<string> {
  const value = await vscode.window.showInputBox({
    validateInput: (v) => (v.trim() ? undefined : 'Required'),
    ...options,
  });
  if (value === undefined) throw new Cancelled();
  return value.trim();
}

async function pick(
  values: string[],
  title: string,
  details: Record<string, string> = {},
): Promise<string> {
  const picked = await vscode.window.showQuickPick(
    values.map((v) => ({ label: v, detail: details[v] })),
    { title },
  );
  if (!picked) throw new Cancelled();
  return picked.label;
}
