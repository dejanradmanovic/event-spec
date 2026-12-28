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

The folder the editor opened is the first of its workspace folders, else its `rootUri`. An editor whose workspace folders aren't the one to work on, such as one that lists every project it has open, names it in `initializationOptions`, as a `file:` URI, a path, or a path relative to the folder the editor opened:

```json
{ "initializationOptions": { "root": "file:///home/me/shop" } }
```

More options are for editors that start the server for every YAML file and run commands only as code actions:

| Option | What it does |
|---|---|
| `requireWorkspace` | Without a workspace, the server waits: it reports nothing, and completes and describes nothing. When a file is opened or saved, or files change, it looks for the workspace again, so `event-spec.yaml` made later takes effect |
| `codeActions` | The server offers its commands as [code actions](#code-actions), and opens a file a command writes, with `window/showDocument`, when the editor supports it |
| `showDocument` | The editor opens a file the server asks it to, with `window/showDocument`, though its capabilities don't say so. With `codeActions`, the server then opens a file a command writes |

- **Diagnostics.** The server reports what [`validate`](./validate.md) reports, on each file at the line it's about: errors, warnings and notes. It checks the text in the editor, saved or not, a moment after you stop typing, so an unsaved change to one file shows up in the others it affects.
- **Completion.** Keys and values from the file's [JSON Schema](../editors/index.md#schemas): an event spec's keys, a property's `type`, a source's `language`, a destination's `provider`, and the provider's `config` keys once `provider` is set. Where a source or an event spec names what the workspace has, it completes that instead, as the form offers it:
  - a source's `events` items: `**`, each namespace as `namespace/**`, and each event;
  - its `version_pinning` keys, the events not pinned yet, and a pin's value, that event's versions;
  - `destinations` items, in a source or an event spec: each destination;
  - an event spec's `provider_overrides` keys, each destination and the provider types they use, and the keys of an override's `property_map`, the event's properties.

  Completion is triggered by `:` and by a space, so it opens after `- ` and in an empty line of a mapping.
- **Hover.** A key's description, its type and the values it allows.
- **Workspace symbols.** `workspace/symbol` returns the workspace's event versions, newest first, sources and destinations that have a file in the workspace, for an editor's symbol picker. An event version is named `namespace/name version`, and its container names its status and event name; a source's names its language and a destination's its provider. The query matches a name that has its characters in order, ignoring case and spaces.
- **Commands.** `event-spec.validate` checks the workspace and reports the counts. Given a source's name as its argument, it reports only what concerns that source: its own file, the event specs its `events` include and the destinations it sends to, logging each finding. `event-spec.generate` runs [`generate`](./generate.md), for the source names given as arguments, or for every source without any. It reads the saved files.
- **Scaffolding commands.** They write the file [`init`](./init.md) or [`new`](./new.md) would, never over an existing one, and return `{"path", "uri"}` so the editor can open it. Each takes one argument, an object of strings:

  | Command | Arguments |
  |---|---|
  | `event-spec.init` | `name` (default: the folder's name), `registry` (`local`, `git` or `server`), `remote`, `url` |
  | `event-spec.new.event` | `event` (`namespace/name`), and optionally `type`, `status`, `owner`, `description`, `display_name` |
  | `event-spec.new.source` | `name`, `language` |
  | `event-spec.new.destination` | `name`, `provider` |
  | `event-spec.new.version` | `event` (`namespace/name`), or `file` (a version file's path or URI); `bump` (`major`, `minor` or `patch`, default `minor`); `status` (default `draft`) |

  `event-spec.new.event` writes the file into the specs directory in every registry mode, so the event can be edited before it's [published](./publish.md).

  A server whose `event-spec.new.version` takes `status` says so in its `initialize` result, under `capabilities.experimental.eventSpec.versionStatus`. An older one ignores `status` and writes a `draft`.

  For a client that offers these values in a picker, the request `event-spec/choices`, with no params, returns them from the JSON Schemas. A server that offers it says so in its `initialize` result, under `capabilities.experimental.eventSpec.choices`:

  ```json
  {
    "registryModes": ["local", "git", "server"],
    "languages": ["go", "typescript", "swift", "kotlin", "python", "java", "rust", "dart", "dotnet"],
    "providers": ["amplitude", "posthog", "mixpanel", "segment", "rudderstack", "ga4", "generic-http", "event-spec", "noop"],
    "eventTypes": ["track", "page", "identify", "group", "alias"],
    "statuses": ["draft", "active", "deprecated", "deleted"],
    "bumps": ["major", "minor", "patch"]
  }
  ```

### Code actions

With `codeActions`, each file of the workspace has these source actions, which run the commands above:

| File | Actions |
|---|---|
| A source | Validate the source, generate it |
| An event spec | New minor, major or patch version, with a local or git registry; publish it, with a server registry |
| Any | Validate the workspace, generate every source, and pull, with a git registry |

The server knows a file's kind from its `$schema` key, or else from where it is: an event spec must have `$schema`, a source is in the sources directory, a destination in the destinations directory, and the workspace config is `event-spec.yaml`. Other YAML files, such as CI workflows, get nothing from it.

With a [server registry](../registry/server.md), specs are on the server. The language server checks the workspace's own files, and reads what the server holds, so that they can refer to it, as [`validate`](./validate.md#with-a-server-registry) does. It reads it again after a minute, after a publish, and when the client asks for the catalog. With a [git registry](../registry/git.md) it checks the local cache, after [`pull`](./pull.md).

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

## Forms

For editing a file in a form instead of as text, the server describes an event spec, a source, a destination or `event-spec.yaml` as a tree of fields, and turns changed values into an edit of the YAML. The fields come from the file's [JSON Schema](../editors/index.md#schemas), so a destination's `config` fields follow its `provider`, and a new provider or setting needs no change in the editor. A server that offers them says so in its `initialize` result, under `capabilities.experimental.eventSpec.form`.

### `event-spec/form`

A request, with params `{"uri"}`, a file's URI. It reads the text in the editor when the file is open, else the file. The result, for a destination:

```json
{
  "uri": "file:///shop/destinations/ga4-web.yaml",
  "kind": "destination",
  "readOnly": false,
  "actions": [],
  "fields": [
    { "path": ["name"], "key": "name", "label": "Name", "type": "text", "required": true, "value": "ga4-web", "set": true, "description": "The destination's name, unique in the workspace. …" },
    { "path": ["provider"], "key": "provider", "label": "Provider", "type": "enum", "required": true, "enum": ["amplitude", "posthog", "…"], "allowOther": true, "value": "ga4", "set": true },
    {
      "path": ["config"], "key": "config", "label": "Config", "type": "object", "required": false, "value": null, "set": true,
      "fields": [
        { "path": ["config", "api_key"], "key": "api_key", "label": "API key", "type": "text", "secret": true, "required": false, "value": "${GA4_API_SECRET}", "set": true },
        { "path": ["config", "debug"], "key": "debug", "label": "Debug", "type": "boolean", "reference": true, "required": false, "value": null, "set": false },
        { "path": ["config", "region"], "key": "region", "label": "Region", "type": "text", "required": false, "value": "eu", "set": true }
      ]
    }
  ],
  "findings": []
}
```

- **`kind`.** `event`, `source`, `destination` or `workspace`. A file the server can't place, or whose YAML doesn't parse, is an error.
- **`fields`.** The schema's settings, in its order, then any keys the file has that the schema doesn't describe, with `unknown: true`. Each field has:
  - `path`, its place in the file: keys, and list indexes as numbers;
  - `key`, `label` and `description`;
  - `type`: `text`, `enum`, `boolean`, `number`, `list`, `map` or `object`;
  - `required`, whether the schema requires it;
  - `enum`, the values an `enum` allows, and `allowOther` when it takes others too, such as a custom provider;
  - `value`, a scalar's current value, and `set`, whether the file has the key at all;
  - `findings` on the field.

  An `object` has `fields`. A `list` has `items` and a `map` has `entries`, each a field, and `template`, the field a new item or entry starts from; its `path` is null, so append the index or key. A `map` may have `keys`, the keys a new entry is offered.

  Where a source or an event spec names the workspace's events and destinations, the server offers them, as an `enum` with `allowOther`: a source's `events` offer `**`, each namespace's `namespace/**` and each event, its `version_pinning` offers each event as `keys` and each pinned event's versions, and `destinations` offer each destination. An event spec's `provider_overrides` offers each destination and the provider types they use as `keys`, and each override's `property_map` offers the event's properties as `keys`.
- **`secret`.** The value is a credential. The form takes a `"${VAR}"` reference only, never the secret itself, which stays in the environment.
- **`reference`.** A `boolean` or `number` that also takes a `"${VAR}"` reference.
- **`readOnly`.** A field the form doesn't change, such as an event spec's `namespace`, `name` and `version`, which are where its file is. `$schema` isn't one: it's an `enum` of the schema versions for the file, and an event spec requires it.
- **`findings`.** What [`validate`](./validate.md) reports on the file, the same as the diagnostics, each on the field it's about, as `{"severity", "message", "line"}`. The result's own `findings` are those about no one field.

Every change to an event spec is a new version. When the version is already in the workspace's git or server [registry](../concepts/registry.md), the whole form has `readOnly: true` and a `readOnlyReason`. `actions` offers `event-spec.new.version` instead, with the version file as its argument: run it with `workspace/executeCommand`, open the file it returns, and edit that. In a local registry the specs directory is the registry, so a version is edited in place.

### `event-spec/formEdit`

A request, with params `{"uri", "changes"}`. Each change is `{"path", "value"}`: the field's path and its new value, a scalar, a list or an object. A `null` value removes the key or the list item. A path past the file's keys adds them, and a list index one past the end appends an item.

```json
{
  "uri": "file:///shop/destinations/ga4-web.yaml",
  "changes": [
    { "path": ["config", "region"], "value": "global" },
    { "path": ["config", "debug"], "value": true }
  ]
}
```

The result is a `WorkspaceEdit` for the client to apply with `workspace/applyEdit`, or as it applies any edit. It changes only those values: comments, key order, quoting, flow lists such as `[a, b]` and line endings stay as they are. Changes apply in order, so a later one sees an earlier one's result.

It refuses, with the reason, a change to a `readOnly` field, a secret set to anything but a `"${VAR}"` reference, and any change to a published event spec version.
