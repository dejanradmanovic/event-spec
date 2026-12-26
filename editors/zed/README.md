# Event Spec for Zed

Runs the [event-spec](https://github.com/dejanradmanovic/event-spec) language server, `event-spec lsp`, for an Event Spec workspace's YAML files: diagnostics, completion and hover, with validate, generate, new versions, pull and publish as code actions.

It needs the `event-spec` CLI on your `PATH`, or its path in Zed's settings, under `lsp.event-spec.binary.path`, with `"arguments": ["lsp"]`.

See the [Zed docs](https://event-spec.io/docs/editors/zed) for installing it, its settings, and the tasks that make new workspaces, events, sources and destinations.

## Develop

Install it in Zed with **zed: install dev extension**, choosing this folder. Zed builds it, which needs Rust installed with rustup. To check it from the command line:

```sh
cargo fmt --check
cargo clippy --target wasm32-wasip2 -- -D warnings
cargo test
```

## License

GPL-3.0. The rest of event-spec is AGPL-3.0; Zed's extension registry accepts GPL-3.0 but not AGPL-3.0.
