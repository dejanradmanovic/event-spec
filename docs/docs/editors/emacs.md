---
sidebar_position: 8
---

# Emacs

The `event-spec` package for Emacs 29 or later runs the event-spec [language server](../cli/lsp.md) for an Event Spec workspace's YAML files, with eglot or lsp-mode. It adds commands that list the workspace's events, sources and destinations with `completing-read`, so Vertico, Ivy or Helm show them, and `event-spec-dispatch`, a menu that makes new ones and validates, generates, pulls and publishes.

## Install

Until the package is on MELPA, install it from the event-spec repository. With `use-package`, in Emacs 30 or later:

```elisp
(use-package event-spec
  :vc (:url "https://github.com/dejanradmanovic/event-spec" :lisp-dir "editors/emacs" :rev :newest)
  :config (event-spec-eglot-setup))
```

In Emacs 29, run `M-x package-vc-install` once, or put this in your init file:

```elisp
(unless (package-installed-p 'event-spec)
  (package-vc-install '(event-spec :url "https://github.com/dejanradmanovic/event-spec"
                                   :lisp-dir "editors/emacs")))
(event-spec-eglot-setup)
```

With lsp-mode, call `(event-spec-lsp-setup)` instead of `(event-spec-eglot-setup)`.

The package runs `event-spec lsp`, so [install the CLI](../getting-started/installation.md) too, the same version or later. It must be on your `PATH`, or set its path:

```elisp
(setq event-spec-executable "/path/to/event-spec")
```

## The workspace

The package works in a workspace: the nearest folder, from a file's up, with an `event-spec.yaml`, so in a monorepo too. The server works on that folder. Without a workspace, `event-spec-new-workspace` makes one.

## Checks, completion and hover

Event specs, sources, destinations and `event-spec.yaml` get what [`event-spec validate`](../cli/validate.md) reports as diagnostics, in Flymake or lsp-mode's diagnostics, as you type. Keys and values complete, and hover, in ElDoc, shows their descriptions, from the [JSON Schemas](./index.md#schemas). Where a file names what the workspace has, such as a source's events, version pins and destinations, completion offers the workspace's. Other YAML files get nothing from the server.

With eglot, start the server with `M-x eglot` in a YAML file of the workspace, or with `eglot-ensure` in `yaml-mode-hook` or `yaml-ts-mode-hook`. Eglot runs one server for a buffer: in a workspace's YAML files it's event-spec's, and elsewhere the YAML modes keep the server eglot had for them, such as yaml-language-server. With lsp-mode, `M-x lsp` starts it alongside a YAML language server.

`xref-find-apropos` with eglot, or `lsp-ivy-workspace-symbol` and the like with lsp-mode, lists the workspace's events, sources and destinations too.

## Commands

`M-x event-spec-dispatch` opens a menu of the commands; bind it to a key to reach them quickly:

```elisp
(keymap-global-set "C-c e" #'event-spec-dispatch)
```

| Command | What it does |
|---|---|
| `event-spec-find-event` | Pick an event, then one of its versions, newest first, to open |
| `event-spec-find-source`, `event-spec-find-destination` | Pick one and open its file |
| `event-spec-new-workspace` | Make `event-spec.yaml`: asks for the folder, a name, and where the specs are kept, in the repository, a git registry or a server registry |
| `event-spec-new-event` | Asks for `namespace/name`, makes the event as a `draft`, and opens it |
| `event-spec-new-source`, `event-spec-new-destination` | Ask for a name, and a language or a provider, and open the new file |
| `event-spec-new-version` | In an event spec: asks for a minor, major or patch bump, and opens the next version, a `draft` |
| `event-spec-validate` | Check the workspace |
| `event-spec-generate` | Generate code for every source |
| `event-spec-pull` | Fetch a git registry |
| `event-spec-publish` | Publish the event spec in the current buffer to a server registry |

Every change to an event is a new version: to deprecate or delete one, make its next version and set its `status`.

`event-spec-find-event` lists the events from whichever [registry](../concepts/registry.md) the workspace uses, with their latest version, status and event name, and *unused* for one no source calls, from the scan [`audit`](../cli/audit.md) runs. A version without a file in the workspace, such as an event in a git registry's cache or on a server, opens in a read-only buffer.

## Settings

| Variable | What it does |
|---|---|
| `event-spec-executable` | The event-spec CLI. Default: `event-spec`, on your `PATH` |
| `event-spec-modes` | The major modes of the YAML files the server is for. Default: `yaml-mode` and `yaml-ts-mode` |
