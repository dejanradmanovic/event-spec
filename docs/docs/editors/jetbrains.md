---
sidebar_position: 3
---

# JetBrains IDEs

The Event Spec plugin runs the event-spec [language server](../cli/lsp.md) in IntelliJ IDEA and the other JetBrains IDEs, such as GoLand, PyCharm, WebStorm and Android Studio, from version 2025.3. On top of what the language server reports, it lists the workspace's events, sources and destinations in a tool window, makes new ones, and edits any workspace file in a form.

## Install

In **Settings ▸ Plugins ▸ Marketplace**, search for **Event Spec** and install it. JetBrains reviews each version before it's there, so a new one can take a few days.

To install a version by hand, for example offline, download `event-spec-jetbrains-@@VERSION@@.zip` from the [GitHub release](https://github.com/dejanradmanovic/event-spec/releases). Then in **Settings ▸ Plugins**, click the gear, choose **Install Plugin from Disk…** and pick the file.

The plugin runs the language server through [LSP4IJ](https://plugins.jetbrains.com/plugin/23257-lsp4ij). If LSP4IJ isn't installed, the IDE installs it from the Marketplace along with the plugin.

The plugin runs `event-spec lsp`, so [install the CLI](../getting-started/installation.md) too, the same version or later: it must be on your `PATH`, or set its path in **Settings ▸ Tools ▸ Event Spec**.

The plugin works in a project with an `event-spec.yaml`, at its root or below it, as in a monorepo. In a project without one, choose **File ▸ New ▸ Event Spec ▸ Workspace…** to make it.

## Checks, completion and hover

Event specs, sources, destinations and `event-spec.yaml` get what [`event-spec validate`](../cli/validate.md) reports, on each file at the line it's about, as you type. Keys and values complete, and quick documentation shows their descriptions, from the [JSON Schemas](./index.md#schemas). **Tools ▸ Event Spec ▸ Validate Workspace** and **Generate Code** run `validate` and `generate`, as do the buttons in the Event Spec tool window's toolbar. **Search Everywhere** (Shift twice) finds each of them too.

Right-click a source in the tool window to validate it or generate its code alone: **Validate** reports only what concerns that source, its file, the events it includes and the destinations it sends to.

## The Event Spec tool window

The Event Spec tool window has three tabs, from whichever [registry](../concepts/registry.md) the workspace uses:

- **Events**, by namespace. Each event shows its versions, newest first, with their status, and each source that includes it: how many times its code calls the event, from the scan [`audit`](../cli/audit.md) runs, or *not called*. An event no source calls is marked *unused*.
- **Sources**, with their language.
- **Destinations**, with their provider.

The Events tab shows the registry: `local`, the git ref and commit, or the server's host. Double-click an event version, a source or a destination, or select it and press Enter, to open its file in the [form editor](#the-form-editor); right-click it and choose **Open as Text** for its YAML. A source under an event opens its code where it calls the event. A registry item without a file in the project, such as an event in a git registry's cache or on a server, opens read-only, as text.

To find an event, type in the search field above the Events tab: the tab shows only the events whose `namespace/name` or event name has every word you type. In any tab, you can also start typing with the list focused to jump to an item.

Right-click a source or destination to **Delete** it. Its file is deleted, and the IDE's Local History keeps a copy.

A source or destination whose file has changed since the last commit is marked *changed*, and one that has never been committed *uncommitted*. Right-click it and choose **Revert to Last Commit** to put the file back as it was committed, dropping its changes since, saved or not: the IDE's Local History keeps them. A file that has never been committed has no earlier version, so reverting it deletes it. This uses the IDE's version control, so it's offered only for files in a repository.

Right-click an event to **Deprecate** or **Delete** it. Every change to an event is a new version, so these make its next version with that status, minor for deprecated and major for deleted, and open it. They need an `event-spec` CLI of the plugin's version or later.

A version that hasn't been released yet can be deleted instead, if you change your mind about it: right-click it and choose **Delete Version**. With a server registry that's a version the server doesn't have yet. With a local or git registry, it's the event's latest version while it's a `draft`, or while its file has never been committed, such as the version **Deprecate** or **Delete** just made. A released version never changes, so it can't be deleted, only followed by a new one. The versions before it stay, and sources that pin one keep working.

To change the workspace's own settings, `event-spec.yaml`, click the gear in the tool window's toolbar, or choose **Tools ▸ Event Spec ▸ Open Workspace Settings**: it opens the file's Form tab.

With a git registry, **Pull Registry** in the Events toolbar fetches it. With a server registry, a version the server doesn't have yet is marked *not published*, and **Publish to Registry** sends it to the server: from the Events toolbar, the version's right-click menu, or the right-click menu of its file in the Project view or the editor. The tabs update when files change.

## New

Right-click a folder in the Project view and choose **New ▸ Event Spec**, or use **File ▸ New ▸ Event Spec**, to make:

| Item | What it asks for |
|---|---|
| Workspace | A name, and where the specs are kept: in the repository, a git registry or a server registry |
| Event | `namespace/name` and its type |
| Source | A name and its language |
| Destination | A name and its provider. The file has the provider's required settings, as `${VAR}` references |
| New Version | On an event spec file or an event: which part of the version to bump |

Each writes the file [`init`](../cli/init.md) or [`new`](../cli/new.md) would and opens it. **New Version** is also in an event's right-click menu in the tool window, and in the editor's right-click menu on an event spec.

## The form editor

Each workspace file opens with two tabs at the bottom of the editor: **Text** and **Form**. Click **Form** to edit the file in a form, or right-click it in the Project view and choose **Open in Form Editor**. From the Event Spec tool window, a file opens in its Form tab.

- Every setting the file can have is listed, with its description, from the file's JSON Schema: a destination's settings follow its provider. Objects, lists and maps are groups you can expand and collapse. Lists and maps have **Add** buttons. Every optional setting the file has, and every list item and map entry, has a remove button, which deletes it from the file. A setting the schema doesn't describe is listed too, so you can remove it.
- A source's events, version pins and destinations are drop-down lists of what the workspace has: its events, each namespace as `namespace/**`, each event's versions and its destinations, as is an event's destinations. Type in the list for any other value, such as a glob of your own.
- What `validate` reports appears on the setting it's about. Click a finding that has a line to go to it in the text.
- A change is an ordinary edit of the file: comments, key order and formatting stay as they are, the IDE saves it as it does any edit, and undo works.
- A secret, such as a provider's API key, takes only a `${VAR}` reference. Set the variable in the environment.
- An event's namespace, name and version are where its file is, so the form doesn't change them. Every change to an event is a new version: a version already in the workspace's git or server registry is read-only, and the form offers **New version** instead.

## Settings

In **Settings ▸ Tools ▸ Event Spec**:

| Setting | Default | What it does |
|---|---|---|
| Server path | `event-spec` on `PATH` | The `event-spec` executable that runs the language server |

If the language server doesn't start, the tool window says so. Check the server path, then choose **Tools ▸ Event Spec ▸ Restart Language Server**. LSP4IJ's [LSP console](https://github.com/redhat-developer/lsp4ij/blob/main/docs/UserGuide.md#lsp-console) shows the server's state and log, and, with its trace on, the messages between the IDE and the server.
