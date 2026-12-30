---
sidebar_position: 2
---

# VS Code

The Event Spec extension runs the event-spec [language server](../cli/lsp.md) in VS Code, and in editors built on it, such as VSCodium and Cursor. On top of what the language server reports, it lists the workspace's events, sources and destinations, makes new ones, and edits any workspace file in a form.

## Install

In VS Code, search for **Event Spec** in the Extensions view and install it from the [Visual Studio Marketplace](https://marketplace.visualstudio.com/items?itemName=event-spec.event-spec), which has versions 0.21.1 and later, or run:

```bash
code --install-extension event-spec.event-spec
```

VSCodium, Cursor and other editors that don't use the Visual Studio Marketplace get it from [Open VSX](https://open-vsx.org/extension/event-spec/event-spec): search for **Event Spec** in their Extensions view.

To install it by hand, for example offline, download `event-spec-vscode-@@VERSION@@.vsix` from the [GitHub release](https://github.com/dejanradmanovic/event-spec/releases). Then run **Extensions: Install from VSIX…** and pick the file, or run:

```bash
code --install-extension event-spec-vscode-@@VERSION@@.vsix
```

The extension had another ID up to 0.21.0. If you have one of those versions, uninstall it first, or both run: `code --uninstall-extension dejanradmanovic.event-spec`.

The extension runs `event-spec lsp`, so [install the CLI](../getting-started/installation.md) too, the same version or later: it must be on your `PATH`, or set **Event Spec: Server Path** (`eventSpec.server.path`) to it.

The extension starts in a folder with an `event-spec.yaml`, at its root or below it, as in a monorepo. In a folder without one, the Event Spec view offers **New Workspace**.

## Checks, completion and hover

Event specs, sources, destinations and `event-spec.yaml` get what [`event-spec validate`](../cli/validate.md) reports, on each file at the line it's about, as you type. Keys and values complete, and hover shows their descriptions, from the [JSON Schemas](./index.md#schemas). Where a file names what the workspace has, it completes that, as the form offers it: a source's events and version pins, the destinations of a source or an event, an event's provider overrides by destination or provider type, and the properties in an override's `property_map`. **Event Spec: Validate Workspace** and **Event Spec: Generate Code** run `validate` and `generate`: from the buttons in the Events and Sources title bars, the Events **⋯** menu or the command palette. Each source in the Sources list has its own **Validate** and **Generate** buttons: Validate reports only what concerns that source, its file, the events it includes and the destinations it sends to.

## The Event Spec view

The Event Spec icon in the activity bar opens three lists, from whichever [registry](../concepts/registry.md) the workspace uses:

- **Events**, by namespace. Each event shows its versions, newest first, with their status, and each source that includes it: how many times its code calls the event, from the scan [`audit`](../cli/audit.md) runs, or *not called*. An event no source calls is marked *unused*.
- **Sources**, with their language.
- **Destinations**, with their provider.

The Events list's title shows the registry: `local`, the git ref and commit, or the server's host. Click an event version, a source or a destination to open its file in the [form editor](#the-form-editor); right-click it and choose **Open as Text** for its YAML. A source under an event opens its code where it calls the event. A registry item without a file in the workspace, such as an event in a git registry's cache or on a server, opens read-only, as text.

Right-click a source or destination, or use its trash button, to **Delete** it: its file moves to the trash.

A source or destination whose file has changed since the last git commit has a revert button too. **Revert to Last Commit** puts the file back as it was committed, dropping its changes since, saved or not. A file that has never been committed has no earlier version, so reverting it moves it to the trash. This uses VS Code's built-in Git support, so it's offered only in a git repository.

Right-click an event to **Deprecate** or **Delete** it. Every change to an event is a new version, so these make its next version with that status, minor for deprecated and major for deleted, and open it. They need an `event-spec` CLI of the extension's version or later.

A version that hasn't been released yet can be deleted instead, if you change your mind about it: right-click it, or use its trash button, and **Delete Version**. With a server registry that's a version the server doesn't have yet. With a local or git registry, it's the event's latest version while it's a `draft`, or while its file has never been committed, such as the version **Deprecate** or **Delete** just made. A released version never changes, so it can't be deleted, only followed by a new one. The versions before it stay, and sources that pin one keep working.

To change the workspace's own settings, `event-spec.yaml`, click the gear in the title bar of the Events, Sources or Destinations list, or run **Event Spec: Open Workspace Settings**: it opens the file in the form editor.

To find an event, click the search button in the Events title bar, or press Ctrl+F (Cmd+F on macOS) in the list, and type: the list shows only the events whose `namespace/name` or event name has every word you type. Enter keeps the search, Escape drops it, and **Clear Search** lists every event again.

With a git registry, **Pull** in the Events list fetches it. With a server registry, a version the server doesn't have yet is marked *not published*, and **Publish** on it sends it to the server. The lists update when files change.

## New

Right-click in the explorer and choose **Event Spec**, or use the command palette, to make:

| Command | What it asks for |
|---|---|
| New Workspace | A name, and where the specs are kept: in the repository, a git registry or a server registry |
| New Event | `namespace/name` and its type |
| New Source | A name and its language |
| New Destination | A name and its provider. The file has the provider's required settings, as `${VAR}` references |
| New Version | On an event spec file or an event: which part of the version to bump |

Each writes the file [`init`](../cli/init.md) or [`new`](../cli/new.md) would and opens it.

## The form editor

Right-click a workspace file and choose **Open With… → Event Spec Editor**, or use the editor's **Open with Event Spec Editor** button, to edit the file in a form laid out like VS Code's settings. **Open as Text** switches back.

- Every setting the file can have is listed, with its description, from the file's JSON Schema: a destination's settings follow its provider. Lists and maps have **Add** buttons. Every optional setting the file has, and every list item and map entry, has a remove button, which deletes it from the file. A setting the schema doesn't describe is listed too, so you can remove it.
- A source's events, version pins and destinations are dropdowns of what the workspace has: its events, each namespace as `namespace/**`, each event's versions and its destinations, as is an event's destinations. An event's provider overrides offer each destination and the provider types they use, and each override's `property_map` offers the event's properties. **Other…** takes any other value, such as a glob of your own.
- What `validate` reports appears on the setting it's about.
- A change is an ordinary edit of the file: comments, key order and formatting stay as they are, the file shows as modified until you save it, with **Save** in the form or Ctrl+S (Cmd+S on macOS), and undo works.
- A secret, such as a provider's API key, takes only a `${VAR}` reference. Set the variable in the environment.
- An event's namespace, name and version are where its file is, so the form doesn't change them. Every change to an event is a new version: a version already in the workspace's git or server registry is read-only, and the form offers **New version** instead.

## Settings

| Setting | Default | What it does |
|---|---|---|
| `eventSpec.server.path` | `event-spec` on `PATH` | The `event-spec` executable that runs the language server |
| `eventSpec.trace.server` | `off` | Log the messages between VS Code and the language server in the **Event Spec** output: `messages` or `verbose` |

If the language server doesn't start, the Event Spec view says so. Check `eventSpec.server.path`, then run **Event Spec: Restart Language Server**. The **Event Spec** output shows why it stopped.
