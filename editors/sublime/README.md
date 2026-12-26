# LSP-event-spec

[event-spec](https://github.com/dejanradmanovic/event-spec) for Sublime Text 4: runs its language server, `event-spec lsp`, through the [LSP](https://packagecontrol.io/packages/LSP) package, for an Event Spec workspace's YAML files. Diagnostics, completion and hover; commands that go to the workspace's events, sources and destinations and make new ones; and validate, generate, pull and publish.

## Install

1. With Package Control, install **LSP**.
2. Run **Package Control: Add Repository** with `https://github.com/dejanradmanovic/LSP-event-spec`, then **Package Control: Install Package** › **LSP-event-spec**.
3. Install the [event-spec CLI](https://event-spec.io/docs/getting-started/installation), the same version or later, on your `PATH`, or set its path in **Preferences: LSP-event-spec Settings**: `"command": ["/path/to/event-spec", "lsp"]`.

See the [Sublime Text docs](https://event-spec.io/docs/editors/sublime) for the commands and settings.

## Develop

This package is developed in the event-spec repository, under `editors/sublime`; `dejanradmanovic/LSP-event-spec` is its release mirror. To try a change, link the folder into Sublime Text's `Packages` folder as `LSP-event-spec`. The tests run without Sublime Text:

```sh
uv run --no-project --python 3.8 python -m unittest discover -s tests
uvx ruff check . && uvx ruff format --check .
```

## License

AGPL-3.0.
