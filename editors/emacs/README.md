# event-spec.el

[event-spec](https://github.com/dejanradmanovic/event-spec) for Emacs 29 or later: runs its language server, `event-spec lsp`, with eglot or lsp-mode, for an Event Spec workspace's YAML files. Diagnostics, completion and hover; `event-spec-find-event`, `-source` and `-destination` with `completing-read`; and `event-spec-dispatch`, a menu that makes new events, sources, destinations and versions, and validates, generates, pulls and publishes.

## Install

```elisp
(use-package event-spec
  :vc (:url "https://github.com/dejanradmanovic/event-spec" :lisp-dir "editors/emacs" :rev :newest)
  :config (event-spec-eglot-setup))   ; or (event-spec-lsp-setup)
```

It needs the [event-spec CLI](https://event-spec.io/docs/getting-started/installation), the same version or later, on your `PATH`, or `event-spec-executable` set to it. See the [Emacs docs](https://event-spec.io/docs/editors/emacs) for the commands and settings.

## Develop

```sh
emacs -Q --batch --eval '(setq byte-compile-error-on-warn t)' -f batch-byte-compile event-spec.el
EVENT_SPEC=/path/to/event-spec emacs -Q --batch -L . -l test/event-spec-test.el -f ert-run-tests-batch-and-exit
```

With `EVENT_SPEC` set, the tests run the language server through eglot, and through lsp-mode when it is installed.

## License

AGPL-3.0.
