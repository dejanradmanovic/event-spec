---
sidebar_position: 9
---

# Helix, Kakoune and Kate

Editors with a language server client of their own need no plugin: point the client at [`event-spec lsp`](../cli/lsp.md), with a few options. In an Event Spec workspace's YAML files you then get:

- **Diagnostics.** What [`event-spec validate`](../cli/validate.md) reports, as you type.
- **Completion and hover.** Keys and values complete, and hover shows their descriptions. Where a file names what the workspace has, such as a source's events, version pins and destinations, completion offers the workspace's.
- **Code actions.** In a source: validate and generate it. In an event spec: its next minor, major or patch version, or publish it, with a [server registry](../registry/server.md). In any file: validate the workspace, generate every source, and pull a [git registry](../registry/git.md).
- **Commands.** Where the editor runs a language server's commands by name, new events, sources and destinations too.
- **Workspace symbols.** The workspace's events, sources and destinations that have a file in it, in the editor's symbol picker.

These editors have no sidebar or form editor for the workspace: go to an event, a source or a destination with the symbol picker.

Install [the CLI](../getting-started/installation.md) first: it must be on your `PATH`, or give its full path as the command. Run the server alongside a YAML language server, such as yaml-language-server, which checks the YAML syntax and formats it.

## The options

The setups below pass these to the server as its initialization options:

| Option | What it does |
|---|---|
| `requireWorkspace` | Outside an Event Spec workspace, the server does nothing, so it can run for every YAML file |
| `codeActions` | The server's commands are offered as code actions |
| `showDocument` | The editor opens the file a command writes, such as a new event's |

The server works on the workspace of the folder the editor gives it, so each setup gives it the folder that holds `event-spec.yaml`, found from the file up, which works in a monorepo too.

## Helix

Helix 25.07 or later. In `~/.config/helix/languages.toml`:

```toml
[language-server.event-spec]
command = "event-spec"
args = ["lsp"]
config = { requireWorkspace = true, codeActions = true, showDocument = true }

[[language]]
name = "yaml"
roots = ["event-spec.yaml"]
language-servers = ["yaml-language-server", "event-spec"]
```

`roots` makes the folder with `event-spec.yaml` the root of YAML files under it. Check the setup with `hx --health yaml`.

- **Code actions.** `Space a`.
- **Symbols.** `Space S` lists the workspace's events, sources and destinations.
- **Diagnostics.** `Space d` for the file, `Space D` for the workspace.
- **Commands.** `:lsp-workspace-command` with no argument picks a command to run, such as `event-spec.validate`, `event-spec.generate` or `event-spec.pull`. A scaffolding command takes its arguments after its name, as JSON, and opens the file it writes:

  ```text
  :lsp-workspace-command event-spec.new.event {"event": "ecommerce/cart_viewed"}
  :lsp-workspace-command event-spec.new.source {"name": "web-app", "language": "typescript"}
  :lsp-workspace-command event-spec.new.destination {"name": "amplitude-prod", "provider": "amplitude"}
  ```

  The [commands](#commands) list them all.

## Kakoune

With [kakoune-lsp](https://github.com/kakoune-lsp/kakoune-lsp), in your `kakrc`, after `eval %sh{kak-lsp}`. This replaces kakoune-lsp's own hook for YAML files, with yaml-language-server as it has it, and event-spec:

```kak
remove-hooks global lsp-filetype-yaml
hook -group lsp-filetype-yaml global BufSetOption filetype=yaml %{
    set-option buffer lsp_servers %{
        [yaml-language-server]
        root_globs = [".git", ".hg"]
        args = ["--stdio"]
        settings_section = "yaml"

        [event-spec]
        root_globs = ["event-spec.yaml"]
        args = ["lsp"]
        settings_section = "_"
        [event-spec.settings._]
        requireWorkspace = true
        codeActions = true
    }
}
```

Enable kakoune-lsp for YAML windows as you do for other languages, such as with `hook global WinSetOption filetype=yaml %{ lsp-enable-window }`.

- **Code actions.** `:lsp-code-actions`.
- **Symbols.** `:lsp-workspace-symbol`.
- **Diagnostics.** `:lsp-diagnostics`.
- **Commands.** `:lsp-execute-command`, with the command and its arguments as a JSON list:

  ```text
  :lsp-execute-command event-spec.validate '[]'
  :lsp-execute-command event-spec.new.event '[{"event": "ecommerce/cart_viewed"}]'
  ```

  kakoune-lsp doesn't open the file a command writes: open it with `:edit`. The [commands](#commands) list them all.

## Kate

Kate 26.12 or later. In Settings › Configure Kate › LSP Client › User Server Settings:

```json
{
  "servers": {
    "yaml": {
      "servers": {
        "event-spec": {
          "command": ["event-spec", "lsp"],
          "rootIndicationFileNames": ["event-spec.yaml"],
          "initializationOptions": { "requireWorkspace": true, "codeActions": true, "showDocument": true }
        }
      }
    }
  }
}
```

Kate merges this into its own settings, so YAML files keep yaml-language-server too. An earlier Kate runs one server for each language: there, set event-spec as the `yaml` server, with the same keys, in place of yaml-language-server.

- **Code actions.** LSP Client › Code Action.
- **Symbols.** LSP Client › Search and Go to Symbol.
- **Commands.** Kate runs a server's commands only as code actions. Make new events, sources and destinations with [`event-spec new`](../cli/new.md), such as in Kate's terminal panel.

## Commands

The server's commands, for an editor that runs them by name. The scaffolding commands write the file [`new`](../cli/new.md) would, never over an existing one, and take one argument, an object:

| Command | Argument | What it does |
|---|---|---|
| `event-spec.validate` | none, or a source's name | Check the workspace, or one source and what it uses |
| `event-spec.generate` | none, or source names | Generate code for every source, or the ones named |
| `event-spec.pull` | none | Fetch a git registry |
| `event-spec.publish` | file paths | Publish event specs to a server registry |
| `event-spec.new.event` | `{"event"}`, as `namespace/name` | Make the event, as a `draft` |
| `event-spec.new.source` | `{"name", "language"}` | Make a source |
| `event-spec.new.destination` | `{"name", "provider"}` | Make a destination |
| `event-spec.new.version` | `{"event", "bump"}`, `bump` being `minor`, `major` or `patch` | Make an event's next version, a `draft` |

With `requireWorkspace`, the server waits for a workspace, so make one with [`event-spec init`](../cli/init.md). See [`event-spec lsp`](../cli/lsp.md) for every argument the commands take. Every change to an event is a new version: to deprecate or delete one, make its next version and set its `status`.
