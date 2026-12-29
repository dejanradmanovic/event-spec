# Event Spec for JetBrains IDEs

[event-spec](https://event-spec.io) keeps a tracking plan as code: event specs, sources and destinations in YAML, checked like code and turned into typed tracking calls. This plugin brings it into IntelliJ IDEA and the other JetBrains IDEs, from version 2025.3.

## Features

- **Checks as you type.** What `event-spec validate` reports appears on each file at the line it's about, for event specs, sources, destinations and `event-spec.yaml`, with completion and quick documentation from their JSON Schemas.
- **The Event Spec tool window.** Its Events, Sources and Destinations tabs list the workspace's events, with each version and its status, and the sources that call them or don't, along with its sources and destinations. It reads whichever registry the workspace uses: local, git or server. Pull a git registry, or publish a version to a server registry, from the tool window. Delete a source or destination, revert one to the last commit, or deprecate or delete an event, which makes its next version with that status.
- **New ▸ Event Spec.** Right-click in the Project view, or use **File ▸ New**, to make a workspace, an event, a source, a destination with its provider's keys, or the next version of an event.
- **A form editor.** Each workspace file has a **Form** tab beside its **Text** tab. A destination's settings follow its provider. Edits keep the file's comments and formatting, and undo works as it does in the text editor. Secrets stay `${VAR}` references. A published version is read-only, and the form offers its next version instead.
- **Tools ▸ Event Spec**, and Search Everywhere, validate the workspace, generate code, pull and publish.

## Install

In **Settings ▸ Plugins ▸ Marketplace**, search for **Event Spec** and install it. To install it by hand, for example offline, download the zip from a [GitHub release](https://github.com/dejanradmanovic/event-spec/releases), click the gear in **Settings ▸ Plugins** and choose **Install Plugin from Disk…**.

## Requirements

- [LSP4IJ](https://plugins.jetbrains.com/plugin/23257-lsp4ij), which runs the language server. The IDE installs it with the plugin when it isn't installed yet.
- `event-spec lsp`, the language server in the `event-spec` CLI. [Install event-spec](https://event-spec.io/docs/getting-started/installation), the same version as the plugin or later, and make sure it's on your `PATH`, or set its path in **Settings ▸ Tools ▸ Event Spec**.

## Development

The plugin is built with Gradle and the IntelliJ Platform Gradle Plugin, on JDK 21 (Gradle downloads it when it's missing):

```bash
./gradlew test          # unit tests, and the integration tests when EVENT_SPEC names an event-spec
./gradlew runIde        # an IDE with the plugin
./gradlew buildPlugin   # build/distributions/event-spec-jetbrains-<version>.zip
./gradlew ktfmtFormat   # format the code
./gradlew verifyPlugin  # check compatibility with the IDE versions in build.gradle.kts
```

The integration tests run the plugin against the language server: build it with `go build -o /tmp/event-spec ./cmd/event-spec` from the repository's root, and set `EVENT_SPEC=/tmp/event-spec`.

## Learn more

- [Editor support](https://event-spec.io/docs/editors/jetbrains)
- [The language server](https://event-spec.io/docs/cli/lsp)
- [Report an issue](https://github.com/dejanradmanovic/event-spec/issues)

## License

[AGPL-3.0](LICENSE)
