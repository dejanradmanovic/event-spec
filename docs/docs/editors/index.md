---
sidebar_position: 1
---

# Editor Support

event-spec publishes a JSON Schema for each kind of file in a workspace. An editor that runs a YAML language server uses them to complete keys and values, show each field's description on hover, and mark a key or value the file can't have, as you type. The event-spec [language server](#the-language-server) adds what `event-spec validate` checks, and runs `validate` and `generate` from the editor.

## Naming a file's schema

Each file names its schema in a `$schema` key. A YAML language server reads it and loads the schema from it, with nothing else to set up.

```yaml title="specs/ecommerce/product_viewed/1-0-0.yaml"
$schema: "https://event-spec.io/schemas/event/v1"
name: product_viewed
```

```yaml title="sources/web-app.yaml"
$schema: "https://event-spec.io/schemas/source/v1"
name: web-app
language: typescript
```

An event spec must have the key: a file without it isn't read as one. Specs created with [`event-spec new`](../cli/new.md) already have it. In a source, a destination and `event-spec.yaml` the key is optional, and [`event-spec validate`](../cli/validate.md) reports a value other than that file's own schema.

## Without the key

To leave the key out of sources, destinations and `event-spec.yaml`, map the files to their schemas once in your editor's settings instead. With the YAML language server's `yaml.schemas` setting:

```json
{
  "yaml.schemas": {
    "https://event-spec.io/schemas/source/v1": "sources/*.yaml",
    "https://event-spec.io/schemas/destination/v1": "destinations/*.yaml",
    "https://event-spec.io/schemas/workspace/v1": "event-spec.yaml"
  }
}
```

Adjust the globs if your workspace sets `sources_dir` or `destinations_dir`.

For a destination, the schema knows the `config` keys of each built-in provider, so it completes and describes them once `provider` is set. It doesn't reject other keys there: a provider of your own can read any.

## The language server

The schemas check one file at a time. The event-spec language server, [`event-spec lsp`](../cli/lsp.md), also reports what [`event-spec validate`](../cli/validate.md) reports, as you type and before you save. That includes what spans files, such as a source that pins a version no spec defines. It also completes and describes keys from the same schemas, and runs `validate` and `generate` as the commands `event-spec.validate` and `event-spec.generate`.

Your editor starts it: the `event-spec` CLI must be on your `PATH`. Run it alongside a YAML language server, which gives you the YAML syntax checks and formatting.

### Neovim

The [Event Spec plugin](./neovim.md) runs the language server, and adds `:EventSpec`, which lists the workspace's events, sources and destinations in pickers and makes new ones. Without it, Neovim 0.11 or later, in your `init.lua`:

```lua
vim.lsp.config('event_spec', {
  cmd = { 'event-spec', 'lsp' },
  filetypes = { 'yaml' },
  root_markers = { 'event-spec.yaml' },
})
vim.lsp.enable('event_spec')
```

### Helix

In `languages.toml`:

```toml
[language-server.event-spec]
command = "event-spec"
args = ["lsp"]

[[language]]
name = "yaml"
language-servers = ["yaml-language-server", "event-spec"]
```

### Emacs

The [event-spec package](./emacs.md) runs the language server with eglot or lsp-mode, and adds commands that list the workspace's events, sources and destinations and make new ones. Without it, with Eglot:

```elisp
(with-eval-after-load 'eglot
  (add-to-list 'eglot-server-programs
               '((yaml-mode yaml-ts-mode) . ("event-spec" "lsp"))))
```

Eglot runs one server per buffer, so in YAML buffers this one takes the place of the YAML language server.

### Sublime Text

The [LSP-event-spec package](./sublime.md) runs the language server through the LSP package, and adds commands that go to the workspace's events, sources and destinations and make new ones. Without it, with the LSP package, in Preferences › Package Settings › LSP › Settings:

```json
{
  "clients": {
    "event-spec": {
      "enabled": true,
      "command": ["event-spec", "lsp"],
      "selector": "source.yaml"
    }
  }
}
```

### Vim

With vim-lsp or coc.nvim: see [Vim](./neovim.md#vim).

### Eclipse

The [Event Spec plugin](./eclipse.md) runs the language server through LSP4E, and adds a view of the workspace's events, sources and destinations, New wizards, and a form editor.

### JetBrains IDEs

The [Event Spec plugin](./jetbrains.md) runs the language server through LSP4IJ, and adds a tool window of the workspace's events, sources and destinations, New menus, and a form editor.

### VS Code

The [Event Spec extension](./vscode.md) runs the language server, and adds a view of the workspace's events, sources and destinations, New menus, and a form editor.

### Zed

The [Event Spec extension](./zed.md) runs the language server, with its commands as code actions, and its docs give tasks that make new events, sources and destinations.

## Schemas

| File | Schema |
|------|--------|
| Event spec | `https://event-spec.io/schemas/event/v1` |
| Source | `https://event-spec.io/schemas/source/v1` |
| Destination | `https://event-spec.io/schemas/destination/v1` |
| `event-spec.yaml` | `https://event-spec.io/schemas/workspace/v1` |

Each is also served with a `.json` extension, such as `https://event-spec.io/schemas/event/v1.json`, for tools that go by the extension. They are JSON Schema draft-07.

## What the schemas don't check

A schema checks one file at a time: its keys, their types and their allowed values. [`event-spec validate`](../cli/validate.md) also checks what spans files, such as a source that pins a version no spec defines, a destination name nothing defines, or a `provider_overrides` entry that renames a property the event doesn't have. The [language server](#the-language-server) reports those too; in CI, run `validate`.
