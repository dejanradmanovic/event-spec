---
sidebar_position: 7
---

# Sublime Text

The LSP-event-spec package for Sublime Text 4 runs the event-spec [language server](../cli/lsp.md) for an Event Spec workspace's YAML files, through the [LSP](https://packagecontrol.io/packages/LSP) package. It adds commands that go to the workspace's events, sources and destinations, make new ones, and validate, generate, pull and publish.

## Install

1. Install [Package Control](https://packagecontrol.io/installation), then, with **Package Control: Install Package**, the **LSP** package.
2. Run **Package Control: Add Repository** with `https://github.com/dejanradmanovic/LSP-event-spec`, then **Package Control: Install Package** › **LSP-event-spec**.

Its versions are event-spec's.

The package runs `event-spec lsp`, so [install the CLI](../getting-started/installation.md) too, the same version or later. It must be on your `PATH`, or set its path with **Preferences: LSP-event-spec Settings**:

```json title="LSP-event-spec.sublime-settings"
{
  "command": ["/path/to/event-spec", "lsp"]
}
```

## The workspace

The package works in a workspace: the nearest folder, from a file's up, with an `event-spec.yaml`, so in a monorepo too. Sublime Text runs one language server per window, for the first workspace one of its files is opened in. Without a workspace, **Event Spec: New Workspace** makes one, in the window's first folder, or in a folder of the side bar.

## Checks, completion and hover

Event specs, sources, destinations and `event-spec.yaml` get what [`event-spec validate`](../cli/validate.md) reports as diagnostics, as you type. Keys and values complete, and hover shows their descriptions, from the [JSON Schemas](./index.md#schemas). Where a file names what the workspace has, such as a source's events, version pins and destinations, completion offers the workspace's. Other YAML files get nothing from the server.

LSP's **LSP: Goto Symbol in Project** lists the workspace's events, sources and destinations too.

## Commands

In the command palette:

| Command | What it does |
|---|---|
| **Event Spec: Go to Event** | Pick an event, then one of its versions, newest first, to open |
| **Event Spec: Go to Source**, **Go to Destination** | Pick one and open its file |
| **Event Spec: New Workspace** | Make `event-spec.yaml`: asks for a name, and where the specs are kept, in the repository, a git registry or a server registry |
| **Event Spec: New Event** | Asks for `namespace/name`, makes the event as a `draft`, and opens it |
| **Event Spec: New Source**, **New Destination** | Ask for a name, and a language or a provider, and open the new file |
| **Event Spec: New Version** | On an event spec: pick a minor, major or patch bump, and open the next version, a `draft` |
| **Event Spec: Validate** | Check the workspace |
| **Event Spec: Generate** | Generate code for every source |
| **Event Spec: Pull** | Fetch a git registry |
| **Event Spec: Publish This File** | Publish the event spec in view to a server registry |

The side bar's **Event Spec** menu has the **New** commands, and an event spec's context menu has **New Version**. Every change to an event is a new version: to deprecate or delete one, make its next version and set its `status`.

**Go to Event** lists the events from whichever [registry](../concepts/registry.md) the workspace uses, with their event name, latest version and status, and *unused* for one no source calls, from the scan [`audit`](../cli/audit.md) runs. A version without a file in the workspace, such as an event in a git registry's cache or on a server, opens read-only.

## Settings

**Preferences: LSP-event-spec Settings** opens the package's settings, which are [LSP's server settings](https://lsp.sublimetext.io/client_configuration/):

| Setting | What it does |
|---|---|
| `command` | The language server to run. Default: `["event-spec", "lsp"]`. **New Workspace** runs its first item as the CLI |
| `selector` | The files it runs for. Default: `source.yaml` |
| `initialization_options` | Sent to the server. The package sets `root` to the workspace |

Run it alongside a YAML language server, such as LSP-yaml, for YAML syntax checks and formatting.
