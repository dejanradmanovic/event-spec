# event-spec.nvim

[event-spec](https://event-spec.io) keeps a tracking plan as code: event specs, sources and destinations in YAML, checked like code and turned into typed tracking calls. This plugin brings it into Neovim 0.11 or later.

## Features

- **Checks as you type.** What `event-spec validate` reports appears as diagnostics on event specs, sources, destinations and `event-spec.yaml`, with completion and hover from their JSON Schemas and from the workspace, from the event-spec language server.
- **Pickers.** `:EventSpec events`, `sources` and `destinations` list the workspace's, from whichever registry it uses: local, git or server. Choosing an event offers its versions, where sources call it, its next version, deprecating or deleting it, publishing a version and deleting one that hasn't been released. A registry item with no file opens read-only.
- **New.** `:EventSpec new workspace`, `event`, `source`, `destination` and `version` ask for what they need and open the file.
- `:EventSpec validate`, `generate`, `pull` and `publish`.

Pickers use `vim.ui.select` and prompts `vim.ui.input`, which Telescope, fzf-lua, snacks.nvim or dressing.nvim take over when they're installed.

## Install

With [lazy.nvim](https://github.com/folke/lazy.nvim):

```lua
{ 'dejanradmanovic/event-spec.nvim' }
```

With `vim.pack`, in Neovim 0.12 or later:

```lua
vim.pack.add({ 'https://github.com/dejanradmanovic/event-spec.nvim' })
```

The plugin runs `event-spec lsp`: [install event-spec](https://event-spec.io/docs/getting-started/installation), the same version as the plugin or later, and make sure it's on your `PATH`, or set its path:

```lua
require('event-spec').setup({ path = '/path/to/event-spec' })
```

`:checkhealth event-spec` shows what the plugin found, and `:help event-spec` describes each command.

## Development

The plugin is developed in [event-spec](https://github.com/dejanradmanovic/event-spec)'s `editors/neovim`, and each release publishes it here. Issues and pull requests go there.

```bash
nvim --headless --clean -l tests/run.lua   # unit tests, and the integration tests when EVENT_SPEC names an event-spec
stylua .                                    # format the code
```

The integration tests run the plugin against the language server: build it with `go build -o /tmp/event-spec ./cmd/event-spec` from the repository's root, and set `EVENT_SPEC=/tmp/event-spec`.

## Learn more

- [Editor support](https://event-spec.io/docs/editors/neovim)
- [The language server](https://event-spec.io/docs/cli/lsp)
- [Report an issue](https://github.com/dejanradmanovic/event-spec/issues)

## License

[AGPL-3.0](LICENSE)
