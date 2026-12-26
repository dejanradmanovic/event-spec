---
sidebar_position: 6
---

# Zed

The Event Spec extension for Zed runs the event-spec [language server](../cli/lsp.md) for an Event Spec workspace's YAML files: diagnostics, completion and hover, the workspace's events, sources and destinations in the project symbol picker, and validate, generate, new versions, pull and publish as code actions. Zed's extensions can't add panels, menus, commands or form editors, so the tasks below make new workspaces, events, sources and destinations in Zed's terminal.

## Install

Until the extension is in Zed's extension registry, install it from a clone of the event-spec repository, as a dev extension. Zed builds it, so it needs Rust, installed with [rustup](https://rustup.rs):

1. Clone `https://github.com/dejanradmanovic/event-spec`.
2. In Zed, run **zed: install dev extension** from the command palette, and choose the clone's `editors/zed` folder.

The extension runs `event-spec lsp`, so [install the CLI](../getting-started/installation.md) too. It must be on your `PATH`, or set its path in Zed's settings, with its arguments: Zed then runs it as the settings say.

```json title="settings.json"
{
  "lsp": {
    "event-spec": {
      "binary": { "path": "/path/to/event-spec", "arguments": ["lsp"] }
    }
  }
}
```

## The workspace

The extension works on the workspace that holds the folder you opened: the nearest folder, from it up, with an `event-spec.yaml`. Zed starts the server in every project with a YAML file, so in a project without a workspace the server does nothing. Once you make one, with the **new workspace** task, it starts working when you open or save a file.

When the workspace is in a folder of the project, such as in a monorepo, name it, relative to the project's folder:

```json title=".zed/settings.json"
{
  "lsp": {
    "event-spec": {
      "initialization_options": { "root": "tracking-plan" }
    }
  }
}
```

## Checks, completion and hover

Event specs, sources, destinations and `event-spec.yaml` get what [`event-spec validate`](../cli/validate.md) reports as diagnostics, as you type. Keys and values complete, and hover shows their descriptions, from the [JSON Schemas](./index.md#schemas). Where a file names what the workspace has, such as a source's events, version pins and destinations, completion offers the workspace's. Other YAML files get nothing from the server.

Zed's own YAML language server keeps running alongside it, for YAML syntax checks and formatting.

## Events, sources and destinations

**project symbols** (`cmd-t` on macOS, `ctrl-t` on Linux and Windows) lists the workspace's events, each version newest first with its status and event name, and its sources and destinations, with their language or provider. Type to narrow the list, and choose one to open its file. It lists those with a file in the workspace: an event that is only in a git registry's cache or on a server isn't listed, since the language server gives it only as a read-only copy, which Zed can't open.

## Code actions

In a file of the workspace, **editor: toggle code actions** (`cmd-.` on macOS, `ctrl-.` on Linux and Windows) lists what you can run on it:

| File | Actions |
|---|---|
| A source | Validate the source, generate it |
| An event spec | New minor, major or patch version, with a local or git [registry](../concepts/registry.md); publish it, with a server registry |
| Any | Validate the workspace, generate every source, and pull, with a git registry |

A new version opens when it's made, as a `draft`. Every change to an event is a new version: to deprecate or delete one, make its next version and set its `status`. Zed shows each command's result as a notification. A source's findings are in the language server's log too: **dev: open language server logs**.

## Tasks

Add these to the project's `.zed/tasks.json`, or to your own with **zed: open tasks**, and run them with **task: spawn**. The `new` commands ask for what they need in the terminal:

```json title=".zed/tasks.json"
[
  { "label": "Event Spec: new workspace", "command": "event-spec", "args": ["init"], "cwd": "$ZED_WORKTREE_ROOT" },
  { "label": "Event Spec: new event", "command": "event-spec", "args": ["new"], "cwd": "$ZED_WORKTREE_ROOT" },
  { "label": "Event Spec: new source", "command": "event-spec", "args": ["new", "source"], "cwd": "$ZED_WORKTREE_ROOT" },
  { "label": "Event Spec: new destination", "command": "event-spec", "args": ["new", "destination"], "cwd": "$ZED_WORKTREE_ROOT" },
  { "label": "Event Spec: validate", "command": "event-spec", "args": ["validate"], "cwd": "$ZED_WORKTREE_ROOT" },
  { "label": "Event Spec: generate", "command": "event-spec", "args": ["generate"], "cwd": "$ZED_WORKTREE_ROOT" },
  { "label": "Event Spec: pull", "command": "event-spec", "args": ["pull"], "cwd": "$ZED_WORKTREE_ROOT" },
  { "label": "Event Spec: publish this file", "command": "event-spec", "args": ["publish", "$ZED_FILE"], "cwd": "$ZED_WORKTREE_ROOT" }
]
```

`new workspace` makes `event-spec.yaml` in the project's folder, named after it, with the specs in the repository; [`init`](../cli/init.md) takes a name and another registry as arguments. With the workspace in a folder of the project, set `cwd` to that folder. The commands print the path of the file they make: `cmd`-click it, or `ctrl`-click on Linux and Windows, to open it.

## Settings

The server's settings are under `lsp.event-spec`:

| Setting | What it does |
|---|---|
| `binary.path` | The `event-spec` to run, instead of the one on your `PATH`. Set `binary.arguments` with it |
| `binary.arguments` | Its arguments: `["lsp"]` |
| `binary.env` | Environment variables for it |
| `initialization_options.root` | The workspace's folder, when it isn't the one you opened |
| `initialization_options.requireWorkspace` | `false` runs the server without a workspace too |
| `initialization_options.codeActions` | `false` turns the code actions off |

To run only the Event Spec server for YAML files, without Zed's own:

```json title="settings.json"
{
  "languages": {
    "YAML": { "language_servers": ["event-spec", "!yaml-language-server", "..."] }
  }
}
```
