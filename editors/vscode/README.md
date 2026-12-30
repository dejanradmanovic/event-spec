# Event Spec for VS Code

[event-spec](https://event-spec.io) keeps a tracking plan as code: event specs, sources and destinations in YAML, checked like code and turned into typed tracking calls. This extension brings it into VS Code, and into editors built on it, such as VSCodium and Cursor.

## Features

- **Checks as you type.** What `event-spec validate` reports appears on each file at the line it's about, for event specs, sources, destinations and `event-spec.yaml`, with completion and hover from their JSON Schemas.
- **The Event Spec view.** The activity bar lists the workspace's events, with each version and its status, and the sources that call them or don't, along with its sources and destinations. It reads whichever registry the workspace uses: local, git or server. Pull a git registry, or publish a version to a server registry, from the view. Delete a source or destination, revert one to the last commit, or deprecate or delete an event, which makes its next version with that status.
- **New, from the explorer.** Right-click in the explorer, or use the command palette, to make a workspace, an event, a source, a destination with its provider's keys, or the next version of an event.
- **A form editor.** Open any workspace file with **Open with Event Spec Editor** to edit it in a form, laid out like VS Code's settings. A destination's settings follow its provider. Edits keep the file's comments and formatting, and undo works as it does in the text editor. Secrets stay `${VAR}` references. A published version is read-only, and the form offers its next version instead.

## Install

Install **Event Spec** from the [Visual Studio Marketplace](https://marketplace.visualstudio.com/items?itemName=event-spec.event-spec), or in VSCodium, Cursor and other editors that don't use it, from [Open VSX](https://open-vsx.org/extension/event-spec/event-spec). To install it by hand, for example offline, download the `.vsix` from a [GitHub release](https://github.com/dejanradmanovic/event-spec/releases) and run **Extensions: Install from VSIX…**.

## Requirements

The extension runs `event-spec lsp`, the language server in the `event-spec` CLI. [Install event-spec](https://event-spec.io/docs/getting-started/installation), the same version as the extension or later, and make sure it's on your `PATH`, or set **Event Spec: Server Path**.

## Settings

| Setting                  | Default                | What it does                                                                                                   |
| ------------------------ | ---------------------- | -------------------------------------------------------------------------------------------------------------- |
| `eventSpec.server.path`  | `event-spec` on `PATH` | The `event-spec` executable that runs the language server                                                      |
| `eventSpec.trace.server` | `off`                  | Log the messages between VS Code and the language server in the **Event Spec** output: `messages` or `verbose` |

## Commands

| Command                                                                        | What it does                                                       |
| ------------------------------------------------------------------------------ | ------------------------------------------------------------------ |
| Event Spec: Validate Workspace                                                 | Checks the workspace, as `event-spec validate` does                |
| Event Spec: Generate Code                                                      | Generates the tracking code, for every source or the ones you pick |
| Event Spec: Pull Registry                                                      | Fetches a git registry                                             |
| Event Spec: Publish                                                            | Publishes event spec versions to a server registry                 |
| Event Spec: New Workspace, New Event, New Source, New Destination, New Version | Writes the file and opens it                                       |
| Event Spec: Open with Event Spec Editor                                        | Opens the file in the form editor                                  |
| Event Spec: Restart Language Server                                            | Restarts `event-spec lsp`                                          |

## Learn more

- [Editor support](https://event-spec.io/docs/editors/vscode)
- [The language server](https://event-spec.io/docs/cli/lsp)
- [Report an issue](https://github.com/dejanradmanovic/event-spec/issues)

## License

[AGPL-3.0](LICENSE)
