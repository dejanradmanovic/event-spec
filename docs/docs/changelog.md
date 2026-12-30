---
sidebar_label: Changelog
sidebar_position: 99
---

# Changelog

<!-- generated from CHANGELOG.md; run: go test ./internal/changelog -update -->

All notable changes to event-spec are recorded here.

The format follows [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/), and
this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Each released version gets a `## [x.y.z] - YYYY-MM-DD` section. Unreleased work lands
under `## [Unreleased]` in the pull request that makes the change, and is promoted to a
version heading in a separate pull request just before the release is dispatched.

## [Unreleased]

## [1.0.0] - 2026-12-30

The first stable release. From here on, a breaking change comes only with a new major version. New are packages for browsers and mobile apps, an MCP server for coding agents, and audit reports on the server. If you update from 0.22 and use the event-spec server provider, read the breaking change below, and update your server before the SDKs.

### Added

- **An event that's sent again can be told from a new one.** The event-spec server provider of every SDK now sends each call's message ID, as `message_id`, which stays the same when a request is retried. The server passes it on, so destinations that know message IDs, such as Amplitude, Mixpanel, PostHog and Segment, count an event once if its first request arrived but the answer got lost. Before, each try got a new ID. Update the server and the SDKs, in any order: `message_id` is optional, and a server that doesn't know it ignores it.
- **Browsers and mobile apps get an anonymous ID, sessions, and a queue for events that can't be sent**, with a package of its own for each: `@event-spec/browser`, `io.event-spec:kotlin-android`, and `EventSpecApple` in the Swift package. The anonymous ID stays the same until `reset()`, `session_id` changes after 30 minutes without an event, and events that find no network are sent when it's back, also after a restart, with the time when they happened. What still waits is sent when a page closes or an app goes to the background. Nothing is stored until your app calls `enable()`, and `disable()` deletes everything. See [Browsers and mobile apps](https://event-spec.io/docs/sdks/devices). Nothing changes on servers, Kotlin and Swift ones included: they don't need these packages.
- **The event-spec server provider takes an `eventStore`** in TypeScript, Kotlin and Swift, which gets the events that it can't send. The packages above have one.
- **`event-spec audit <source> --upload`** sends the audit report to your server, which keeps the last one of each source. The admin UI then shows which apps use an event and where, and which events were not found in any code. The `audit` GitHub Action has the inputs `upload` and `upload-branch` for it, and uploads only from one branch, the default one unless you say otherwise. It sends file paths and line numbers, not code. A failed upload exits with 2, so that you can tell it from a failed audit. See [Upload the report](https://event-spec.io/docs/cli/audit#upload-the-report). Update the server first.
- **`GET` and `POST /v1/sources/{name}/audit`** read and upload these reports. If you embed the server with a `Store` of your own, it needs three new methods: `GetAuditReport`, `SaveAuditReport` and `ListAuditReports`.
- **`event-spec mcp`** is an MCP server for coding agents, such as Claude Code, Cursor and VS Code. The agent can find events, see how to call them, check a spec or an example event, see what a change breaks, audit a source, and write a new event version for you to review. It can't publish. It works with local, git and server registries, and never returns API keys. See [event-spec mcp](https://event-spec.io/docs/cli/mcp).
- **The VS Code extension is on [Open VSX](https://open-vsx.org/extension/event-spec/event-spec)**, so VSCodium, Cursor and other editors that don't use the Visual Studio Marketplace can install it from their Extensions view and keep it up to date.
- **The Eclipse plugin has an update site, `https://event-spec.io/eclipse/`.** Add it in **Help ▸ Install New Software…**, and **Help ▸ Check for Updates** finds new versions. The plugin is now signed. Each release still has the zip, to install by hand.
- **`codegen.ExampleCall`** writes an example call of an event's generated wrapper, in every language that `generate` supports.
- **`analytics.WithMessageID`** sets the message ID of a call in the Go SDK, for a program that relays events.
- **The answer to `POST /v1/batch` names the events that were rejected**, by their place in the batch and with the reason, and the server logs a warning.

### Changed

- **Breaking: the event-spec server provider of every SDK sends events in batches.** It made one request per call, and now queues calls and sends up to 100 of them in one request, every 10 seconds or when a batch is full. The batching and queue settings, which it ignored before, now apply. Two things to check when you update:
  - Call `shutdown` before your program ends, and `flush` before a serverless function returns, or the events still in the queue are lost.
  - A call no longer reports that its event couldn't be delivered. `flush` and `shutdown` report failures of what they send. Kotlin and Swift report them from the call that fills a batch, too.
- **One bad event in a `POST /v1/batch` no longer stops the ones after it.** The server sends every event it can and answers 202. A batch with an unknown event type is refused before any of it is sent. A `track` event without `event_name`, and a `page` event without `name`, are rejected, as they are outside a batch. Update the server before the SDKs: an older one stops at the first bad event, and the SDKs then send the batch again in halves.
- **The TypeScript and Kotlin event-spec server providers retry only what can succeed later**: network errors and the statuses 429, 500, 502, 503 and 504, as the other SDKs do. They retried every error, such as a wrong key.

### Fixed

- **The Eclipse plugin works in an Eclipse without LSP4E that runs on Java 21.** The LSP4E that was installed with it needed parts for Java 25, so the plugin didn't start.
- **The `audit` GitHub Action marks raw `track` calls in the code even when every event is used**, and also when the CLI prints a warning. In both cases it left the annotations out.
- **`event-spec audit --report json` writes `[]` instead of `null`** when no event is used, unused or rogue.
- **In TypeScript and Kotlin, `flush` and `shutdown` wait for a batch that is already being sent.** They returned before it arrived, and in Kotlin a shutdown could cut it off. This is for every provider with a queue.

## [0.22.0] - 2026-12-29

The TypeScript packages are on npmjs, under new names. If you use the TypeScript SDK, change your imports and generate your code again when you update. Nothing changed for the other languages.

### Changed

- **Breaking: the TypeScript packages are on npmjs, as `@event-spec/…`.** `npm install @event-spec/api` works without an `.npmrc` or a token. `@dejanradmanovic/event-spec-api` is now `@event-spec/api`, and the hooks and providers follow the same pattern, such as `@event-spec/provider-amplitude`. `@dejanradmanovic/event-spec-provider` is now `@event-spec/provider-event-spec`. To update, install the new packages, change your imports and run `event-spec generate`, since generated code imports the new name. Versions up to 0.21.1 stay on GitHub Packages under the old names, and new versions are only on npmjs.

## [0.21.1] - 2026-12-29

Puts the VS Code extension on the Visual Studio Marketplace. Nothing else changed since 0.21.0.

### Fixed

- **The VS Code extension can be installed from the Visual Studio Marketplace.** Publishing 0.21.0 there failed, since the extension named a publisher that doesn't exist. Its ID is now `event-spec.event-spec`. VS Code sees that as another extension, so if you installed a `.vsix` of 0.21.0 or earlier, uninstall that one first: `code --uninstall-extension dejanradmanovic.event-spec`.

## [0.21.0] - 2026-12-29

A security release: update before you pull or generate from a registry that other people can change. The VS Code extension and the JetBrains plugin are now on their marketplaces. Names in event specs have allowed characters, which can refuse a spec that was accepted before: run `event-spec validate` after updating.

### Added

- **The VS Code extension is on the Visual Studio Marketplace.** Search for [Event Spec](https://marketplace.visualstudio.com/items?itemName=event-spec.event-spec) in the Extensions view, and VS Code keeps it up to date. Each release still has the `.vsix`, to install by hand.
- **The JetBrains plugin is on the JetBrains Marketplace.** Search for Event Spec in **Settings ▸ Plugins ▸ Marketplace**, and the IDE offers its updates. JetBrains reviews each version before it's listed, which can take a few days. Each release still has the zip, to install by hand, and it's now signed.
- **The `form` package** describes an event spec, source, destination or `event-spec.yaml` as a form, and makes a form's changes to its text while keeping the rest, comments included. The language server's forms are built on it, and Go programs can now use it too.
- **`analytics.WithTimestamp`** sets when an event happened, for a program that sends it later, **`Client.Shutdown`** sends what a client's providers hold and stops them, and **`Server.Shutdown`** does the same for a registry server embedded in a Go program.
- **`spec.CheckEventDef`** checks the text of one event spec that isn't in a workspace, and says which line each problem is on.

### Changed

- **Comparing versions covers a property's `pattern`, `minimum`, `maximum`, `default` and `aliases`, and adding or removing a whole `enum`.** A constraint that may refuse values it took before needs a major version, one that only allows more a minor one. Before, `diff`, `validate`, publishing and the registry's UI didn't notice such a change, so publishing it over the same version was accepted and lost, and a new `enum` counted as harmless. Published versions stay as they are.
- **Breaking: event names, property names and enum values have [allowed characters](https://event-spec.io/docs/spec-reference/event#allowed-characters).** An event's `name` takes letters, digits, `_` and `-`, a property's name also spaces, and both start with a letter after any `_`. `event_name` and enum values stay on one line, and a version is three numbers with nothing after them. `validate`, publishing and `generate` refuse others and name the field and the value. To keep what providers get, publish the event under an allowed `name` with the same `event_name`, and rename a property such as `$revenue` back in `provider_overrides`.
- **Every change to a property is reported.** Making one optional hid a removed enum value in the same version, so a breaking change could pass as a minor one.

### Fixed

- **A git cache at another version than `event-spec.yaml` has is refused.** After a failed `event-spec pull`, or a change of `registry.ref` or `registry.branch` without a pull, commands such as `validate` and `generate` used what was in the cache and said nothing. They now ask you to run `event-spec pull`. A CI job that goes on after a failed pull can stop here. Projects that pin different versions of one repository on the same computer need a `registry.cache_dir` each.
- **A source's event pattern can have a glob before `/**`.** `**/**` and `*/**` now match every event, and `shop*/**` every event in the namespaces that start with `shop`. They matched nothing, so `generate`, `audit` and the registry server left those events out.
- **An event's form no longer ends with a field named "X order"**, which isn't a setting, in VS Code and JetBrains IDEs.
- **A form edit that adds a list item past the end of a list that isn't there yet is refused.** It wrote the list as `null`.
- **The registry server's relay notices a changed or deleted source or destination.** It kept sending events with the settings a source had when its first event arrived, such as an old key or address, and took events for a deleted source, until it was restarted. Events accepted before a change still go where they were going.
- **The relay keeps an event's `timestamp`.** Destinations got the time the server received the event, although the API documents the field and the SDKs send it.
- **`event-spec serve` sends the relayed events it still holds before it exits** on `SIGINT` or `SIGTERM`. They were lost.
- **`event-spec validate` works with a server registry.** It refused to run with `registry.mode: server`. It now checks `event-spec.yaml` and the workspace's files, and what they refer to can also be on the server: the versions sources pin, and the destinations sources and event specs name.
- **`event-spec audit` works without a source with a server registry.** It refused to run with `registry.mode: server` unless a source was named. A named source can now also be one that is only on the server.
- **The language server checks version pins and destination names with a server registry** as `validate` does. It marked every pin as an error, and showed a message about the registry mode. While a server registry can't be reached, or a git registry hasn't been pulled, it reports no reference that may be in the registry.
- **`registry.branch: HEAD` gets advice that helps.** `event-spec pull` and `event-spec validate` said to use `registry.branch`, the setting it was already in. They now ask for the name of the branch to follow.

### Security

- **`event-spec pull` and `event-spec new` no longer print the token in a git address.** Both showed `registry.remote` as it was, and git's messages can show a token from `remote` or from `url.*.insteadOf` when a pull fails. All of them now have `***` in its place. If you keep a token in the address, replace it if other people can read the logs.
- **`event-spec pull` no longer runs a command from `event-spec.yaml`.** A `registry.remote` that begins with `-`, such as `--upload-pack=<command>`, was given to git as an option, so anyone who could change that file could run commands on the computer of whoever pulled. `pull` now refuses it before it runs git, as it does for `branch` and `ref`, and `validate` reports all three. Update before you pull in a repository you don't trust.
- **The `generate` action no longer runs what a branch's name says.** With `commit` and `open-pr` it put the name into its script as it was, and Git allows a name such as `x$(command)`, so somebody who could only push a branch could run commands with the workflow's token.
- **Text in an event spec can no longer become code in what `generate` writes.** Enum values, property names, `event_name` and descriptions were copied into the source as they were, so somebody who could change a spec in a shared registry could run code in the apps generated from it. They are now escaped for each language, and `generate` checks names itself, whether or not the specs were validated.
- **An event's name can no longer make `generate` write outside `--out`.** A name such as `../../x` did.
- **`event-spec serve` no longer prints the database password.** The line it logs at startup, and the error about an address that isn't valid, showed the whole `--db` value. Change the password if other people can read the server's logs.
- **The registry server no longer allocates a destination's whole `batch_size` up front.** A destination config with a very large `batch_size`, which anyone allowed to create or update destinations could send, made the server allocate a buffer of that size when it checked the destination or built its provider, failing the request or using up its memory. A provider's queue now allocates room for at most 1,024 messages to start with, and grows as messages arrive, to `batch_size` and `max_queue_size` as before.
- **A secret given in place of its variable name or file path stays out of errors.** With `secret_type: env_var` or `file`, an error that the variable isn't set or the file can't be read showed the configured value, so a key put there by mistake was written to logs. The value is shown only when it looks like a variable name, in capitals such as `AMPLITUDE_API_KEY`, or a path with a separator.
- **The registry client's offline cache keeps its files in the cache directory**: a namespace or an event's name holding a backslash, a colon or `..` can no longer name a file outside it, on Windows too.

## [0.20.0] - 2026-12-26

Brings event-spec to four more editors: a Zed extension, with the language server's commands as
code actions; a Sublime Text package on the LSP package, published for Package Control as
`dejanradmanovic/LSP-event-spec`; an Emacs package for eglot and lsp-mode, with
`completing-read` finders and a menu of New commands; and docs that set up Helix, Kakoune and
Kate, whose own clients need no plugin. The language server lists the workspace in an editor's
symbol picker, can wait for a workspace, offers its commands as code actions and opens the
file one writes, and takes a path as its root. `event-spec new source` and `new destination`
ask for what they need when given no name.

### Added

- **Docs for Helix, Kakoune and Kate**, whose own language server clients run `event-spec lsp` with no plugin: the setup for each, with yaml-language-server alongside, the server's commands as code actions, and, in Helix and Kakoune, the commands to run by name, with their JSON arguments, to make a new event, source or destination.
- **The language server's `initializationOptions.showDocument`**, for an editor that opens a file the server asks it to but doesn't say so in its capabilities, such as Helix and Kate: with `codeActions`, the server then opens the file a command writes, such as a new event's.
- **Emacs package** (`editors/emacs`), for Emacs 29 or later, with eglot or lsp-mode: the language server for an Event Spec workspace's YAML files, from the nearest `event-spec.yaml` up, so in a monorepo too, with `event-spec-eglot-setup` or `event-spec-lsp-setup`. Elsewhere, eglot keeps the server it had for YAML files. `event-spec-find-event`, `-source` and `-destination` list the workspace with `completing-read` and open the one chosen, a registry copy without a file in a read-only buffer; `event-spec-dispatch` is a menu of the new commands, for a workspace, an event, a source, a destination or an event's next version, and of validate, generate, pull and publish. It runs the `event-spec` on `PATH`, or `event-spec-executable`.
- **Sublime Text package** (`editors/sublime`), for Sublime Text 4 on the LSP package, published for Package Control as `dejanradmanovic/LSP-event-spec`: the language server for an Event Spec workspace's YAML files, from the nearest `event-spec.yaml` up, so in a monorepo too, and commands that go to an event's versions, a source or a destination, make a workspace, an event, a source, a destination or an event's next version and open it, and validate, generate, pull and publish. A registry copy without a file opens read-only. It runs the `event-spec` on `PATH`, or the `command` its settings give.
- **Zed extension** (`editors/zed`): the language server for an Event Spec workspace's YAML files, with diagnostics, completion and hover, the workspace's events, sources and destinations in the project symbol picker, and its commands as code actions: validate the workspace or a source, generate, make an event's next version, pull a git registry, and publish an event spec to a server registry. A file a code action makes opens. Its docs give Zed tasks that make a workspace, an event, a source or a destination in the terminal. It runs the `event-spec` on `PATH`, or the one its settings name, and is licensed GPL-3.0, which Zed's extension registry accepts.
- **The language server offers its commands as code actions**, with `initializationOptions.codeActions`, for an editor that runs commands only that way: on a source, validate and generate it; on an event spec, its next minor, major or patch version, or publish it to a server registry; on any workspace file, validate the workspace, generate every source and pull a git registry. It then opens a file a command writes, with `window/showDocument`.
- **The language server lists the workspace in an editor's symbol picker**: `workspace/symbol` returns each event version, newest first, with its status and event name, and each source and destination, that has a file in the workspace, so Zed's project symbols, and the symbol search of other editors, find and open them.
- **The language server can wait for a workspace**, with `initializationOptions.requireWorkspace`, for an editor that starts it for every YAML file: without an `event-spec.yaml`, it reports, completes and describes nothing, and looks again when a file is opened or saved.

### Changed

- **`event-spec new source` and `new destination` ask for what they need without a name**, as `event-spec new` does for an event: the name, and the language or provider unless its flag is set. With a name, the flag is still required.
- **The language server's `initializationOptions.root` takes a path**, absolute or relative to the folder the editor opened, as well as a `file:` URI.

## [0.19.0] - 2026-12-26

Brings event-spec to three more editors, each released with event-spec under the same
version: a JetBrains plugin and an Eclipse plugin, each with a view of the workspace's events,
sources and destinations, New actions and a form editor, attached to each release as a zip, and
a Neovim plugin with pickers and New commands, published for plugin managers as
`dejanradmanovic/event-spec.nvim`. The language server completes the workspace's events,
versions, destinations and properties in YAML, and takes its folder from
`initializationOptions.root`. The VS Code extension opens files from its views in the form
editor and reverts a source or destination to the last commit. The registry server waits for a
locked SQLite database instead of failing a write, the TypeScript OpenTelemetry hook's spans are
exported in browsers, and the event-spec provider sends every context attribute to the relay.

### Added

- **Neovim plugin** (`editors/neovim`), for Neovim 0.11 or later, published for plugin managers as `dejanradmanovic/event-spec.nvim`: the language server for an Event Spec workspace's YAML files, enabled as `event_spec` with `vim.lsp.enable()`; `:EventSpec events`, `sources` and `destinations` pickers through `vim.ui.select`, from any registry mode, where choosing an event offers its versions, its calls, its next version, deprecating or deleting it, publishing a version and deleting one not released yet, and a registry item with no file opens read-only; `:EventSpec new workspace`, `event`, `source`, `destination` and `version`; `:EventSpec validate`, `generate`, `pull` and `publish`; and `:checkhealth event-spec`. The editor docs also set up Vim, with vim-lsp or coc.nvim.
- **JetBrains plugin** (`editors/jetbrains`), for IntelliJ IDEA and the other JetBrains IDEs from 2025.3, on LSP4IJ: diagnostics, completion and quick documentation from `event-spec lsp`; an Event Spec tool window with Events (their versions, status and usage per source, with search), Sources and Destinations tabs, from any registry mode, with Pull and Publish, delete, revert to the last commit, and deprecate or delete an event; New ▸ Event Spec ▸ Workspace, Event, Source and Destination, and New Version on an event spec; a Form tab beside each workspace file's Text tab, whose edits keep the file's comments and undo as usual; and Validate, Generate, Pull and Publish in Tools ▸ Event Spec and Search Everywhere. Each release attaches it as `event-spec-jetbrains-<version>.zip`.
- **Eclipse plugin** (`editors/eclipse`), for the Eclipse IDE from 2026-03, on LSP4E: diagnostics, completion and hover from `event-spec lsp`, with a language server for each project that has a workspace; an Event Spec view with Events (their versions, status and usage per source, with search), Sources and Destinations tabs, from any registry mode, with Pull and Publish, delete, revert to the last commit, and deprecate or delete an event; New wizards for a workspace, an event, a source and a destination, and New Version on an event spec; an Event Spec editor for workspace files, with a Form tab beside the Source tab, whose edits keep the file's comments and undo as usual; and Validate, Generate, Pull and Publish in Project ▸ Event Spec and Quick Access. Each release attaches its update site as `event-spec-eclipse-<version>.zip`.
- **The language server takes its workspace folder from `initializationOptions.root`**, for an editor whose workspace folders aren't the one to work on, such as Eclipse, which lists every project it has open. It comes before the workspace folders and `rootUri`.
- **The VS Code extension reverts a source or destination to the last commit.** One whose file has changed since then has a revert button in the Sources or Destinations view, which puts the file back as committed, unsaved changes included. Reverting a file that was never committed moves it to the trash.
- **The language server completes the workspace's events, versions, destinations and properties in YAML**, where the form offers them: a source's events and version pins, the destinations of a source or an event, an event's `provider_overrides` keys, by destination or provider type, and the keys of an override's `property_map`, the event's properties. A space triggers completion too, so it opens after `- `. The form offers the same `provider_overrides` and `property_map` keys as dropdowns.

### Changed

- **The VS Code extension opens a workspace file from its views in the form editor.** Clicking an event version, a source or a destination opened its YAML; it now opens the form, and **Open as Text** in the item's right-click menu opens the YAML.

### Fixed

- **The registry server no longer fails a write on a locked SQLite database.** `event-spec publish` of several specs could fail with `database is locked (SQLITE_BUSY)`, since the database was opened with no busy timeout and a write failed at once when another connection, such as the one that reads the webhooks after each publish, held the lock. The server now opens a SQLite database with a 5-second busy timeout and in WAL mode, unless the DSN sets them. WAL keeps `-wal` and `-shm` files next to the database.
- **The VS Code extension deletes a version that deprecating or deleting an event just made.** With a local or git registry, only a latest version still in `draft` could be deleted, so the version **Deprecate** or **Delete** made, which has its new status, couldn't be. A latest version whose file has never been committed can now be deleted too, whatever its status. The extension also reads git's status again when it refreshes its views, so a file a command just wrote shows as uncommitted at once.
- **The TypeScript OpenTelemetry hook's spans are exported in browsers.** With a context manager that doesn't keep the active context across an `await`, such as the browser's `StackContextManager`, a call's span and its provider spans were started but never ended, so they were never exported, and the spans of requests a provider made pointed to a parent that didn't exist. Each span now ends when its call or provider settles, with its outcome, under any context manager. The OpenTelemetry hook page shows a browser setup with `@opentelemetry/sdk-trace`, in place of the deprecated `@opentelemetry/sdk-trace-web`.
- **The event-spec provider sends every context attribute to the relay.** It sent only `user_agent`, `ip_address` and attributes with names of its own, so `locale`, `timezone`, `library`, `app`, `device`, `os`, `network` and `screen` were lost on the way: an app moved from a vendor's provider to the relay lost them, and so did an event whose `context_properties` listed one. Each is now sent under its own name in every SDK, and the relay's providers get the same context a provider in the app would.

## [0.18.0] - 2026-12-26

Rounds out the VS Code extension, now released with event-spec under the same version, with
its `.vsix` attached to each release. It deletes sources and destinations, deprecates and
deletes events (as their next version, with `event-spec new version --status`), discards a
version that hasn't been released, validates one source, searches the events, opens the
workspace settings, saves from the form, and offers the workspace's events, versions and
destinations as choices in a source's form. A form that re-rendered while its file had
findings no longer does.

### Added

- **Validate one source.** The language server's `event-spec.validate` takes a source's name and reports only what concerns it: its file, the event specs it includes and the destinations it sends to. In the VS Code extension, each source has Validate and Generate buttons; the workspace's Validate and Generate are buttons in the Events and Sources lists; and the Sources and Destinations lists have the gear that opens the workspace settings, as Events does. Deleting a file the extension has open no longer asks to save it.
- **The VS Code extension deletes a version that hasn't been released**, such as a new version you changed your mind about: one a server registry doesn't have yet, or in a local registry an event's latest version while it's a draft. Its file moves to the trash.
- **`event-spec new version --status`** makes the next version with a status other than `draft`, such as `--status deprecated`, or `--major --status deleted` to delete an event while its earlier versions stay. The language server's `event-spec.new.version` takes `status` too.
- **The VS Code extension is released with event-spec**, with the same version: each GitHub release has `event-spec-vscode-<version>.vsix`.
- **A form changes `$schema`**, choosing between the schema versions for the file, to move it to another one; a `$schema` the form adds goes first in the file.
- **The VS Code extension's form editor has a Save button**, enabled while the file has changes not saved yet.
- **The VS Code extension opens the workspace settings**, `event-spec.yaml`, in the form editor, from the gear in the Events, Sources and Destinations lists or **Event Spec: Open Workspace Settings**.
- **The VS Code extension searches events.** The Events view's search button, or Ctrl+F in it, lists only the events whose `namespace/name` or event name matches what you type.
- **The VS Code extension deletes and retires.** Delete a source or destination from the Event Spec view, and deprecate or delete an event, as its next version with that status. The form editor has a remove button on every optional setting the file has. A setting that lists values but takes others too, such as a destination's `provider`, is a dropdown of every value with **Other…** for any other, where it used to suggest only values matching the one set. A source's events, version pins and destinations are dropdowns of the workspace's events, namespaces, versions and destinations, with **Other…** for a glob of your own; the language server's form offers them to any editor.

### Fixed

- **The form editor no longer re-renders itself over and over** while a file has findings, which closed an open dropdown and made the form unusable. Describing a form published diagnostics, and the editor asked for the form again whenever diagnostics changed; the language server's `event-spec/form` now publishes nothing.

## [0.17.0] - 2026-12-26

Brings the tracking plan into the editor. A VS Code extension shows the workspace's events,
sources and destinations, makes new ones, and edits any workspace file in a form, on top of
the language server, which now lists the catalog, scaffolds files and describes forms for any
editor. `event-spec audit` scans Kotlin and Python and reports only raw track calls as rogue,
and `validate` checks that a destination sets the keys its provider needs.

### Added

- **VS Code extension** (`editors/vscode`), for VS Code and editors built on it: diagnostics, completion and hover from `event-spec lsp`; an Event Spec view of the workspace's events (with their versions, status and usage per source), sources and destinations, from any registry mode, with Pull and Publish; New Workspace, Event, Source, Destination and Version from the explorer and the command palette; and a form editor for any workspace file, whose edits keep the file's comments and undo as usual.
- `event-spec lsp` answers `event-spec/choices` with the values the scaffolding commands take, such as the languages and providers, from the JSON Schemas, for an editor's pickers.
- `event-spec lsp` describes an event spec, a source, a destination or `event-spec.yaml` as a form, a tree of fields from its JSON Schema with their values and findings, and turns changed values into an edit of the YAML that keeps its comments and formatting (`event-spec/form`, `event-spec/formEdit`). A published event spec version is read-only in a form, which offers a new version instead.
- **`event-spec audit` scans Kotlin.** A Kotlin source gets a coverage report, from `.kt` and
  `.kts` files: calls to the generated wrappers count as uses, and raw
  `track(Event(name = "Event Name"))` and `track(Event("Event Name"))` calls are reported as
  rogue. Calls in comments and strings don't count, and neither do the wrappers' own
  definitions. The language server's catalog shows Kotlin sources' usage too.

- **`event-spec audit` scans Python.** A Python source gets a coverage report, from `.py`
  files: calls to the generated functions, bare or through their module, count as uses, and
  raw `track(Event("Event Name"))` and `track(Event(name="Event Name"))` calls are reported as
  rogue. Comments, strings and docstrings are skipped, `def` and `class` lines aren't calls, and
  `venv` and `site-packages` folders aren't scanned. Wrapper names come from each language's
  code generator, so Python's snake_case names, and names escaped because they're keywords,
  match what `generate` writes. The language server's catalog shows Python sources' usage too.

- **The language server lists the workspace's events, sources and destinations.** The
  `event-spec/catalog` request returns them from a local, git or server registry, with each
  event's versions and statuses and, from the scan `event-spec audit` runs, whether each source's
  code calls the event and where. A registry item with no file in the workspace, such as a git
  cache file or a server's copy, opens read-only through `event-spec/document`. The server sends
  `event-spec/catalogChanged` when the catalog may have changed. The `event-spec.pull` and
  `event-spec.publish` commands run `pull` and `publish`, and refuse what they refuse, with the
  same message.

- **Any API key can list the registry server's sources and destinations.** `GET /v1/sources`
  returns every source, and `GET /v1/destinations` every destination, with its config. In
  Go, the local, git and server registries implement a new `registry.Catalog` interface, with
  `Sources` and `Destinations` sorted by name, for tools that show the whole workspace.

- **Scaffolding commands for the whole workspace.** `event-spec init` writes `event-spec.yaml`
  for a local, git or server registry and creates its folders. `event-spec new source <name>
  --language <language>` writes a source that generates code for every event, and `event-spec
  new destination <name> --provider <provider>` writes a destination with the config keys the
  provider needs as `${VAR}` references, so no secret goes into the file. `event-spec new
  version <namespace/name>` copies an event's latest version file to the next version
  (`--minor` by default, or `--major` or `--patch`) as a draft with an empty changelog, keeping
  its comments. Every file starts with its `$schema` key, passes `validate`, and is never
  written over an existing one. The language server runs them as the commands
  `event-spec.init`, `event-spec.new.event`, `event-spec.new.source`,
  `event-spec.new.destination` and `event-spec.new.version`, which return the file to open, for
  editors' "New" menus.

- **A drop result any hook can return.** A `before` hook drops an event on purpose, such as
  for missing consent, bot traffic or a test account, by returning `hooks.Drop(reason)` in Go
  or throwing `EventDroppedError` in TypeScript, Kotlin, Swift and Python. No provider gets
  the event, and the call returns normally: its detailed variant reports the event as dropped,
  with the reason. The hooks that already ran see the drop when the call ends: the logging
  hooks write an `analytics event dropped` line with a `drop_reason` field, and the
  OpenTelemetry hooks mark the call span as dropped with the hook's reason. The registry
  server's relay answers `202 Accepted` for a dropped event. Shared test vectors check that
  every SDK behaves the same.

### Changed

- The Amplitude provider refuses an empty API key when it is created, in every SDK, as the other providers do. It used to start and send batches Amplitude rejects. In Swift, `AmplitudeError` has a new `invalidConfiguration` case; in Python, the error is `event_spec_amplitude.ConfigError`.
- `event-spec validate` checks that a destination's `config` sets the keys its provider needs: `api_key` for Amplitude, PostHog, Mixpanel, Segment, RudderStack and Google Analytics 4, RudderStack's `data_plane_url`, GA4's `measurement_id` or `firebase_app_id` (one, not both), and Generic HTTP's `base_url`. A `"${VAR}"` reference counts as set. A destination without them used to pass and now fails. The destination JSON Schema marks the same keys `required`.
- **A sampled-out event is no longer an error in Go, TypeScript, Kotlin and Swift.** Sampling
  drops events through the new drop result, so `track` and the other calls return normally for
  a sampled-out event instead of returning or throwing the sampling error, as Python already
  did. The sampling error is a kind of drop result, so the hooks that check for it still match
  it. Code that caught the sampling error from `track` to ignore it can stop doing so. The
  logging hooks now log a drop by a hook registered after them, and Python's drop reason for
  sampling is now `sampling policy`.

- **The `validate` action's pull request comment lists changes as tables.** Each changed spec
  version file gets a table of its changes, with the field, its value before and after, and
  whether the change is breaking, plus what callers must do about each breaking change. A
  version that doesn't cover its changes names the version to use instead. What fails the
  check, the counts and the action's outputs are unchanged. The check now needs `jq` on the
  runner, which GitHub-hosted runners have.

### Fixed

- **`event-spec audit` no longer reports ordinary method calls as rogue events.** Every
  method call that wasn't an event wrapper, such as `fmt.Println`, was listed as an event
  "sent but not in spec". Rogue events are now only raw `track` calls with a literal event
  name, which send an event past the typed wrappers.
- **`event-spec audit` reads TypeScript and Swift calls correctly.** A call in a comment, a
  string or a template literal no longer counts as a call, a call split across lines is found,
  and a file with a very long line, such as a minified bundle, is scanned instead of skipped.
  Raw `track` calls are reported as rogue in the shapes the SDKs take:
  `track("Event Name", …)` and `track({ name: "Event Name" })` in TypeScript, and
  `track(Event(name: "Event Name"))` in Swift.
- **`event-spec audit` skips the generated wrappers.** Files with the `Code generated by
  event-spec. DO NOT EDIT.` header aren't scanned, so the wrappers' own `track` calls are no
  longer reported as rogue when the scanned path includes the generated code.

## [0.16.0] - 2026-12-25

Adds editor support. `event-spec lsp` is a language server that reports `validate`'s findings
as you type and completes and describes keys and values, and every workspace file has a JSON
Schema that YAML language servers can use, named in a `$schema` key.

### Added

- **`event-spec lsp`, a language server for editors.** An editor starts it over stdin and
  stdout. It reports what `event-spec validate` reports, on the unsaved text and at the line
  each finding is about. It completes and describes keys and values from the JSON Schemas,
  including a destination's provider config, and runs `validate` and `generate` as the
  commands `event-spec.validate` and `event-spec.generate`. The editor support page shows how
  to set it up in Neovim, Helix, Emacs, Sublime Text, Vim and JetBrains IDEs.
- **JSON Schemas for workspace files.** Event specs, sources, destinations and
  `event-spec.yaml` have a JSON Schema each, at `https://event-spec.io/schemas/<kind>/v1`, so an
  editor running a YAML language server completes their keys and values, shows each field's
  description, and marks what a file can't have. Each file names its schema in a `$schema`
  key, which sources, destinations and `event-spec.yaml` now accept too: `validate` reports a
  value other than their own schema's. A destination's schema knows each built-in provider's
  `config` keys.

## [0.15.0] - 2026-12-25

Adds the Google Analytics 4 provider, in every SDK and on the registry server. It sends `track`
and `page` calls to a GA4 web or app data stream through the Measurement Protocol, with
`identify` traits as user properties, and nested properties as JSON. `provider_overrides` are
now applied, and `event-spec validate` can write its findings as JSON.

### Added

- **`event-spec validate --format json`.** Writes one JSON document to stdout, with `ok`,
  the error and warning counts, and every finding: its severity, file, line and column, the
  setting it is about, and its message. Nothing goes to stderr, and the exit code is unchanged.
  A `validate` block in `event-spec.yaml` sets `format` and `strict` defaults, which the flags
  override. Text output is unchanged.
- **`provider_overrides` can move a field out of an object property.** A `property_map` key
  with a dot, such as `shipping_address.city: ship_city`, sends that field as a property of
  its own under the new name, and the rest of the object under its own name, for providers
  such as GA4 that take no objects. It works in every language's runtime and in the registry
  server's relay. `event-spec validate` checks that the path starts at a declared `object`
  property.
- **GA4 provider (Python).** The `event-spec-ga4` package sends the same requests as the Go
  provider: `track` and `page` calls to a Google Analytics 4 web or app data stream through the
  Measurement Protocol, with `identify` traits sent as `user_properties` on the user's later
  events, nested properties sent as JSON, and a call GA4 would drop failing when it is made. It
  uses only the standard library.
- **GA4 provider (Swift).** The `EventSpecGA4` library sends the same requests as the Go
  provider: `track` and `page` calls to a Google Analytics 4 web or app data stream through the
  Measurement Protocol, with `identify` traits sent as `user_properties` on the user's later
  events, nested properties sent as JSON, and a call GA4 would drop failing when it is made. It
  sends with `URLSession` and adds no package dependency.
- **GA4 provider (Kotlin).** The `io.event-spec:kotlin-provider-ga4` artifact sends the same
  requests as the Go provider: `track` and `page` calls to a Google Analytics 4 web or app data
  stream through the Measurement Protocol, with `identify` traits sent as `user_properties` on
  the user's later events, nested properties sent as JSON, and a call GA4 would drop failing
  when it is made. It depends only on `kotlin-api`.
- **GA4 provider (TypeScript).** The `@dejanradmanovic/event-spec-provider-ga4` package sends
  the same requests as the Go provider: `track` and `page` calls to a Google Analytics 4 web or
  app data stream through the Measurement Protocol, with `identify` traits sent as
  `user_properties` on the user's later events, nested properties sent as JSON, and a call GA4
  would drop failing when it is made. It sends with `fetch` and needs only
  `@dejanradmanovic/event-spec-api`.
- **GA4 provider (Go).** `provider/ga4` sends `track` and `page` calls to a Google Analytics 4
  web or app data stream through the Measurement Protocol, globally or to the EU endpoint. A
  page call is a `page_view` event. `identify` keeps the user's traits and sends them as
  `user_properties` with that user's later events, unless that is turned off, when it fails as
  unsupported; `group` and `alias` fail as unsupported. A flush sends each user's events in
  requests of up to 25 events under 130 kB. An object or array property, other than `items`,
  is sent as its JSON under its own name, within GA4's 100-character value limit, or 500 with
  the GA4 360 setting; a boolean or object trait is sent as a string. A call GA4 would drop,
  such as an invalid or reserved name or a value over the limit, fails when it is made. A
  debug option sends to GA4's validation server and fails on what it reports. The API secret
  can be read from an environment variable or a file, and never appears in an error. It uses
  only the standard library. The registry server accepts `provider: ga4` destinations.

### Changed

- **The registry server checks a destination's config when it is saved.** Creating or
  updating a destination, in the admin UI or through `POST`/`PUT /v1/admin/destinations`, now
  fails with the provider's error when the config is one it can't use, such as a GA4
  destination with neither `measurement_id` nor `firebase_app_id`, or a `batch_size` that is
  not a number. Until now such a destination was saved and only failed when events were
  relayed to it. A `"${VAR}"` value counts as set, whether or not the variable is set on the
  server. The destination form's YAML reference now covers `ga4` and `amplitude` too.
- **`provider_overrides` are applied.** An event spec's `provider_overrides` now rename the
  event and its properties for the providers they name, in generated code for every language
  and in the registry server's relay. Until now the field was read but had no effect, so a
  spec that already sets it starts sending the overridden names to those providers once its
  code is regenerated or the server is upgraded. Each key is a destination name or a provider
  type name, and a provider takes the override under its destination name before the one under
  its type name. `event_name` replaces a `track` event's name, and `property_map` renames
  properties, or an `identify` or `group` event's traits. Hooks still see the spec's names. A
  call can pass its own overrides in its track options. `event-spec validate` now fails on a
  `property_map` that names an undeclared property, renames to an empty name or sends two
  properties under one name, an `event_name` on an event that isn't `track`, and a
  `property_map` on an `alias` event; a spec it passed before can fail on these.

## [0.14.0] - 2026-12-25

Adds the RudderStack provider, in every SDK and on the registry server. It sends `track`,
`identify`, `group`, `page` and `alias` to the HTTP API of a RudderStack data plane, Cloud or
self-hosted.

### Added

- **RudderStack provider (Python).** The `event-spec-rudderstack` distribution sends the same
  requests as the Go provider: `track`, `identify`, `group`, `page` and `alias` to the HTTP API of
  a RudderStack data plane, Cloud or self-hosted, with requests kept under 500 KB and a call
  RudderStack would reject failing when it is made. It needs only the `event-spec` runtime and the
  standard library.
- **RudderStack provider (Swift).** The `EventSpecRudderStack` library sends the same requests as
  the Go provider: `track`, `identify`, `group`, `page` and `alias` to the HTTP API of a
  RudderStack data plane, Cloud or self-hosted, with requests kept under 500 KB and a call
  RudderStack would reject failing when it is made. It sends with `URLSession` and adds no package
  dependency.
- **RudderStack provider (Kotlin).** The `io.event-spec:kotlin-provider-rudderstack` artifact
  sends the same requests as the Go provider: `track`, `identify`, `group`, `page` and `alias` to
  the HTTP API of a RudderStack data plane, Cloud or self-hosted, with requests kept under 500 KB
  and a call RudderStack would reject failing when it is made. It needs only the Kotlin API
  artifact.
- **RudderStack provider (TypeScript).** The `@dejanradmanovic/event-spec-provider-rudderstack`
  package sends the same requests as the Go provider: `track`, `identify`, `group`, `page` and
  `alias` to the HTTP API of a RudderStack data plane, Cloud or self-hosted, with requests kept
  under 500 KB and a call RudderStack would reject failing when it is made. It sends with
  `fetch` and needs only `@dejanradmanovic/event-spec-api`.
- **RudderStack provider (Go).** `provider/rudderstack` sends `track`, `identify`, `group`, `page`
  and `alias` to the HTTP API of a RudderStack data plane, Cloud or self-hosted, as messages of
  the same names, with the call's context in RudderStack's `context` object and the time
  stamps RudderStack corrects for clock skew. Requests are batched by count and kept under
  500 KB, and a call RudderStack would reject, such as one without an ID or larger than 32 KB,
  fails when it is made. The write key can be read from an environment variable or a file. It
  uses only the standard library. The registry server accepts `provider: rudderstack`
  destinations.

## [0.13.0] - 2026-12-25

Adds the Segment provider, in every SDK and on the registry server. It sends `track`,
`identify`, `group`, `page` and `alias` to Segment's HTTP Tracking API, in the US or EU region.
A Kotlin reverse proxy now keeps the request's query string.

### Added

- **Segment provider (Python).** The `event-spec-segment` distribution sends the same requests
  as the Go provider: `track`, `identify`, `group`, `page` and `alias` to Segment's HTTP
  Tracking API, in the US or EU region, with requests kept under Segment's 500 KB limit and a
  call Segment would reject failing when it is made. It needs only `event-spec`.
- **Segment provider (Swift).** The `EventSpecSegment` library sends the same requests as the
  Go provider: `track`, `identify`, `group`, `page` and `alias` to Segment's HTTP Tracking API,
  in the US or EU region, with requests kept under Segment's 500 KB limit and a call Segment
  would reject failing when it is made. It adds no package dependency.
- **Segment provider (Kotlin).** The `io.event-spec:kotlin-provider-segment` module sends the
  same requests as the Go provider: `track`, `identify`, `group`, `page` and `alias` to Segment's
  HTTP Tracking API, in the US or EU region, with requests kept under Segment's 500 KB limit and a
  call Segment would reject failing when it is made. It needs only `io.event-spec:kotlin-api`.
- **Segment provider (TypeScript).** The `@dejanradmanovic/event-spec-provider-segment` package
  sends the same requests as the Go provider: `track`, `identify`, `group`, `page` and `alias`
  to Segment's HTTP Tracking API, in the US or EU region, with requests kept under Segment's
  500 KB limit and a call Segment would reject failing when it is made. It sends with `fetch`,
  in browsers and in Node, and needs only `@dejanradmanovic/event-spec-api`.
- **Segment provider (Go).** `provider/segment` sends `track`, `identify`, `group`, `page` and
  `alias` to Segment's HTTP Tracking API as the Segment Spec messages of the same names, with the
  call's context in Segment's `context` object, to the US or EU region. Requests are batched by
  count and kept under Segment's 500 KB limit, and a call Segment would reject, such as one
  without an ID or larger than 32 KB, fails when it is made. The write key can be read from an
  environment variable or a file. It uses only the standard library. The registry server
  accepts `provider: segment` destinations.

### Fixed

- **A Kotlin reverse proxy keeps the request's query string.** With `proxyMode` set to
  `REVERSE_PROXY`, the PostHog, Amplitude and event-spec providers sent requests to the proxy
  without the query string of the URL they rewrote. They now keep it, as the other SDKs do.

## [0.12.0] - 2026-12-25

Adds the PostHog and Mixpanel providers, in every SDK and on the registry server.

The PostHog provider sends every call to PostHog Cloud (US or EU) or your own PostHog: `track`
as the event, `identify`, `group`, `page` and `alias` as PostHog's own events, with the call's
context under PostHog's standard properties. It uses the capture v1 API by default, resending
only the events PostHog asks to retry and reporting the ones it drops, or the legacy `/batch/`
endpoint for an older self-hosted PostHog.

The Mixpanel provider sends `track` to Mixpanel's track API by default, or its import API, and
`identify` and `group` to its user and group profile APIs, in the US, EU or India region.
`page` and `alias` return the unsupported-operation error.

For both, every SDK sends the same requests as the Go provider, and none adds a vendor
dependency.

### Added

- **Mixpanel provider (Python).** The `event-spec-mixpanel` distribution sends the same requests
  as the Go provider: `track` to Mixpanel's track API by default, or its import API, and
  `identify` and `group` to its profile APIs, in the US, EU or India region. The token and a
  service account's secret can be read from an environment variable or a file. It uses only the
  standard library.
- **Mixpanel provider (Swift).** The `EventSpecMixpanel` library sends the same requests as the
  Go provider, in apps and on servers: `track` to Mixpanel's track API by default, or its import
  API, and `identify` and `group` to its profile APIs, in the US, EU or India region. It adds no
  package dependency.
- **Mixpanel provider (Kotlin).** `io.event-spec:kotlin-provider-mixpanel` sends the same
  requests as the Go provider, in apps and on servers: `track` to Mixpanel's track API by
  default, or its import API, and `identify` and `group` to its profile APIs, in the US, EU
  or India region. It needs `io.event-spec:kotlin-api` and uses no Mixpanel SDK.
- **Mixpanel provider (TypeScript).** `@dejanradmanovic/event-spec-provider-mixpanel` sends
  the same requests as the Go provider, in browsers and in Node: `track` to Mixpanel's track
  API by default, or its import API, and `identify` and `group` to its profile APIs, in the
  US, EU or India region. It depends only on `@dejanradmanovic/event-spec-api`, and sends
  with `fetch`.
- **Mixpanel provider (Go).** `provider/mixpanel` sends `track` calls to Mixpanel's events
  APIs and `identify` and `group` calls to its user and group profile APIs, in the US, EU or
  India region. By default it uses the track API that Mixpanel's client SDKs use: the token
  in each event and form posts a browser sends without a CORS preflight, so it works in web
  apps. The import API, for servers, authenticates with the project token or a service
  account and reports each event Mixpanel rejects. Events carry `$user_id` and `$device_id`
  for Mixpanel's simplified ID merge, and the call's context under Mixpanel's default
  properties. `page` and `alias` return the unsupported-operation error. It uses only the
  standard library. The registry server delivers to `provider: mixpanel` destinations.
- **PostHog provider (Python).** `event-spec-posthog` sends the same requests as the Go
  provider: capture v1 by default, resending only the events PostHog asks to retry and
  reporting dropped ones, or the legacy `/batch/` endpoint, to PostHog US, EU or your own
  host. The API key can come from an environment variable or a file. It depends only on
  `event-spec` and the standard library.
- **PostHog provider (Swift).** The `EventSpecPostHog` library sends the same requests as the
  Go provider: capture v1 by default, resending only the events PostHog asks to retry and
  reporting dropped ones, or the legacy `/batch/` endpoint, to PostHog US, EU or your own
  host. It sends with `URLSession` and adds no package dependency.
- **PostHog provider (Kotlin).** `io.event-spec:kotlin-provider-posthog` sends the same
  requests as the Go provider: capture v1 by default, resending only the events PostHog asks
  to retry and reporting dropped ones, or the legacy `/batch/` endpoint, to PostHog US, EU or
  your own host. It depends only on `io.event-spec:kotlin-api`.
- **PostHog provider (TypeScript).** `@dejanradmanovic/event-spec-provider-posthog` sends the
  same requests as the Go provider: capture v1 by default, resending only the events PostHog
  asks to retry and reporting dropped ones, or the legacy `/batch/` endpoint, to PostHog US,
  EU or your own host. It sends with `fetch`, in Node and in browsers, and depends only on
  `@dejanradmanovic/event-spec-api`.
- **PostHog provider (Go).** `provider/posthog` sends every call to PostHog: `track` as the
  event, `identify` as `$identify`, `group` as `$groupidentify` for a configured group type
  (default `company`), `page` as `$pageview` and `alias` as `$create_alias`, with the call's
  context under PostHog's standard properties. It sends to capture v1 by default, resending
  only the events PostHog asks to retry and reporting dropped ones, or to the legacy
  `/batch/` endpoint for an older self-hosted PostHog. The host is PostHog US, EU or your
  own. The registry server delivers to `provider: posthog` destinations.
  `provider/posthog/testdata/wire_bodies.json` records its requests for the other SDKs.

## [0.11.0] - 2026-12-24

Adds the generic HTTP provider, in every SDK and on the registry server: analytics calls as
JSON to endpoints you configure, with batching, retries and OAuth 2.0 access tokens it
refreshes itself, so no one has to write a provider just to send a request. Every SDK sends
the same requests as the Go provider. Destinations become names that mean something
end to end: providers can be registered under a destination's name, generated code
registers a source's destinations by name and sends each event only to the destinations its
source lists, `validate` checks every destination name, and a client warns once about a
destination with no provider. Every change to a spec is now a new version, through the REST
API, `event-spec publish` and the `validate` action as in the admin UI. The source keys
`mode`, `runtime_endpoint` and `client_validation`, which never had an effect, are removed.
This release also fixes `property_priority`, `context_properties` and `destinations` in event
specs, which providers didn't honor, and Kotlin providers, which got no call context.

### Added

- **Generic HTTP provider (Python).** `event-spec-generic-http` sends the same requests as
  the Go provider, bodies byte for byte: per-operation endpoints under a base URL, batches or
  single events, `POST` or `PUT`, custom headers, an API key, OAuth 2.0 tokens and your own
  token source, with secrets read inline, from the environment or from a file. It uses only
  the standard library. `Transport` gains `send()`, which returns the response body too, and
  a `follow_redirects` option.
- **Generic HTTP provider (Swift).** The `EventSpecGenericHTTP` library sends the same
  requests as the Go provider: per-operation endpoints under a base URL, batches or single
  events, `POST` or `PUT`, custom headers, an API key, OAuth 2.0 tokens and your own token
  source. It uses `URLSession` and adds no package dependency. `HTTPResponse` gains the
  response `body`, and `URLSessionTransport` can be told not to follow redirects.
- **Generic HTTP provider (Kotlin).** `io.event-spec:kotlin-provider-generic-http` sends the
  same requests as the Go provider: per-operation endpoints under a base URL, batches or single
  events, `POST` or `PUT`, custom headers, an API key, OAuth 2.0 tokens and your own token
  source. The shared `RateLimitConfig` gains an optional `burstSize`.
- **Generic HTTP provider (TypeScript).** `@dejanradmanovic/event-spec-provider-generic-http`
  sends the same requests as the Go provider: per-operation endpoints under a base URL, batches
  or single events, `POST` or `PUT`, custom headers, an API key, OAuth 2.0 tokens and your own
  token source. It uses `fetch`, so it runs in Node 18+ and in browsers. The shared
  `RateLimitConfig` gains an optional `burstSize`.
- **Generic HTTP provider (Go).** `provider/generic-http` sends analytics calls as JSON to
  endpoints you configure: a base URL, with each operation's endpoint (`/track`, `/identify`,
  …) overridable by a path or an absolute URL. It batches one operation per request, or sends
  one event per request in single-event mode, and supports `POST` or `PUT`, custom headers, an
  API key (sent as the `Authorization` value as is), OAuth 2.0 access tokens (client credentials or refresh token, refreshed before they
  expire and after a 401) and your own token source. Redirects aren't followed. On the registry
  server, `provider: generic-http` destinations work, with nested `endpoints`, `headers` and
  `auth` maps whose `${VAR}` references are resolved, and the destination form sets nested keys
  as dotted keys such as `endpoints.track`.
- **A client warns once about a destination no provider is registered under.** When a
  call's destinations name a provider that isn't registered, the event isn't sent there; now
  the client logs one warning the first time, naming the event and the destination. Each SDK
  logs through a standard default and lets you choose where: Go `WithLogger` (default
  `slog.Default()`), TypeScript `ClientOptions.logger` (default `console`), Kotlin
  `ClientOptions.onWarning` (default `java.util.logging`), Swift `Client(onWarning:)` (default
  standard error) and Python's `event_spec` logger.
- **Generated code registers a source's destinations by name.** For a source that lists
  `destinations`, `event-spec generate` declares each destination's name and a
  `Destinations` type with one provider per destination, which registers each provider under
  its destination's name: the name the event specs and the relay use. In TypeScript, Kotlin,
  Swift and Python a missing or misnamed destination is a compile or type error; in Go,
  `Destinations.ClientOptions()` returns an error naming a missing one. A destination name
  that makes no identifier, or two that make the same one, fail generation.
- **`event-spec validate` checks destination names.** A name in a source's or an event
  spec's `destinations` that matches nothing used to be dropped without a word. Now it's an
  error:
  - a source destination that no destination's `name` matches;
  - an event destination that none of the sources sending the event lists;
  - two destinations with the same `name`.

  A destination file named differently from its `name` is a warning, which `--strict` turns
  into a failure. The registry server applies the same reference checks when a source is
  created or updated, from the API or the admin UI, and when an event spec is published.
- **Named providers.** Register a provider under a destination name of your own, so two
  providers of the same type can be told apart: `WithNamedProvider` / `AddNamedProvider` in
  Go, `namedProviders` and `addNamedProvider` in TypeScript, `namedProviders` in Kotlin,
  `namedProviders:` and `addNamedProvider` in Swift, and `named_providers` and
  `add_named_provider` in Python. A provider registered without one is matched by its type
  name, such as `amplitude`. Each SDK's track options take `destinations` (Go:
  `WithDestinations`) to send one call only to the providers named.

### Changed

- **Generated calls send an event only to destinations its source lists**, as the relay
  does. For a source that lists `destinations`, each generated call goes to the event's
  destinations that the source also lists, and an event with no `destinations` goes to the
  source's. Before, the source's list had no effect in an app, so the same spec could reach
  different providers through the relay. Generation fails on an event none of whose
  destinations the source lists. A source with no `destinations` changes nothing.
- **Every change to a spec is a new version, wherever it's published.** The admin UI
  already required this; the REST API, `event-spec publish` and the `validate` action now
  do too.
  - `POST /v1/events` refuses with `409` a change to a version that is already published,
    and a new version that isn't newer than the latest or whose bump doesn't cover its
    changes. The error suggests a version. Sending a published version again unchanged
    returns `200`, writes nothing and fires no webhook, so publishing every spec again is
    safe. Before, any version could be overwritten.
  - `event-spec publish` publishes oldest version first, whatever order the files are
    given in. `--dry-run` checks each spec the way the server will, marks the ones it would
    refuse `rejected:`, and exits with an error when there are any.
  - The `validate` action reports any change to a published version as an error, including
    a status change or a description. Before, only breaking changes in place were errors.
    An edit that only changes formatting or comments is still allowed.

  To deprecate or delete a version, publish a new version with that status: a minor bump
  for `deprecated`, a major one for `deleted`.

### Removed

- **The source `mode` and `runtime_endpoint` keys.** They never had an effect: every app
  embeds the same runtime. To send an app's events through the registry server, register
  the event-spec provider pointed at the relay. `event-spec validate` now reports both keys
  as unknown, so delete them from any source that sets them. The admin UI no longer shows
  them, and `event-spec admin apps` drops its `MODE` column.
- **The source `client_validation` key.** It never had an effect. To validate events in the
  app before they're sent, add the validation hook to the client, with the generated event
  catalog's schema lookup (in Go, a lookup that reads specs from the registry).
  `event-spec validate` now reports the key as unknown, so delete it from any source that
  sets it. The admin UI no longer shows it.

### Fixed

- **A failed timed flush no longer stops a Kotlin provider's flushing.** When a queue's
  flush interval passed and the flush failed, the exception ended the timer, so queued events
  were sent only by the next full batch, `flush()` or `shutdown()`. The failure is now
  dropped, as the Go queue does; `flush()` and `shutdown()` still report it.
- **A failed background flush no longer ends a Node process (TypeScript).** When a provider's
  queue flushed on its own, because a batch filled or the flush interval passed, a failed
  request became an unhandled promise rejection, which stops Node by default. The failure is
  now dropped, as the Go queue does; `flush()` and `shutdown()` still report it.
- **The registry server's source pull matches event patterns as `generate` does.** It
  ignored `**` on its own and globs such as `ecommerce/checkout_*`, so it could leave events
  out of a source's pull.
- **Kotlin providers now get the call's context.** The Kotlin client sent every message
  with an empty `MessageContext`. It now promotes the context's attributes as the other SDKs
  do: `ip_address` (or `ip`), `user_agent`, `locale` and `timezone` to their fields, `library`,
  `app`, `device`, `os`, `network` and `screen` to theirs, and every other attribute to
  `extra`. The Amplitude provider, for one, now fills in the language, IP and session
  attributes it was missing. `buildMessageContext` is public, as in Python.
- **An event spec's `property_priority` now decides which value providers get** when an
  event property and a context attribute share a name: `event_wins` (the default) keeps the
  event's value, `context_wins` takes the context's, and `merge` merges two objects key by
  key, recursively, the event's values winning. Each SDK resolves the collision before
  calling its providers, so every provider gets the same properties, and the registry
  server's relay does the same for track events. Before, the field had no effect: the
  Amplitude providers always kept the event's value, and other providers did as they liked.
  Each SDK's track options take the priority (Go: `WithPropertyPriority`).
- **An event spec's `context_properties` now decide which context attributes it carries,
  and require them.** Generated calls attach only the listed attributes (the user and
  anonymous IDs are always kept), and the validation hook reports a listed property the
  context doesn't carry, following `hooks.validation.mode`. The registry server's relay
  does both for track events. Before, the list had no effect. An event with no list still
  carries every attribute. Each SDK's track options take `context_properties` (Go:
  `WithContextProperties`), and the generated catalogs' schemas carry the list.
- **An event spec's `destinations` now decide where it's sent.** Generated calls send the
  event only to the providers registered under the listed names, and the registry server's
  relay sends a track event only to those of the source's destinations. Before, every event
  went to every provider. An event with no `destinations` still goes everywhere. A caller's
  own `destinations` option overrides the spec's.
- **`admin audit` showed no entity type, entity ID or user**, and `admin keys list` and
  `admin webhooks list` showed no creator, creation time or key expiry. The server sent
  the audit log, API keys, webhooks and settings with Go's field names (`EntityType`,
  `CreatedBy`) instead of the API's keys (`entity_type`, `created_by`), which the CLI reads.
  `GET /v1/audit`, `/v1/admin/keys`, `/v1/webhooks` and `/v1/admin/config` now return the
  snake_case keys. A client that read the old names must switch to them.
- **The relay docs sent a spec's `name` as `event_name`.** The relay looks specs up by
  their `event_name` (`Product Viewed`), so the examples' `product_viewed` matched no spec
  and was sent without validation or sampling. The relay page and the API reference now
  use `event_name`, and the server logs a warning the first time each source sends a track
  event whose name matches no spec.

## [0.10.0] - 2026-12-24

Brings the CLI, SDKs and registry server in line with their docs. `validate` now reports
keys that nothing reads, and an event's sampling and validation settings move under `hooks`,
where the reference documents them. The TypeScript, Kotlin, Swift and Python hooks apply
those settings through a generated event catalog, and every SDK's validation hook gains a
`warn` mode. Identify, group, page and alias specs generate calls of their own type.
`event-spec generate` with no arguments generates every source. A new `setup` GitHub Action
installs the CLI, and the `generate` action no longer commits by default. This release also
fixes a set of gaps between the docs and the CLI, SDKs and registry server: Kotlin draft
events, per-source audit settings, the relay's destination settings, and draft and
deprecated events in `generate`, `audit` and `docs`.

### Breaking

- **`validate` reports unknown keys.** A key that no field reads, at any depth of an event
  spec, source, destination or the workspace file, is an error with its path and line, such
  as `properties.price.requried: unknown field (line 9)`. These keys were ignored, so a typo
  or a key from outdated docs dropped a setting without a word. Keys under `properties`,
  `version_pinning` and a destination's `config` are names, not fields, and are not checked.
- **An event's sampling moves under `hooks`.** The spec reference documented
  `hooks.sampling` and `hooks.validation`, but the CLI read a top-level `sampling:` block
  and had no validation setting. Event specs now use the documented shape:

  ```yaml
  hooks:
    sampling:
      strategy: user_id_hash
      rate: 0.5
    validation:
      mode: warn    # strict (default) | warn
  ```

  Move a top-level `sampling:` block under `hooks:`. `validate` reports one left at the
  top level and says where it goes. `hooks.validation.mode: warn` makes the validation hook
  log a failing event and send it instead of dropping it, on the registry server's relay and
  in the Go hook. In Go, `EventDef.Sampling` becomes `EventDef.Hooks`, read with
  `SamplingPolicy()` and `ValidationPolicy()`.
- **`validate` fails on a source that pins a version no spec defines.** `generate` left
  such an event out without a word; now `validate` reports
  `pins <event> <version>, which no spec defines` as an error.
- **The `generate` GitHub Action no longer commits by default.** It generates the code and
  fails when a source does not generate, so it works as a check and leaves the files for
  later steps. Set the new `commit` input to `true` for the old behavior: a pull request
  with the generated files, or with `open-pr: false` a commit to the current branch. A new
  `changed` output says whether generating changed any file.
- **Identify, group, page and alias events generate calls of their own type.** Every event
  generated a `track` wrapper, so a `type: identify` spec sent a track event named, for
  example, "User Identified" instead of identifying the user. Now an `identify` wrapper
  takes the user ID and sends the properties as traits, `group` takes the group ID, `page`
  the page name, and `alias` the user ID and the previous ID. Code that called one of these
  wrappers passes the ID first. `validate` rejects properties on an alias event, since an
  alias call carries none.

- **The `audit` GitHub Action's `coverage-min` no longer defaults to 80.** It now defaults
  to empty, so each source's `audit.coverage_min` applies, then the workspace file's. Set
  `coverage-min: 80` to keep the old minimum for every source.

### Added

- **`event-spec generate` with no arguments generates every source**, each with its own
  language, events, version pinning and output path. It prints one line per source and,
  if any fail, still generates the rest and names each one that failed. It also takes
  several source names (`event-spec generate web-app ios-app`). `--lang` with no source
  generates every spec for that language, as before. The `generate` action now runs the
  CLI once instead of once per source, so its `version` input needs this release or later.
- **Generated event catalog.** TypeScript, Kotlin, Swift and Python codegen writes a
  catalog of the source's track events (`catalog.ts`, `EventCatalog.kt`,
  `EventCatalog.swift`, `catalog.py`) with each event's schema, status,
  `hooks.validation.mode` and `hooks.sampling` policy, and a schema and a sampling lookup
  to pass to the validation and sampling hooks.
- **Kotlin `SchemaValidationHook`.** Validates properties against an `EventSchema` (type,
  required, enum, pattern, minimum, maximum), blocks deleted events and reports deprecated
  ones, as the other SDKs' validation hooks do. `ValidationHook`, which takes a validator
  function, is unchanged.
- **`setup` GitHub Action**, `dejanradmanovic/event-spec/setup`: installs the event-spec CLI
  (a given version or the latest) and adds it to `PATH`, so a workflow can run any
  `event-spec` command, such as `diff`, `docs`, `pull` or `publish`. It works on Linux, macOS
  and Windows runners, and keeps the binary in the runner's tool cache. The `validate`,
  `generate` and `audit` actions now install the CLI with the same script, without `sudo`.

- **A `status` option for identify, group, page and alias calls**: `WithStatus` in Go, and
  `status` in the `TrackOptions` of TypeScript, Swift and Python. A draft call is dropped
  unless the client allows draft dispatch, as a draft `track` is. Generated wrappers for
  draft events of these types set it.

### Fixed

- **The TypeScript, Kotlin, Swift and Python hooks ignored an event's `hooks.sampling` and
  `hooks.validation.mode`.** They had no way to read the spec, so sampling and validation
  needed hand-written policies and schemas. They now get both from the generated catalog,
  and each SDK's validation hook has a `warn` mode: the violations are reported (to the
  logger in TypeScript and Python, to an `onWarn` handler in Kotlin and Swift) and the event
  is sent. A deleted event is still dropped.
- **Kotlin sent draft events.** The Kotlin SDK had no draft handling, so a `status: draft`
  event reached every provider. Generated wrappers for draft events now mark the call as
  draft, and the client drops it unless it was created with
  `ClientOptions(allowDraftDispatch = true)`, as in the other SDKs. New in the Kotlin API:
  `EventStatus`, `Event.status`, and `noop` and `status` in `TrackOptions`.
- **The event reference listed `display_name` as required.** It is optional: the catalog,
  the registry UI and generated code use `name` when it is unset, and `validate` has never
  required it.
- **A source's `audit` settings were ignored.** `event-spec audit <source>` read only the
  workspace file's `audit` block, and `validate` rejected a source's as an unknown key.
  A source's `audit.path`, `audit.coverage_min` and `audit.report` now apply: a CLI flag
  wins over them, and they win over the workspace file's. The `audit` action uses each
  source's settings when it audits several sources.
- **The registry server ignored a destination's batching and proxy settings.** Its relay
  read only `api_key` from an Amplitude destination's `config`, so `batch_size`,
  `flush_interval`, `max_queue_size` and `proxy_url` had no effect. They are now applied as
  the destination reference documents, `${VAR}` values included, and `proxy_url` sends
  requests through that reverse proxy. A value of the wrong type is logged with the
  destination and key, and that destination is skipped; before, a destination that failed
  to load was skipped without a word.
- **`generate`, `audit` and `docs` dropped draft and deprecated events.** They used only an
  event's highest active version, so an event that was all drafts, or had just been
  deprecated, got no generated wrapper, no audit coverage and no catalog page. Now an event
  with no active version uses its highest deprecated version, then its highest draft, with
  its draft and deprecation handling. A draft of the next version still doesn't replace the
  active one. A source that pins a deleted version no longer generates it: the event is
  left out, with a warning. The catalog lists each event once, deleted events included
  with their status. Before, `docs` with a specs directory wrote a page per version over
  the same file, and listed every version in the index.
- **Generated Kotlin code did not compile or recursed.** The event files did not import
  `Event` and `TrackOptions`, and each `EventSpec` property called itself, so calling an
  event through `EventSpec` threw `StackOverflowError`. `EventSpec` now holds only the
  client, as the code generation docs show, and each event is an extension function on it.
- **`${VAR}` in an API key was sent as written.** The workspace file's `registry.api_key`
  without `registry.api_key_secret_type`, and a destination's `config.api_key` on the
  registry server, are now read from the environment when written as `${VAR}`, as the docs
  show. Any other value is still the key itself, and `api_key_secret_type: inline` keeps a
  `${VAR}`-shaped value as written.
- **`validate` required a source's `output.path`**, which the source reference documents as
  optional with a default of `./generated`. It is optional again.
- **Spec reference gaps.** The destination reference and the Amplitude page now name the
  provider with `provider:`, as the CLI and the other pages do. The event, source and
  workspace references now document every field the CLI reads, including `owner`,
  `changelog`, `required`, `context_properties`, `provider_overrides`, `destinations` and
  `property_priority`. The `new` page shows the file `new` writes.
- **`validate --strict` failed every plan that keeps deprecated or deleted versions.** A
  deprecated or deleted spec is no longer a warning by itself, so a plan that keeps its old
  versions, as the docs recommend, passes strict validation. A source that pins a deleted
  version now gets a warning, which `--strict` turns into a failure. A source that pins a
  deprecated version, as during a gradual migration, gets a note naming the latest active
  version and never fails.
- **The `validate` action's breaking-change check never ran.** It called `event-spec diff`
  with nothing to compare, so it never found a change. It now compares every spec version
  file a pull request adds, edits or removes with the base branch, and fails on a version
  bump too small for its changes or a breaking edit to a published version. New inputs:
  `fail-on` (`errors`, the default; `breaking`, to fail on any breaking change without the
  `allow-label` label; or `never`), `allow-label`, `base`, `comment` and `token`. It
  comments on the pull request with a report and updates that comment on later pushes.
- **The `validate` and `generate` GitHub Actions failed to load.** Lines of their pull
  request comment and pull request body text started at the first column inside a `run:`
  script, so `action.yml` was not valid YAML and GitHub refused to run either action.
- **The installation page's download commands returned 404.** They now use the release
  files' real names, which include the version.

## [0.9.0] - 2026-12-24

Adds the OpenTelemetry hook to every SDK: a span for each analytics call, a child of the
current span, and a child span per provider with its outcome, with the same names and
attributes in Go, TypeScript, Kotlin, Swift and Python. An event that sampling or validation
drops is recorded as dropped, not as an error, and provider requests can carry the W3C trace
context. Each hook depends on a tracing API only (the OpenTelemetry API, or
swift-distributed-tracing in Swift), never an SDK, and is a separate module, package or
package trait to add only if you want it. Every SDK gains the hook stages it is built on, and
the TypeScript packages now ship their type declarations.

### Added

- **OpenTelemetry hook for Go**, the module `github.com/dejanradmanovic/event-spec/hooks/otel`:
  `otel.New()` records a span for every analytics call, as a child of the active span, and
  a child span per provider with its outcome; a failed provider's span has an error status.
  An event a hook drops, such as by sampling, is recorded as dropped, not as an error. The
  user ID is recorded as `user.id` only with `WithUserID`. `otel.Transport`, set as a
  provider's `WrapTransport`, sends the W3C trace context with the provider's requests. It
  is its own Go module, tagged `hooks/otel/v{version}` with each release, so its
  OpenTelemetry dependencies stay out of applications that don't use it.
- **Go: optional `hooks.ContextHook` and `hooks.CompleteHook` interfaces.** A
  `ContextHook`'s `BeforeContext` (called instead of `Before`) returns the context for the
  rest of the call, so providers and later stages run inside it, and its `ProviderContext`
  sets the context for one provider's call. A `CompleteHook` gets `Complete` once per call,
  after every provider, or as soon as a hook cancels the call, with that error. They let a
  hook run the call inside a tracing span and end it even when the event is dropped. Hooks
  that implement neither are unaffected.
- **Go: `ProviderConfig.WrapTransport`**, to wrap a provider's HTTP transport, for example
  with `otelhttp.NewTransport` to add trace-context headers and client spans to provider
  requests. Each retry attempt goes through it.
- **OpenTelemetry hook for TypeScript**, published as `@dejanradmanovic/event-spec-hooks-otel`:
  `new OtelHook()` records the same spans and attributes as the Go hook: a span per call, a
  child of the active span, and a child span per provider with its outcome. Providers, and
  the `fetch` calls they make, run inside their span, so fetch instrumentation adds the trace
  context to provider requests; `traceContextFetch()`, set as a provider's `fetch`, adds it
  without instrumentation. `@opentelemetry/api` is a peer dependency and the package brings
  in no OpenTelemetry SDK.
- **TypeScript: optional `withCall`, `withProvider` and `complete` hook stages**, the
  counterparts of Go's `ContextHook` and `CompleteHook`. `withCall` runs the rest of a call
  inside the hook, so providers run in, for example, an active span; `withProvider` does the
  same for one provider's call and its stages. `complete` runs once per call, after every
  provider, or as soon as a hook cancels the call, with that error. Hooks that define none of
  them are unaffected.
- **TypeScript: `fetch` in `ProviderConfig`**, to replace the global `fetch` for a provider's
  requests, for example with one that adds trace-context headers. The Amplitude and
  event-spec providers use it, one call per retry attempt.
- **OpenTelemetry hook for Kotlin**, published as `io.event-spec:kotlin-hooks-otel`: `OtelHook()`
  records the same spans and attributes as the Go and TypeScript hooks, carrying the
  OpenTelemetry context across the coroutines a call runs on. Providers make their requests
  with their span current, so the OpenTelemetry Java agent adds the trace context to them;
  `traceContextHeaders()`, set as a provider's `requestHeaders`, adds it without the agent. It
  depends on the OpenTelemetry API only, never an SDK.
- **Kotlin: optional `withCall`, `withProvider` and `complete` hook stages**, the counterparts
  of the Go and TypeScript stages. `withCall` runs the rest of a call inside the hook's block,
  so it can run in the hook's own coroutine context; `withProvider` does the same for one
  provider's call and stages; `complete` runs once per call, also when a `before` cancels it.
  The defaults do nothing, so existing hooks are unchanged.
- **Kotlin: `ProviderConfig.requestHeaders`**, extra headers for every request a provider
  makes, retries included, such as the trace context.
- **OpenTelemetry hook for Swift**, the `EventSpecTracing` library behind the package's
  `DistributedTracing` trait: `TracingHook()` records the same spans and attributes as the
  other SDKs' hooks through swift-distributed-tracing, so it exports to OpenTelemetry through
  swift-otel or to any other tracer. `TraceContextTransport`, set as a provider's transport,
  adds the trace context to the provider's requests. Apps that leave the trait off never
  download swift-distributed-tracing.
- **Swift: `ContextHook` and an optional `complete` hook stage**, the counterparts of the Go,
  TypeScript and Kotlin stages. A `ContextHook`'s `withCall` runs the rest of a call inside
  the hook's `body`, so it can bind task-local values such as `ServiceContext.current`, and
  its `withProvider` does the same for one provider's call and stages. `complete`, on every
  `Hook`, runs once per call, also when a `before` cancels it. Only `ContextHook`s wrap the
  call, so other hooks cost nothing extra.
- **OpenTelemetry hook for Python**, published as `event-spec-otel`: `OtelHook()` records the
  same spans and attributes as the other SDKs' hooks. Providers send their requests with
  their span current, so `opentelemetry-instrumentation-urllib` adds the trace context to
  them; `trace_context_headers()`, set as a provider's `request_headers`, adds it without the
  instrumentation. It depends on `opentelemetry-api` only, never the SDK.
- **Python: optional `call_scope` and `provider_scope` hook stages** (the `ContextHook`
  protocol), the counterparts of the other SDKs' stages. Each returns a context manager:
  the rest of the call runs inside a hook's `call_scope`, so it can make its span current,
  and one provider's call and stages inside its `provider_scope`. A dropped or cancelled
  call leaves the scope with that exception. The client enters them only for hooks that
  define them, so other hooks are unchanged.
- **Python: `ProviderConfig.request_headers`**, extra headers for every request a provider
  makes, retries included, such as the trace context.

### Fixed

- **Hooks now see the identified user on `identify` and `alias`** in Go, TypeScript, Kotlin
  and Python, as they already did in Swift. When no global, transaction or client context
  named a user, `hc.Context.UserID` was empty during these calls, so the logging hook logged
  an empty `user_id`, the OpenTelemetry hook's `user.id` was missing, and user ID hash
  sampling put every such call in the same bucket. The user passed to the call now fills in
  the context's user ID when it is empty; a user ID from the context is kept, and the
  messages providers receive are unchanged.
- **TypeScript: the published packages now ship the type declarations they point to.** The
  provider and hook packages had no `dist/index.d.ts`, and no package had the `dist/index.d.cts`
  that `require` resolves to, so TypeScript users got no types (implicit `any`, or error TS7016
  under `strict`). Each package now has bundled `index.d.ts` and `index.d.cts` files, and the
  provider and hook packages import their types from `@dejanradmanovic/event-spec-api`. CI checks
  every package with publint and Are the Types Wrong, and type-checks a project that installs
  them, with ESM and CommonJS under `bundler` and `node16` resolution.

## [0.8.0] - 2026-12-23

Adds the logging hook to every SDK: a structured log line for each analytics call and each
provider's outcome, with the same field names in Go, TypeScript, Kotlin, Swift and Python.
In Go it is a package of the module; elsewhere it is a separate package to add only if you
want it. Kotlin hooks now run for every operation and get the event envelope, and the Swift
package needs Swift 6.1 (see **Breaking**).

### Breaking

- **The Swift package needs Swift 6.1 (Xcode 16.3) or later**, up from Swift 6.0. Package
  traits need it, and they keep optional integrations such as the logging hook from adding
  dependencies to apps that don't use them. Older toolchains can't resolve the package.
- **Kotlin: `identify`, `group`, `page` and `alias` run the hooks**, as they do in Go and
  TypeScript. Before, only `track` did, so sampling, validation and custom hooks never saw
  those calls. Hooks see them as the events `$identify`, `$group`, `$page` and `$alias`
  (`hc.operation` is the operation), so a `SamplingLookup` or validator that rejects
  unknown event names now also applies to them: return no policy or schema for those names
  to keep the old behaviour.
- **Kotlin: `after`, `error` and `finally` get the final `EventEnvelope` as `hc.message`**,
  as in Go and TypeScript, instead of the `TrackMessage`. A custom hook that casts
  `hc.message` to `TrackMessage` there needs to read the `EventEnvelope` instead.

### Added

- **Logging hook for Go**, `hooks/logging`: `logging.New(logger)` writes a structured
  `log/slog` line for every analytics call and one per provider: delivered or dropped at the
  configured level (`WithLevel`, default Info), failed at error level with the error. Every
  line of a call carries the same `trace_id`, taken from the active trace with
  `WithTraceID` or generated. Only property names are logged unless `WithPropertyValues` is
  set, since properties often carry personal data. It uses only the standard library.
- **Logging hook for TypeScript**, published as `@dejanradmanovic/event-spec-hooks-logging`:
  `new LoggingHook({ logger })` writes the same lines with the same field names as the Go
  hook, to `console` or any logger with `debug`/`info`/`warn`/`error(message, fields)`
  methods. Options: `level`, `propertyValues`, and `traceId` to take the ID from the active
  trace. It has no dependencies.
- **Logging hook for Kotlin**, published as `io.event-spec:kotlin-hooks-logging`:
  `LoggingHook(logger)` writes the same lines and field names as the Go and TypeScript
  hooks through the SLF4J 2 API, with the fields as key-values. Options: `level`,
  `propertyValues`, and `traceId` to take the ID from the active trace. Its only dependency
  is `slf4j-api`.
- **Logging hook for Swift**, the `EventSpecLogging` library:
  `LoggingHook(logger:level:propertyValues:traceId:)` writes the same lines and field names
  through [swift-log](https://github.com/apple/swift-log), with the fields as logger
  metadata. It needs swift-log, so it is behind the new `SwiftLog` package trait: enable it
  with `traits: ["SwiftLog"]` on the event-spec dependency. Apps that leave the trait off
  never download swift-log.
- **Logging hook for Python**, the `event-spec-logging` package (`event_spec_logging`):
  `LoggingHook(logger)` writes the same lines and field names through the standard
  library's `logging`, with the fields passed as `extra`. Options: `level`,
  `property_values`, and `trace_id` to take the ID from the active trace. It depends only
  on `event-spec`.

### Changed

- **Kotlin: a failing provider no longer cancels the others.** `identify`, `group`,
  `page` and `alias` still throw a provider's error, but only after every provider has
  finished. Each provider now gets its own message ID, as in Go.

### Fixed

- **TypeScript: a hook's `before` now sees the envelope returned by the hook before it** as
  `hc.message`, as in Go. Before, it saw the original envelope, so a hook that returned a
  modified copy of `hc.message` silently undid the earlier hooks' changes to the event's
  properties and metadata.
- **Kotlin: `before` hooks get the event.** `hc.message` was null during `before`, so a
  hook could not read or rewrite the properties, and `ValidationHook` validated an empty
  map on every event. It is now the `EventEnvelope`, with the properties copied so a hook
  cannot change the caller's map. An envelope a hook returns is what the next hook sees and
  what providers receive, its context included.

## [0.7.0] - 2026-12-21

Completes the Python SDK. `event-spec generate --lang python` writes typed wrappers, and
two providers are published to PyPI next to the runtime: `event-spec-amplitude` and
`event-spec-provider` (the event-spec server provider). Every SDK now ships a built-in
`NoopProvider`. Nothing in this release is breaking.

### Added

- **`NoopProvider` in the TypeScript, Kotlin, Swift and Python core packages**, matching
  Go's `provider/noop`. It accepts every call and discards it, for development, tests, or
  as the provider when analytics is turned off. Hooks still run, so validation and
  sampling behave as they would with a real provider. Replace a hand-written no-op
  provider with `NoopProvider()` (`new NoopProvider()` in TypeScript).
- **Python code generation**: `event-spec generate --lang python` writes a package with
  one module per event and an `EventSpec` class:
  `EventSpec(client).product_viewed({"product_id": "p1", "category": "clothing"})`.
  Properties are a `TypedDict` (optional ones are `NotRequired` and sent only when set),
  enum properties are `Literal` types, and names that are Python keywords get a trailing
  underscore (`from_`) while the event still sends the spec's name (`from`). Deprecated
  events are marked with `event_spec.deprecated`, which type checkers and editors report
  at the call site, and draft events are not sent unless the client enables draft
  dispatch.
- **Amplitude provider for Python**, published to PyPI as `event-spec-amplitude`
  (`pip install event-spec-amplitude`):
  `AmplitudeProvider(AmplitudeConfig(api_key=...))`. It supports track, identify, group
  and alias, and sends the same request bodies as the Go provider. Calls are queued and
  sent in batches from a background thread, in the order they were made, so they never
  wait on the network. `page` raises `UnsupportedOperationError`, since Amplitude has no
  page concept. The API key can come from an environment variable or a file
  (`secret_type`), and it is never included in `repr()` or error messages. It uses only
  the standard library.
- **event-spec server provider for Python**, published to PyPI as `event-spec-provider`
  (`pip install event-spec-provider`):
  `EventSpecProvider(EventSpecConfig(base_url=..., api_key=..., source=...))`. It forwards
  track, identify, group, page and alias to the event-spec server, which runs validation,
  sampling and delivery, so a Python service needs only the server URL, an API key and a
  source name. Each call is one request that returns once the server has accepted it.
  Property values keep their JSON types, `flush` asks the server to send what it has
  queued, and calls after `shutdown` raise `ProviderShutdownError`. Like the Amplitude
  provider, it uses only the standard library and never includes the API key in `repr()` or
  error messages.
- **Shared HTTP settings in the Python runtime**: `ProviderConfig`, `RetryConfig`,
  `RateLimitConfig`, `ProxyMode`, `SecretType`, `Transport`, `RateLimiter` and
  `resolve_secret`, for providers that send over HTTP: batching, retry with exponential
  backoff, rate limiting, reverse-proxy and custom URLs, timeouts and TLS settings. The
  runtime still has no dependencies.

## [0.6.0] - 2026-12-21

Adds the Python runtime, published to PyPI as `event-spec`. Changes the server API to use
the spec's own key names, so upgrade the CLI and any webhook receivers together with the
server (see **Breaking**). Kotlin artifacts are now also on GitHub Packages, and Maven
Central releases no longer wait for a manual step.

### Breaking

- **The server API uses the spec's own key names for event specs, sources and
  destinations.** JSON now has the same keys as the YAML files (`event_name`,
  `display_name`, `provider_overrides`, `runtime_endpoint`, `version_pinning`, …) instead
  of Go field names (`EventName`, `DisplayName`, …). This changes:
  - the responses of `GET /v1/events` and `GET /v1/events/{namespace}/{name}[/{version}]`,
    and of `GET /v1/admin/sources` and `GET /v1/admin/destinations`, with or without a name;
  - the `event` object in webhook payloads;
  - the bodies `POST /v1/events`, `POST`/`PUT /v1/admin/sources` and
    `POST`/`PUT /v1/admin/destinations` expect.

  Webhook receivers and scripts that read or send these objects need the new keys.
  Upgrade the `event-spec` CLI together with the server. An older CLI publishing to a new
  server gets a `400` naming the unknown key. An older CLI reading from a new server, or a
  new CLI reading from an older one, gets specs with the multi-word fields empty. The CLI's
  offline cache starts empty after the upgrade, because entries written by older versions
  are no longer read.

### Added

- **Python runtime**, `pip install event-spec` (Python 3.11 or later, no dependencies). It
  has the same model as the other SDKs: a `Client` that merges global, transaction, client
  and per-call context, `Provider` and `Hook` protocols, an `EventQueue` for providers to
  batch with, and the built-in `SamplingHook` and `ValidationHook`. The client is
  synchronous and thread-safe, and the transaction context set with
  `event_spec.transaction(...)` is separate per thread and per asyncio task. A sampled-out
  event is dropped quietly instead of raising. Generated Python wrappers and vendor
  providers aren't available yet; until then, call `client.track(Event(...))` directly.
- **`POST /v1/events`, and the source and destination endpoints, accept YAML** with
  `Content-Type: application/yaml`, so a spec file can be published as it is:
  `curl --data-binary @specs/ecommerce/product_viewed/1-0-0.yaml`.
- **The Kotlin artifacts are published to GitHub Packages**
  (`https://maven.pkg.github.com/dejanradmanovic/event-spec`), as well as to Maven
  Central: `io.event-spec:kotlin-api`, `kotlin-provider-amplitude` and
  `kotlin-provider-event-spec`. The installation docs now use the correct artifact IDs
  and explain how to authenticate.

### Fixed

- **Kotlin releases are published on Maven Central without a manual step.** Earlier
  releases uploaded the artifacts but never completed the publication, so no version could
  be installed from Maven Central. Releases now publish there automatically.
- **The Kotlin event-spec provider keeps value types.** It sent every property, trait and
  `MessageContext.extra` value as a string (`3` as `"3"`, `null` as `""`, a map as
  `"{a=1}"`), so the server rejected any event whose schema expects a number, boolean,
  object or array. Values now keep their JSON types, and the request bodies match the Go
  provider's. A `NaN` or infinite number throws `UnencodableValueException`, naming the
  key, before anything is sent. The Amplitude provider now throws the same exception
  instead of kotlinx's `JsonEncodingException`.
- **`POST /v1/events` no longer stores specs with fields missing.** Keys it didn't
  recognize, such as the documented `event_name`, were silently dropped and the request
  still returned `201`. The stored spec had an empty `event_name`, so it never matched an
  event and was never enforced. Unknown keys are now a `400` that names the key, and the
  spec gets the same checks as `event-spec validate`: a spec without `event_name`, or with
  a malformed version, is rejected. Sources and destinations had the same problem with
  `runtime_endpoint`, `version_pinning`, `client_validation` and other multi-word keys, and
  now reject unknown keys too.
- **Event specs published while the server runs are enforced right away.** Before, a spec
  published through `POST /v1/events` or the admin UI was not seen by validation or sampling
  until the server restarted. A new event was accepted without validation, a new version
  was checked against the old one, and a `deleted` or `deprecated` status had no effect.
  The next relayed event now uses the new definition.

## [0.5.2] - 2026-12-20

Adds the Swift event-spec server provider. This is the first release with a `v`-tag that
Go modules and Swift Package Manager can resolve since 0.5.0: the 0.5.1 run tagged
`vv0.5.1` by mistake, and that tag has been removed. The 0.5.1 npm packages and Maven
artifacts are unaffected; for Go and Swift, use `0.5.2`.

### Added

- **Swift event-spec server provider**, as the separate `EventSpecServerProvider` product.
  `EventSpecProvider` sends track, identify, group, page and alias to an event-spec
  ingestion server's `/v1/*` endpoints with a bearer token, so an app holds only an
  event-spec key and vendor keys stay on your server. Property values keep their JSON
  types, so the server validates them against your schemas. Retries, rate limiting and the
  proxy settings come from the same `ProviderConfig` as the Amplitude provider.
- **Swift documentation.** A Swift SDK page, and Swift examples on every page that has
  Kotlin ones: quickstart, installation, context, hooks, providers, Amplitude, event-spec
  server, custom and noop providers, sampling, validation and code generation.

## [0.5.1] - 2026-12-20

First release with the Swift SDK. The npm packages and Maven artifacts are published at
`0.5.1`. The `v0.5.0` tag and GitHub Release were made by hand on the same commit and have
no packages or binaries behind them, so use `0.5.1`.

### Breaking

- **`event-spec pull` no longer passes `GIT_*` environment variables through to git.**
  Every variable whose name starts with `GIT_` is removed from the environment before git
  starts, so an inherited `GIT_DIR` can no longer retarget your checkout, and
  `GIT_SSH_COMMAND` (or the older `GIT_SSH`), `GIT_ASKPASS`, `GIT_PROXY_COMMAND`,
  `GIT_EXTERNAL_DIFF`, `GIT_EXEC_PATH` and `GIT_CONFIG_COUNT` with `GIT_CONFIG_KEY_n` /
  `GIT_CONFIG_VALUE_n` can no longer decide which program git executes. If you
  authenticate or configure git through one of those variables today, move the setting
  into your git config:

  | Instead of | Use |
  |---|---|
  | `GIT_SSH_COMMAND="ssh -i ~/.ssh/deploy_key"`, or the older `GIT_SSH` | `git config --global core.sshCommand "ssh -i ~/.ssh/deploy_key"` |
  | `GIT_ASKPASS=/path/to/askpass` | `git config --global core.askPass /path/to/askpass` |
  | `GIT_PROXY_COMMAND=/path/to/proxy` | `git config --global core.gitProxy /path/to/proxy` — applies to `git://` remotes only; an HTTPS remote needs `git config --global http.proxy http://host:port` instead |
  | `GIT_EXTERNAL_DIFF=/path/to/diff` | `git config --global diff.external /path/to/diff` — never affects a pull, which only runs `clone`, `fetch` and `checkout` |
  | `GIT_CONFIG_COUNT=1` with `GIT_CONFIG_KEY_0=<key>` / `GIT_CONFIG_VALUE_0=<value>` | `git config --global <key> <value>` |

  `GIT_EXEC_PATH` has no git config equivalent: git accepts it only as the `--exec-path`
  option, which `event-spec` never passes. To run a non-default git, put it first on
  `PATH`.

  **If the value is a credential, do not persist it.** The usual reason to reach for
  `GIT_CONFIG_KEY_n` in CI is `http.extraHeader=Authorization: Bearer <token>` or
  `url.https://<token>@host/.insteadOf`, and `git config --global` writes that token in
  plaintext to `~/.gitconfig` — created mode 0644, echoed by `git config --list`, and
  routinely swept up by dotfile backups, image layers and CI caches — plus a copy in your
  shell history. That is worse than the environment variable it replaces. Put secrets in a
  `credential.helper`, or in a `.git/config` you do not commit, and keep `--global` for
  settings that are not themselves credentials.

  Two values are now set for you instead of inherited: `GIT_TERMINAL_PROMPT=0`, so a pull
  fails fast rather than blocking on a credential prompt, and
  `GIT_ALLOW_PROTOCOL=file:git:http:https:ssh`, so a registry `remote:` cannot select a
  command-executing transport such as `ext::`. When a pull fails and one of the dropped
  variables was set, the error names it, so a dropped `GIT_SSH_COMMAND` does not look like
  a broken key. Your git **config** is untouched: `url.*.insteadOf`, `core.sshCommand` and
  `credential.helper` in `~/.gitconfig` or the repository's `.git/config` all still apply.

  Details: [git registry docs](https://event-spec.io/docs/registry/git),
  [issue #184](https://github.com/dejanradmanovic/event-spec/issues/184),
  [PR #197](https://github.com/dejanradmanovic/event-spec/pull/197).

### Added

- **Swift SDK.** Add this repository as a Swift package and depend on the
  `EventSpecAnalytics` product: `Client`, `Provider` and `Hook`, the four-level context
  merge, a batching `EventQueue`, and the built-in sampling and validation hooks. Supports
  iOS 13, macOS 10.15, tvOS 13 and watchOS 6 and later, and Linux; builds in Swift 6
  language mode. `Package.swift` is at the repository root, so SwiftPM resolves the package
  straight from the repository URL and a version tag.
  ([issue #172](https://github.com/dejanradmanovic/event-spec/issues/172),
  [PR #266](https://github.com/dejanradmanovic/event-spec/pull/266))
- **Swift Amplitude provider**, as the separate `EventSpecAmplitude` product. Track events
  are batched; identify, group and alias are sent immediately; page is reported as
  unsupported. Retries, proxy rewriting and rate limiting work as in the Go provider, and the
  request bodies match it field for field.
  ([issue #174](https://github.com/dejanradmanovic/event-spec/issues/174),
  [PR #268](https://github.com/dejanradmanovic/event-spec/pull/268))
- **`event-spec generate --lang swift`**, which generates typed Swift tracking functions
  for the SDK above.
  ([issue #173](https://github.com/dejanradmanovic/event-spec/issues/173),
  [PR #180](https://github.com/dejanradmanovic/event-spec/pull/180))
- `CHANGELOG.md` itself, plus a release workflow that puts the released version's section
  at the top of the GitHub Release body.
  ([issue #205](https://github.com/dejanradmanovic/event-spec/issues/205))

### Fixed

- **`event-spec pull` kept the cache frozen when `registry.ref` named a branch.** A
  `registry.ref` holding a branch name was checked out as a local branch, and the local
  branch a shallow clone creates is never advanced by a fetch: every later pull printed
  `✓ Indexed N event(s).` and indexed the same commit as the first one, forever. On a
  fresh cache the opposite half of the bug applied — the clone followed
  `registry.branch` and ignored `registry.ref` entirely, so a pin to a commit or tag was
  silently not honoured.

  `registry.ref` is now resolved against the remote — `refs/tags/<ref>`, then
  `refs/remotes/origin/<ref>`, then `<ref>` as a commit SHA — and checked out detached,
  so a branch-named ref follows the remote branch while a commit or tag still pins. The
  tag is tried first, which is git's own precedence for a bare name. All three forms are
  looked up and they all have to agree: if any two resolve to different commits the pull
  fails and names every SHA it found, so nobody who can push a branch can take over a
  tag pin or a commit pin — git allows a branch named with a full 40-hex SHA, and such a
  branch used to win over the commit itself. Two of one name at the *same* commit still
  resolve normally, and annotated tags are compared by the commit they point at. The
  cache is never left on a local branch. Nothing to change in your config: a `ref`
  naming a branch now does what it looked like it did. `registry.branch` remains the
  plainer way to say "follow a branch".

  Four consequences worth knowing. Setting `registry.ref` makes the first clone a full
  one, because a `--depth 1` clone holds neither an older commit nor any tag — a slower
  first pull on a large tracking-plan repo, and that repo's whole history on disk in the
  cache. A pinned pull also fetches the one tag its `registry.ref` names, so the tag a
  pin names is as fresh as the branches beside it; an upstream tag that moved cannot
  retarget a cache that already has it, and no other tag is fetched, so a ref-less cache
  stays shallow and a tag moving on the remote cannot affect a pull that does not name
  it. A `registry.ref` that resolves to two different commits is refused with every SHA
  named rather than resolved to one of them, which means **anyone who can push a ref to
  the tracking plan can stop your pulls**: a tag named `main` is enough to block every
  consumer whose `registry.ref` is `main`, where the same value under `registry.branch`
  cannot be blocked at all, so prefer `registry.branch` when you mean to follow a
  branch. Recovering from a refusal takes `event-spec pull --force` as well as removing
  the extra ref upstream, because a pull prunes neither branches nor tags. And when a
  ref cannot be found at all, the error asks the remote before recommending anything: it
  says `event-spec pull --force` only when the remote really does have that ref and the
  cache does not, and otherwise says the remote has no such tag or branch and prints the
  `git ls-remote` command that lists what it does have — re-cloning never fixes a typo.
  A `registry.ref` or `registry.branch` that is not a name the remote could have —
  `HEAD`, `main~2`, `v1.4.0^{}`, `refs/heads/main`, anything starting with `-` — is
  refused before anything is cloned.

  Details: [git registry docs](https://event-spec.io/docs/registry/git),
  [issue #211](https://github.com/dejanradmanovic/event-spec/issues/211).

## Earlier releases

Entries in this file start after `v0.4.2`. The releases up to and including `v0.4.2`
(`v0.1.1`, `v0.2.0`, `v0.4.0`, `v0.4.1`, `v0.4.2`) were published with auto-generated
notes — a flat list of merged pull request titles — and are deliberately **not**
backfilled: splitting those titles into Added/Changed/Breaking sections after the fact
would read as recorded history while being reconstruction. For anything released before
this file existed, read the published notes on
[the releases page](https://github.com/dejanradmanovic/event-spec/releases).
