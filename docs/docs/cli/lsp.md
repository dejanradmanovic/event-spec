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

## Catalog

For an editor's sidebar, the server lists the workspace's events, sources and destinations from whichever [registry](../concepts/registry.md) it uses. A server that offers it says so in its `initialize` result, under `capabilities.experimental.eventSpec.catalog`. These requests and the notification aren't part of the Language Server Protocol, so a client sends and handles them itself.

### `event-spec/catalog`

A request, with no params. The result:

```json
{
  "registry": { "mode": "git", "remote": "git@github.com:acme/tracking-plan.git", "ref": "main", "commit": "3baa54e…" },
  "events": [
    {
      "namespace": "ecommerce",
      "name": "product_viewed",
      "eventName": "Product Viewed",
      "versions": [
        { "version": "1-0-0", "status": "active", "uri": "event-spec:/git/ecommerce/product_viewed/1-0-0.yaml", "readOnly": true }
      ],
      "usage": [
        { "source": "web-app", "used": true, "locations": [{ "uri": "file:///shop/src/product.ts", "line": 42 }] }
      ]
    }
  ],
  "sources": [
    { "name": "web-app", "language": "typescript", "events": ["ecommerce/**"], "uri": "file:///shop/sources/web-app.yaml", "readOnly": false }
  ],
  "destinations": [
    { "name": "amplitude-prod", "provider": "amplitude", "uri": "file:///shop/destinations/amplitude-prod.yaml", "readOnly": false }
  ]
}
```

- **`registry`.** The `mode`: `local`, `git` or `server`. With a git registry, also its `remote`, the `ref` it follows and the cache's `commit`; with a server registry, its `url`. `error` says why the registry couldn't be read, such as a git cache that hasn't been pulled or a server that can't be reached. The workspace's own files are still listed.
- **`events`.** Sorted by namespace and name, each with every version, oldest first. `eventName` is the latest version's. With a server registry, each version has `published`, whether the server has it: a version only in the specs directory isn't published yet.
- **`usage`.** For each source that includes the event, whether its code calls it, with the calls' locations, from the scan [`audit`](./audit.md) runs: the source's `audit.path`, else the workspace's, else the workspace's folder. Sources in a language `audit` doesn't scan aren't listed.
- **`sources` and `destinations`.** Sorted by name. With a server registry, the server's are listed too.

Each item's `uri` is its file when the workspace has one. A registry item with no file, such as a git cache file or a server's copy, has an `event-spec:` URI and `readOnly: true`. Its text comes from `event-spec/document`.

### `event-spec/document`

A request, with params `{"uri"}`, an `event-spec:` URI from the catalog. The result is `{"text"}`, the item's YAML. Open it read-only.

### `event-spec/catalogChanged`

A notification, with no params, that the server sends when the catalog may have changed: a file saved, a scaffolding command, a pull or a publish. Request the catalog again. To hear about files created or deleted outside the editor, the client sends `workspace/didChangeWatchedFiles` for the workspace's YAML files, and the server answers it with this notification.

### Registry commands

| Command | Arguments | What it does |
|---|---|---|
| `event-spec.pull` | none | Runs [`pull`](./pull.md): fetches a git registry into the local cache. |
| `event-spec.publish` | one or more event spec files, as paths or URIs | Runs [`publish`](./publish.md) on the saved files, to a server registry. |

Each returns `{"output"}`, what the command printed, and shows it to the user. They refuse what the commands refuse, with the same message, such as a publish in a git registry or a change to a published version. A git registry stays read-only: publish to it by committing to the tracking plan repository.
