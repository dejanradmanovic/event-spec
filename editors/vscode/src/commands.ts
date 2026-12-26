// The extension's commands. Each runs one of the server's commands; the New commands ask for
// what the server needs, unless they are given it, and open the file it writes.
import * as path from 'node:path';
import * as vscode from 'vscode';
import { ExecuteCommandRequest } from 'vscode-languageclient/node';
import type { CatalogNode } from './catalogModel';
import type { CatalogViews } from './catalogView';
import { MethodChoices, ServerCommand, type Choices, type ScaffoldResult } from './protocol';
import type { Server } from './server';

type Args = Record<string, string>;

// A node from the views, a URI from the explorer, or prompts' answers from a caller.
type Target = CatalogNode | vscode.Uri | Args | undefined;

const eventRef = /^[a-z0-9_-]+\/[a-z0-9_-]+$/i;

export function registerCommands(server: Server, views: CatalogViews): vscode.Disposable[] {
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
    register('eventSpec.validate', () => run(ServerCommand.validate)),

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

    register('eventSpec.openText', async (target?: Target) => {
      const uri = target instanceof vscode.Uri ? target : activeFile();
      if (uri) await vscode.commands.executeCommand('vscode.openWith', uri, 'default');
    }),
  ];
}

class Cancelled extends Error {}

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
