"""Event Spec for Sublime Text: the event-spec language server, on the LSP package."""

from __future__ import annotations

import os
import subprocess
from typing import Any, Callable

import sublime
import sublime_plugin
from LSP.plugin import (
    Error,
    IsApplicableContext,
    LspPlugin,
    LspWindowCommand,
    OnPreStartContext,
    PluginStartError,
    Request,
    Session,
    filename_to_uri,
    notification_handler,
    parse_uri,
)

from . import model

SETTINGS = "LSP-event-spec.sublime-settings"


class EventSpecPlugin(LspPlugin):
    """Runs event-spec lsp for the YAML files of an Event Spec workspace."""

    @classmethod
    def is_applicable_async(cls, context: IsApplicableContext) -> bool:
        if not super().is_applicable_async(context):
            return False
        return model.workspace_root(context.view.file_name()) is not None

    @classmethod
    def on_pre_start_async(cls, context: OnPreStartContext) -> None:
        # The workspace is the nearest event-spec.yaml from the file up, which in a monorepo
        # isn't the window's first folder.
        root = model.workspace_root(context.view.file_name())
        if root is None:
            raise PluginStartError("no event-spec.yaml in this file's folder or above")
        context.configuration.initialization_options.set("root", filename_to_uri(root))
        context.working_directory = root

    @notification_handler("event-spec/catalogChanged")
    def on_catalog_changed(self, params: Any) -> None:
        # The quick panels read the catalog each time they open.
        pass


def plugin_loaded() -> None:
    EventSpecPlugin.register()


def plugin_unloaded() -> None:
    EventSpecPlugin.unregister()


# --- Talking to the server ---------------------------------------------------------------


def _ui(fn: Callable[..., None], *args: Any) -> None:
    sublime.set_timeout(lambda: fn(*args))


def _error(window: sublime.Window, what: str, err: Any) -> None:
    message = err.get("message", str(err)) if isinstance(err, dict) else str(err)
    _ui(window.status_message, f"Event Spec: {what} failed: {message}")


def _request(
    window: sublime.Window, session: Session, method: str, params: Any, on_result: Callable[[Any], None]
) -> None:
    session.send_request(
        Request(method, params),
        lambda result: _ui(on_result, result),
        lambda err: _error(window, method, err),
    )


def _execute(
    window: sublime.Window,
    session: Session,
    command: str,
    arguments: list[Any],
    on_result: Callable[[Any], None] | None = None,
) -> None:
    """Runs a server command. A command that writes a file returns its path, which opens."""

    def done(result: Any) -> None:
        if isinstance(result, Error):
            _error(window, command, result)
            return
        if on_result:
            _ui(on_result, result)
        elif isinstance(result, dict) and result.get("path"):
            _ui(window.open_file, result["path"])

    session.execute_command({"command": command, "arguments": arguments}).then(done)


def _open(window: sublime.Window, session: Session, uri: str) -> None:
    """Opens a file, or a registry item without one in a read-only view."""
    scheme, path = parse_uri(uri)
    if scheme == "file":
        window.open_file(path)
        return

    def show(result: Any) -> None:
        view = window.new_file()
        view.set_name(uri.rsplit("/", 1)[-1] + " (read-only)")
        view.set_scratch(True)
        view.assign_syntax("scope:source.yaml")
        view.run_command("append", {"characters": (result or {}).get("text", "")})
        view.set_read_only(True)

    _request(window, session, "event-spec/document", {"uri": uri}, show)


def _commands(session: Session | None) -> list[str]:
    if not session:
        return []
    return session.get_capability("executeCommandProvider.commands") or []


def _choices(window: sublime.Window, session: Session, on_result: Callable[[dict[str, Any]], None]) -> None:
    _request(window, session, "event-spec/choices", None, lambda result: on_result(result or {}))


def _pick(window: sublime.Window, items: list[Any], on_pick: Callable[[int], None], placeholder: str = "") -> None:
    window.show_quick_panel(items, lambda i: on_pick(i) if i >= 0 else None, placeholder=placeholder)


def _ask(window: sublime.Window, caption: str, initial: str, on_done: Callable[[str], None]) -> None:
    def done(value: str) -> None:
        value = value.strip()
        if value:
            on_done(value)

    window.show_input_panel(caption, initial, done, None, None)


class EventSpecWindowCommand(LspWindowCommand):
    """A command of the event-spec session. The side bar passes paths, which most ignore."""

    command_name = ""

    def is_enabled(self, paths: list[str] | None = None) -> bool:
        session = self.session()
        return session is not None and (not self.command_name or self.command_name in _commands(session))

    def _session(self) -> Session | None:
        session = self.session()
        if session is None:
            self.window.status_message("Event Spec: open a file of an Event Spec workspace first")
        return session


# --- Catalog ------------------------------------------------------------------------------


class EventSpecGoToEventCommand(EventSpecWindowCommand):
    def run(self, paths: list[str] | None = None) -> None:
        session = self._session()
        if session:
            _request(self.window, session, "event-spec/catalog", None, lambda c: self._events(session, c or {}))

    def _events(self, session: Session, catalog: dict[str, Any]) -> None:
        events = catalog.get("events") or []
        if not events:
            self.window.status_message("Event Spec: the workspace has no events")
            return
        items = [sublime.QuickPanelItem(*model.event_item(ev)) for ev in events]
        placeholder = "Events: " + model.registry_label(catalog.get("registry") or {})
        _pick(self.window, items, lambda i: self._versions(session, events[i]), placeholder)

    def _versions(self, session: Session, event: dict[str, Any]) -> None:
        versions = model.version_items(event)
        if len(versions) == 1:
            _open(self.window, session, versions[0]["uri"])
            return
        items = [sublime.QuickPanelItem(v["version"], "", model.version_annotation(v)) for v in versions]
        _pick(self.window, items, lambda i: _open(self.window, session, versions[i]["uri"]), model.event_id(event))


class _GoToNamed(EventSpecWindowCommand):
    key = ""
    detail = ""

    def run(self, paths: list[str] | None = None) -> None:
        session = self._session()
        if session:
            _request(self.window, session, "event-spec/catalog", None, lambda c: self._show(session, c or {}))

    def _show(self, session: Session, catalog: dict[str, Any]) -> None:
        entries = catalog.get(self.key) or []
        if not entries:
            self.window.status_message("Event Spec: the workspace has no " + self.key)
            return
        items = [sublime.QuickPanelItem(e["name"], "", e.get(self.detail, "")) for e in entries]
        _pick(self.window, items, lambda i: _open(self.window, session, entries[i]["uri"]), self.key.capitalize())


class EventSpecGoToSourceCommand(_GoToNamed):
    key, detail = "sources", "language"


class EventSpecGoToDestinationCommand(_GoToNamed):
    key, detail = "destinations", "provider"


# --- New ----------------------------------------------------------------------------------


class EventSpecNewEventCommand(EventSpecWindowCommand):
    command_name = "event-spec.new.event"

    def run(self, paths: list[str] | None = None) -> None:
        session = self._session()
        if session:
            _ask(self.window, "New event (namespace/name):", "", lambda v: self._make(session, v))

    def _make(self, session: Session, value: str) -> None:
        if not model.valid_event_name(value):
            self.window.status_message("Event Spec: name the event as namespace/name")
            return
        _execute(self.window, session, self.command_name, [{"event": value}])


class _NewNamed(EventSpecWindowCommand):
    kind = ""
    choice = ""  # the event-spec/choices list to pick from
    key = ""  # the argument the choice is

    def run(self, paths: list[str] | None = None) -> None:
        session = self._session()
        if session:
            _ask(self.window, f"New {self.kind} name:", "", lambda name: self._choose(session, name))

    def _choose(self, session: Session, name: str) -> None:
        def show(choices: dict[str, Any]) -> None:
            values = choices.get(self.choice) or []
            _pick(
                self.window,
                values,
                lambda i: _execute(self.window, session, self.command_name, [{"name": name, self.key: values[i]}]),
                f"{self.key.capitalize()} for {name}",
            )

        _choices(self.window, session, show)


class EventSpecNewSourceCommand(_NewNamed):
    command_name = "event-spec.new.source"
    kind, choice, key = "source", "languages", "language"


class EventSpecNewDestinationCommand(_NewNamed):
    command_name = "event-spec.new.destination"
    kind, choice, key = "destination", "providers", "provider"


class EventSpecNewVersionCommand(EventSpecWindowCommand):
    """The next version of the event spec in the active view."""

    command_name = "event-spec.new.version"
    bumps = [
        ("minor", "A change that breaks no caller"),
        ("major", "A breaking change"),
        ("patch", "A change only to descriptions or metadata"),
    ]

    def is_enabled(self, paths: list[str] | None = None) -> bool:
        return super().is_enabled() and self._file() is not None

    def is_visible(self, paths: list[str] | None = None) -> bool:
        return self.is_enabled()

    def _file(self) -> str | None:
        view = self.window.active_view()
        name = view.file_name() if view else None
        if name and view and view.find(r"^\$schema:.*/schemas/event/", 0).a != -1:
            return name
        return None

    def run(self, paths: list[str] | None = None) -> None:
        session, file = self._session(), self._file()
        if not session or not file:
            return
        items = [sublime.QuickPanelItem(bump, details) for bump, details in self.bumps]
        _pick(
            self.window,
            items,
            lambda i: _execute(
                self.window, session, self.command_name, [{"file": filename_to_uri(file), "bump": self.bumps[i][0]}]
            ),
            "New version of " + os.path.basename(os.path.dirname(file)),
        )


class EventSpecNewWorkspaceCommand(sublime_plugin.WindowCommand):
    """Makes event-spec.yaml with the CLI, since there is no workspace for the server yet."""

    registries = [
        ("local", "Specs in this repository"),
        ("git", "Specs in a git repository of their own"),
        ("server", "Specs on a registry server"),
    ]

    def _folder(self, paths: list[str] | None) -> str | None:
        for path in paths or []:
            return path if os.path.isdir(path) else os.path.dirname(path)
        folders = self.window.folders()
        return folders[0] if folders else None

    def is_enabled(self, paths: list[str] | None = None) -> bool:
        return self._folder(paths) is not None

    def run(self, paths: list[str] | None = None) -> None:
        folder = self._folder(paths)
        if not folder:
            return
        if os.path.isfile(os.path.join(folder, model.MARKER)):
            self.window.open_file(os.path.join(folder, model.MARKER))
            return
        _ask(self.window, "Workspace name:", os.path.basename(folder), lambda name: self._registry(folder, name))

    def _registry(self, folder: str, name: str) -> None:
        items = [sublime.QuickPanelItem(mode, details) for mode, details in self.registries]

        def picked(i: int) -> None:
            mode = self.registries[i][0]
            if mode == "local":
                self._init(folder, model.init_args(name, mode))
                return
            caption = "Git remote:" if mode == "git" else "Registry server URL:"
            _ask(self.window, caption, "", lambda location: self._init(folder, model.init_args(name, mode, location)))

        _pick(self.window, items, picked, "Where are the specs kept?")

    def _init(self, folder: str, args: list[str]) -> None:
        command = sublime.load_settings(SETTINGS).get("command") or ["event-spec", "lsp"]
        executable = command[0]

        def run() -> None:
            flags = getattr(subprocess, "CREATE_NO_WINDOW", 0)
            try:
                done = subprocess.run(
                    [executable] + args, cwd=folder, capture_output=True, text=True, creationflags=flags
                )
            except OSError as err:
                _ui(sublime.error_message, f"Event Spec: can't run {executable}: {err}")
                return
            if done.returncode != 0:
                _ui(sublime.error_message, "Event Spec: event-spec init failed:\n" + (done.stderr or done.stdout))
                return
            _ui(self.window.open_file, os.path.join(folder, model.MARKER))

        sublime.set_timeout_async(run)


# --- Registry and workspace commands --------------------------------------------------------


class _Run(EventSpecWindowCommand):
    def run(self, paths: list[str] | None = None) -> None:
        session = self._session()
        if session:
            _execute(self.window, session, self.command_name, self.arguments(), lambda _: None)

    def arguments(self) -> list[Any]:
        return []


class EventSpecValidateCommand(_Run):
    command_name = "event-spec.validate"


class EventSpecGenerateCommand(_Run):
    command_name = "event-spec.generate"


class EventSpecPullCommand(_Run):
    command_name = "event-spec.pull"


class EventSpecPublishCommand(_Run):
    """Publishes the event spec in the active view to a server registry."""

    command_name = "event-spec.publish"

    def is_enabled(self, paths: list[str] | None = None) -> bool:
        view = self.window.active_view()
        return super().is_enabled() and bool(view and view.file_name())

    def arguments(self) -> list[Any]:
        view = self.window.active_view()
        name = view.file_name() if view else None
        return [filename_to_uri(name)] if name else []
