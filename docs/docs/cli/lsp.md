---
sidebar_position: 11
---

# lsp

Run the event-spec language server, for editors.

## Synopsis

```
event-spec lsp
```

An editor starts the server and talks to it over stdin and stdout in the Language Server Protocol. You don't run it yourself: see [Editor Support](../editors/index.md) to set up your editor.

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--stdio` | `true` | Talk over stdin and stdout. It's the only transport; the flag is accepted for editors that pass it |

## Behavior

The server works on the workspace that holds the folder the editor opened: the nearest directory, from that folder up, with an `event-spec.yaml`. Paths in `event-spec.yaml` resolve from there, as they do for the other commands.

- **Diagnostics.** The server reports what [`validate`](./validate.md) reports, on each file at the line it's about: errors, warnings and notes. It checks the text in the editor, saved or not, a moment after you stop typing, so an unsaved change to one file shows up in the others it affects.
- **Completion.** Keys and values from the file's [JSON Schema](../editors/index.md#schemas): an event spec's keys, a property's `type`, a source's `language`, a destination's `provider`, and the provider's `config` keys once `provider` is set.
- **Hover.** A key's description, its type and the values it allows.
- **Commands.** `event-spec.validate` checks the workspace and reports the counts. `event-spec.generate` runs [`generate`](./generate.md), for the source names given as arguments, or for every source without any. It reads the saved files.
- **Scaffolding commands.** They write the file [`init`](./init.md) or [`new`](./new.md) would, never over an existing one, and return `{"path", "uri"}` so the editor can open it. Each takes one argument, an object of strings:

  | Command | Arguments |
  |---|---|
  | `event-spec.init` | `name` (default: the folder's name), `registry` (`local`, `git` or `server`), `remote`, `url` |
  | `event-spec.new.event` | `event` (`namespace/name`), and optionally `type`, `status`, `owner`, `description`, `display_name` |
  | `event-spec.new.source` | `name`, `language` |
  | `event-spec.new.destination` | `name`, `provider` |
  | `event-spec.new.version` | `event` (`namespace/name`), or `file` (a version file's path or URI); `bump` (`major`, `minor` or `patch`, default `minor`) |

  `event-spec.new.event` writes the file into the specs directory in every registry mode, so the event can be edited before it's [published](./publish.md).

The server knows a file's kind from its `$schema` key, or else from where it is: an event spec must have `$schema`, a source is in the sources directory, a destination in the destinations directory, and the workspace config is `event-spec.yaml`. Other YAML files, such as CI workflows, get nothing from it.

With a [server registry](../registry/server.md), specs are on the server, so the language server checks sources, destinations and `event-spec.yaml` only. With a [git registry](../registry/git.md) it checks the local cache, after [`pull`](./pull.md).
