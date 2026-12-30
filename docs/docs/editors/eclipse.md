---
sidebar_position: 4
---

# Eclipse

The Event Spec plugin runs the event-spec [language server](../cli/lsp.md) in the Eclipse IDE, from release 2026-03, through [LSP4E](https://github.com/eclipse-lsp4e/lsp4e). On top of what the language server reports, it lists the workspace's events, sources and destinations in a view, makes new ones with wizards, and edits any workspace file in a form.

## Install

Choose **Help ▸ Install New Software…**, click **Add…** and enter the update site as the location:

```text
https://event-spec.io/eclipse/
```

Check **Event Spec**, click **Next** and follow the steps, then restart Eclipse. The plugin is signed, and Eclipse may ask you to trust the key, `90F5 2345 F675 F51F C607 EE55 9055 D557 9C74 0B9C`. **Help ▸ Check for Updates** then finds new versions.

The update site has the versions after 0.22.0. To install one by hand, for example offline, download `event-spec-eclipse-<version>.zip` from its [GitHub release](https://github.com/dejanradmanovic/event-spec/releases), and in **Add…** click **Archive…** and pick the file.

The plugin needs LSP4E, the TextMate grammars (TM4E) for YAML and the Generic Editor. Most Eclipse packages have them. If yours doesn't, Eclipse installs them from its own update site along with the plugin.

The plugin runs `event-spec lsp`, so [install the CLI](../getting-started/installation.md) too, the same version or later: it must be on your `PATH`, or set its path in the [preferences](#preferences).

The plugin works in a project with an `event-spec.yaml`, at its root or below it, as in a monorepo. Each project with one has its own language server. In a project without one, choose **File ▸ New ▸ Other… ▸ Event Spec ▸ Event Spec Workspace** to make it.

For YAML syntax checks and formatting in every YAML file, also install a YAML language server, such as the one in Wild Web Developer: it runs alongside this one.

## Checks, completion and hover

Event specs, sources, destinations and `event-spec.yaml` get what [`event-spec validate`](../cli/validate.md) reports, as you type: on each file at the line it's about, and in the **Problems** view. Keys and values complete, and hover shows their descriptions, from the [JSON Schemas](./index.md#schemas).

**Project ▸ Event Spec ▸ Validate Workspace** and **Generate Code** run `validate` and `generate`, as do the buttons in the Event Spec view's toolbar and the **Event Spec** menu when you right-click a workspace's files in the Project Explorer. **Quick Access** (Ctrl+3, ⌘3 on macOS) finds each of them too.

Right-click a source in the Event Spec view to validate it or generate its code alone: **Validate** reports only what concerns that source, its file, the events it includes and the destinations it sends to.

## The Event Spec view

Open it from **Window ▸ Show View ▸ Other… ▸ Event Spec**. It has three tabs, from whichever [registry](../concepts/registry.md) the workspace uses:

- **Events**, by namespace. Each event shows its versions, newest first, with their status, and each source that includes it: how many times its code calls the event, from the scan [`audit`](../cli/audit.md) runs, or *not called*. An event no source calls is marked *unused*.
- **Sources**, with their language.
- **Destinations**, with their provider.

The view shows the workspace of the project whose file you're editing or selecting. To pick one, choose **Show Workspace of** in the view's menu. Below the tabs, the view shows the registry: `local`, the git ref and commit, or the server's host.

Double-click an event version, a source or a destination, or select it and press Enter, to open its file in the [form editor](#the-form-editor); right-click it and choose **Open as Text** for its YAML. A source under an event opens its code where it calls the event. A registry item without a file in the project, such as an event in a git registry's cache or on a server, opens read-only, as text.

To find an event, type in the search field above the Events tab: the tab shows only the events whose `namespace/name` or event name has every word you type. **Project ▸ Event Spec ▸ Search Events** takes you there.

Right-click a source or destination to **Delete** it. Its file is deleted, and Eclipse's Local History keeps a copy.

A source or destination whose file has changed since the last commit is marked *changed*, and one that has never been committed *uncommitted*. Right-click it and choose **Revert to Last Commit** to put the file back as it was committed, dropping its changes since, saved or not. A file that has never been committed has no earlier version, so reverting it deletes it. This uses `git`, so it's offered only for files in a git repository, with `git` on your `PATH`.

Right-click an event to **Deprecate** or **Delete** it. Every change to an event is a new version, so these make its next version with that status, minor for deprecated and major for deleted, and open it. They need an `event-spec` CLI of the plugin's version or later.

A version that hasn't been released yet can be deleted instead, if you change your mind about it: right-click it and choose **Delete Version**. With a server registry that's a version the server doesn't have yet. With a local or git registry, it's the event's latest version while it's a `draft`, or while its file has never been committed, such as the version **Deprecate** or **Delete** just made. A released version never changes, so it can't be deleted, only followed by a new one. The versions before it stay, and sources that pin one keep working.

To change the workspace's own settings, `event-spec.yaml`, choose **Open Workspace Settings** in the view's menu or **Project ▸ Event Spec**: it opens the file in the form editor.

With a git registry, **Pull** in the view's toolbar fetches it. With a server registry, a version the server doesn't have yet is marked *not published*, and **Publish** sends it to the server: from the view's toolbar, the version's right-click menu, or the **Event Spec** menu when you right-click its file in the Project Explorer or the editor. The tabs update when files change.

## New

Choose **File ▸ New ▸ Other… ▸ Event Spec**, or right-click a folder in the Project Explorer and choose **New**, to make:

| Item | What it asks for |
|---|---|
| Event Spec Workspace | A name, and where the specs are kept: in the repository, a git registry or a server registry |
| Event | `namespace/name` and its type |
| Source | A name and its language |
| Destination | A name and its provider. The file has the provider's required settings, as `${VAR}` references |

Each writes the file [`init`](../cli/init.md) or [`new`](../cli/new.md) would and opens it. The **New** button in the Event Spec view's toolbar makes an event, a source or a destination too.

To make the next version of an event, right-click it in the Event Spec view, or right-click its spec file in the Project Explorer or the editor and choose **Event Spec**, then **New Version…**, and pick which part of the version to bump.

## The form editor

Workspace files open in the Event Spec editor, which has two tabs at the bottom: **Form** and **Source**. Click **Form** to edit the file in a form, or right-click it in the Project Explorer and choose **Event Spec ▸ Open in Form Editor**. From the Event Spec view, a file opens in its Form tab. Other YAML files open in the editor they always do.

- Every setting the file can have is listed, with its description, from the file's JSON Schema: a destination's settings follow its provider. Objects, lists and maps are sections you can expand and collapse. Lists and maps have **Add** buttons. Every optional setting the file has, and every list item and map entry, has a **Remove** link, which deletes it from the file. A setting the schema doesn't describe is listed too, so you can remove it.
- A source's events, version pins and destinations are drop-down lists of what the workspace has: its events, each namespace as `namespace/**`, each event's versions and its destinations, as is an event's destinations. Type in the list for any other value, such as a glob of your own.
- What `validate` reports appears on the setting it's about. Click a finding that has a line to go to it in the Source tab.
- A change is an ordinary edit of the file: comments, key order and formatting stay as they are, you save it as you do any edit, and undo works.
- A secret, such as a provider's API key, takes only a `${VAR}` reference. Set the variable in the environment.
- An event's namespace, name and version are where its file is, so the form doesn't change them. Every change to an event is a new version: a version already in the workspace's git or server registry is read-only, and the form offers **New version** instead.

## Preferences

In **Window ▸ Preferences ▸ Event Spec** (**Eclipse ▸ Settings ▸ Event Spec** on macOS):

| Setting | Default | What it does |
|---|---|---|
| Server path | `event-spec` on `PATH` | The `event-spec` executable that runs the language server |

If the language server doesn't start, the Event Spec view says so. Check the server path, then choose **Restart Language Server** in the view's menu or **Project ▸ Event Spec**. To see the messages between Eclipse and the server, turn on logging for Event Spec in **Preferences ▸ Language Servers**.
