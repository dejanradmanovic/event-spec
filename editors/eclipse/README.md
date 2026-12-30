# Event Spec for Eclipse

[event-spec](https://event-spec.io) keeps a tracking plan as code: event specs, sources and destinations in YAML, checked like code and turned into typed tracking calls. This plugin brings it into the Eclipse IDE, from release 2026-03.

## Features

- **Checks as you type.** What `event-spec validate` reports appears on each file at the line it's about, and in the Problems view, for event specs, sources, destinations and `event-spec.yaml`, with completion and hover from their JSON Schemas.
- **The Event Spec view.** Its Events, Sources and Destinations tabs list the workspace's events, with each version and its status, and the sources that call them or don't, along with its sources and destinations. It reads whichever registry the workspace uses: local, git or server. Pull a git registry, or publish a version to a server registry, from the view. Delete a source or destination, revert one to the last commit, or deprecate or delete an event, which makes its next version with that status.
- **New wizards.** **File ▸ New ▸ Other… ▸ Event Spec** makes a workspace, an event, a source, or a destination with its provider's keys. **New Version…** makes the next version of an event.
- **A form editor.** Workspace files open in the Event Spec editor, with a **Form** tab beside the **Source** tab. A destination's settings follow its provider. Edits keep the file's comments and formatting, and undo works as it does in the text editor. Secrets stay `${VAR}` references. A published version is read-only, and the form offers its next version instead.
- **Project ▸ Event Spec**, and Quick Access, validate the workspace, generate code, pull and publish.

## Install

Choose **Help ▸ Install New Software… ▸ Add…**, enter `https://event-spec.io/eclipse/` as the location, and check **Event Spec**. To install it by hand, for example offline, download `event-spec-eclipse-<version>.zip` from a [GitHub release](https://github.com/dejanradmanovic/event-spec/releases) and pick it with **Add… ▸ Archive…**.

## Requirements

- Eclipse 2026-03 or later, with LSP4E, the TextMate grammars (TM4E) and the Generic Editor. Eclipse installs them with the plugin when they're missing.
- `event-spec lsp`, the language server in the `event-spec` CLI. [Install event-spec](https://event-spec.io/docs/getting-started/installation), the same version as the plugin or later, and make sure it's on your `PATH`, or set its path in **Preferences ▸ Event Spec**.

## Development

The plugin is built with Maven and Tycho, on JDK 21:

```bash
./mvnw verify            # build, tests, and sites/io.eventspec.eclipse.site/target/event-spec-eclipse-<version>.zip
./mvnw spotless:apply    # format the code
```

The build targets Eclipse 2026-03, the oldest release the plugin supports. To build and test against the latest release, which needs Java 25:

```bash
./mvnw verify -Declipse.release=latest -Declipse.java=JavaSE-25
```

The tests run in a workbench. The integration tests run the plugin against the language server: build it with `go build -o /tmp/event-spec ./cmd/event-spec` from the repository's root, and set `EVENT_SPEC=/tmp/event-spec`. Without it, they're skipped.

To try the plugin, install the update site zip in an Eclipse with **Help ▸ Install New Software… ▸ Add… ▸ Archive…**, or import the projects into an Eclipse with the Plug-in Development Environment and launch an Eclipse Application.

## Learn more

- [Editor support](https://event-spec.io/docs/editors/eclipse)
- [The language server](https://event-spec.io/docs/cli/lsp)
- [Report an issue](https://github.com/dejanradmanovic/event-spec/issues)

## License

[AGPL-3.0](LICENSE)
