---
sidebar_position: 5
---

# Neovim and Vim

The Event Spec plugin for Neovim 0.11 or later runs the event-spec [language server](../cli/lsp.md) for an Event Spec workspace's YAML files. It adds `:EventSpec`, which lists the workspace's events, sources and destinations in pickers, makes new ones, and validates, generates, pulls and publishes. Vim runs the language server through an LSP plugin: see [Vim](#vim).

## Install

Install the plugin with your plugin manager. With [lazy.nvim](https://github.com/folke/lazy.nvim):

```lua
{ 'dejanradmanovic/event-spec.nvim' }
```

With Neovim's built-in `vim.pack`, in Neovim 0.12 or later:

```lua
vim.pack.add({ 'https://github.com/dejanradmanovic/event-spec.nvim' })
```

Its versions are event-spec's: to stay on a release, install the tag `v<version>`.

The plugin runs `event-spec lsp`, so [install the CLI](../getting-started/installation.md) too, the same version or later. It must be on your `PATH`, or set its path:

```lua
require('event-spec').setup({ path = '/path/to/event-spec' })
```

`:checkhealth event-spec` shows the executable and the workspace the plugin found.

The plugin works in a workspace: the nearest folder, from a file's up, with an `event-spec.yaml`, so in a monorepo too. Without one, `:EventSpec new workspace` makes it in the working directory.

## Checks, completion and hover

Event specs, sources, destinations and `event-spec.yaml` get what [`event-spec validate`](../cli/validate.md) reports as diagnostics, as you type. Keys and values complete, and hover shows their descriptions, from the [JSON Schemas](./index.md#schemas). Where a file names what the workspace has, such as a source's events, version pins and destinations, completion offers the workspace's. Other YAML files get nothing from the server.

The plugin enables the server as `event_spec`, with `vim.lsp.enable()`, so change its settings as for any server:

```lua
vim.lsp.config('event_spec', { cmd = { '/opt/event-spec', 'lsp' } })
```

Run it alongside a YAML language server, such as yaml-language-server, for YAML syntax checks and formatting.

## Commands

| Command | What it does |
|---|---|
| `:EventSpec events [words]` | Pick an event. With words, only the events whose `namespace/name` or event name has every one |
| `:EventSpec sources` | Pick a source and open its file |
| `:EventSpec destinations` | Pick a destination and open its file |
| `:EventSpec new workspace` | Make `event-spec.yaml` in the working directory |
| `:EventSpec new event`, `source`, `destination` | Make one, and open its file |
| `:EventSpec new version [event]` | Make an event's next version |
| `:EventSpec deprecate [event]`, `delete [event]` | Make an event's next version, deprecated or deleted |
| `:EventSpec delete-version` | Delete a version that hasn't been released |
| `:EventSpec validate [source]` | Check the workspace, or one source |
| `:EventSpec generate [source…]` | Generate code, for the given sources or all of them |
| `:EventSpec pull` | Fetch a git registry |
| `:EventSpec publish [file…]` | Publish versions to a server registry |

Pickers use `vim.ui.select` and prompts `vim.ui.input`, which Telescope, fzf-lua, snacks.nvim or dressing.nvim take over when they're installed. `:help event-spec` describes each command, and the Lua functions behind them, to map to keys.

### Events

`:EventSpec events` lists the events from whichever [registry](../concepts/registry.md) the workspace uses, with their event name, latest version and status, and *unused* for one no source calls, from the scan [`audit`](../cli/audit.md) runs. The prompt shows the registry: `local`, the git ref and commit, or the server's host. Choosing an event offers:

- each version, newest first, with its status, to open. A registry item without a file in the workspace, such as an event in a git registry's cache or on a server, opens read-only;
- each source that includes it, where its code calls it, or *not called*;
- **New version**, **Deprecate** and **Delete**. Every change to an event is a new version, so these make its next version, the last two with that status, minor for deprecated and major for deleted, and open it. They need an `event-spec` CLI of the plugin's version or later;
- **Publish**, for a version a server registry doesn't have yet;
- **Delete version**, for a version that hasn't been released yet: with a server registry, a version the server doesn't have; with a local or git registry, the event's latest version while it's a `draft`, or while its file has never been committed, such as the one **Deprecate** or **Delete** just made. A released version never changes, so it can't be deleted, only followed by a new one.

### New

| Command | What it asks for |
|---|---|
| `:EventSpec new workspace` | A name, and where the specs are kept: in the repository, a git registry or a server registry |
| `:EventSpec new event` | `namespace/name` and its type |
| `:EventSpec new source` | A name and its language |
| `:EventSpec new destination` | A name and its provider. The file has the provider's required settings, as `${VAR}` references |
| `:EventSpec new version` | Which part of the version to bump, for the event given, the current buffer's or one you pick |

Each writes the file [`init`](../cli/init.md) or [`new`](../cli/new.md) would and opens it.

The language server checks the workspace again when you save, and the plugin tells it to when Neovim gets the focus back and after a shell command, so files changed outside Neovim, such as by a git checkout, are seen too.

## Vim

Vim runs the language server through an LSP plugin. With [vim-lsp](https://github.com/prabirshrestha/vim-lsp), in your `vimrc`:

```vim
if executable('event-spec')
  au User lsp_setup call lsp#register_server({
    \ 'name': 'event-spec',
    \ 'cmd': {server_info->['event-spec', 'lsp']},
    \ 'root_uri': {server_info->lsp#utils#path_to_uri(
    \   lsp#utils#find_nearest_parent_file_directory(lsp#utils#get_buffer_path(), 'event-spec.yaml'))},
    \ 'allowlist': ['yaml'],
    \ })
endif
```

With [coc.nvim](https://github.com/neoclide/coc.nvim), in `coc-settings.json`:

```json
{
  "languageserver": {
    "event-spec": {
      "command": "event-spec",
      "args": ["lsp"],
      "filetypes": ["yaml"],
      "rootPatterns": ["event-spec.yaml"],
      "requireRootPattern": true
    }
  }
}
```

Both give you the diagnostics, completion and hover. Run `validate`, `generate`, `pull` and `publish` with the [CLI](../cli/index.md).
