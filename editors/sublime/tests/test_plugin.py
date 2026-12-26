"""Tests of plugin.py against stand-ins for Sublime Text's and LSP's API, which only exist in
Sublime Text: what each command asks, the requests it sends and the files it opens."""

import importlib
import os
import sys
import tempfile
import types
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
PACKAGE_DIR = os.path.dirname(HERE)


# --- Stand-ins ------------------------------------------------------------------------------


def _stub_modules():
    sublime = types.ModuleType("sublime")
    sublime.set_timeout = lambda fn, delay=0: fn()
    sublime.set_timeout_async = lambda fn, delay=0: fn()
    sublime.errors = []
    sublime.error_message = sublime.errors.append
    sublime.settings = {}
    sublime.load_settings = lambda name: sublime.settings

    class QuickPanelItem:
        def __init__(self, trigger, details="", annotation=""):
            self.trigger, self.details, self.annotation = trigger, details, annotation

    sublime.QuickPanelItem = QuickPanelItem

    sublime_plugin = types.ModuleType("sublime_plugin")

    class WindowCommand:
        def __init__(self, window):
            self.window = window

    sublime_plugin.WindowCommand = WindowCommand

    lsp = types.ModuleType("LSP")
    api = types.ModuleType("LSP.plugin")

    class LspPlugin:
        @classmethod
        def is_applicable_async(cls, context):
            return True

        @classmethod
        def register(cls):
            pass

        @classmethod
        def unregister(cls):
            pass

    class LspWindowCommand(WindowCommand):
        def session(self):
            return self.window.session

    class Request:
        def __init__(self, method, params=None):
            self.method, self.params = method, params

    class Error(Exception):
        pass

    class PluginStartError(Exception):
        pass

    def parse_uri(uri):
        scheme, _, rest = uri.partition(":")
        return scheme, rest[2:] if rest.startswith("//") else rest

    api.LspPlugin = LspPlugin
    api.LspWindowCommand = LspWindowCommand
    api.Request = Request
    api.Error = Error
    api.PluginStartError = PluginStartError
    api.IsApplicableContext = api.OnPreStartContext = api.Session = object
    api.notification_handler = lambda method: lambda fn: fn
    api.filename_to_uri = lambda path: "file://" + path
    api.parse_uri = parse_uri
    lsp.plugin = api
    sys.modules.update({"sublime": sublime, "sublime_plugin": sublime_plugin, "LSP": lsp, "LSP.plugin": api})
    return sublime, api


sublime, api = _stub_modules()
package = types.ModuleType("lsp_event_spec")
package.__path__ = [PACKAGE_DIR]
sys.modules["lsp_event_spec"] = package
plugin = importlib.import_module("lsp_event_spec.plugin")


class Promise:
    def __init__(self, value):
        self.value = value

    def then(self, fn):
        fn(self.value)


class Session:
    def __init__(self, responses=None, results=None, commands=None):
        self.responses = responses or {}
        self.results = results or {}
        self.commands = commands if commands is not None else []
        self.requests, self.executed = [], []

    def send_request(self, request, on_result, on_error):
        self.requests.append((request.method, request.params))
        on_result(self.responses.get(request.method))

    def execute_command(self, params):
        self.executed.append((params["command"], params["arguments"]))
        return Promise(self.results.get(params["command"]))

    def get_capability(self, path):
        return self.commands if path == "executeCommandProvider.commands" else None


class Region:
    def __init__(self, a):
        self.a = a


class View:
    def __init__(self, file_name=None, text=""):
        self._file, self.text, self.name, self.read_only, self.syntax = file_name, text, "", False, None

    def file_name(self):
        return self._file

    def find(self, pattern, start):
        import re

        return Region(0 if re.search(pattern, self.text, re.M) else -1)

    def set_name(self, name):
        self.name = name

    def set_scratch(self, scratch):
        pass

    def assign_syntax(self, syntax):
        self.syntax = syntax

    def run_command(self, name, args):
        assert not self.read_only
        self.text += args["characters"]

    def set_read_only(self, read_only):
        self.read_only = read_only


class Window:
    def __init__(self, session=None, inputs=(), picks=(), folders=(), view=None):
        self.session = session
        self.inputs, self.picks = list(inputs), list(picks)
        self._folders, self.view = list(folders), view
        self.opened, self.statuses, self.panels, self.prompts, self.new_views = [], [], [], [], []

    def show_input_panel(self, caption, initial, on_done, on_change, on_cancel):
        self.prompts.append((caption, initial))
        on_done(self.inputs.pop(0))

    def show_quick_panel(self, items, on_select, placeholder=""):
        self.panels.append(([getattr(i, "trigger", i) for i in items], placeholder))
        on_select(self.picks.pop(0))

    def open_file(self, path):
        self.opened.append(path)

    def status_message(self, message):
        self.statuses.append(message)

    def folders(self):
        return self._folders

    def active_view(self):
        return self.view

    def new_file(self):
        view = View()
        self.new_views.append(view)
        return view


CATALOG = {
    "registry": {"mode": "local"},
    "events": [
        {
            "namespace": "shop",
            "name": "order_placed",
            "eventName": "Order Placed",
            "versions": [
                {"version": "1-0-0", "status": "active", "uri": "file:///w/specs/1-0-0.yaml"},
                {"version": "1-1-0", "status": "draft", "uri": "file:///w/specs/1-1-0.yaml"},
            ],
        },
        {
            "namespace": "auth",
            "name": "signed_in",
            "versions": [{"version": "1-0-0", "status": "active", "uri": "event-spec:/git/a.yaml", "readOnly": True}],
        },
    ],
    "sources": [{"name": "web", "language": "go", "uri": "file:///w/sources/web.yaml"}],
    "destinations": [{"name": "ga4", "provider": "ga4", "uri": "file:///w/destinations/ga4.yaml"}],
}

CHOICES = {"languages": ["go", "typescript"], "providers": ["ga4", "amplitude"]}


# --- Tests ----------------------------------------------------------------------------------


class PluginTest(unittest.TestCase):
    def test_starts_only_in_a_workspace_at_its_root(self):
        with tempfile.TemporaryDirectory() as root:
            inner = os.path.join(root, "plan")
            os.makedirs(os.path.join(inner, "sources"))
            open(os.path.join(inner, "event-spec.yaml"), "w").close()
            source = os.path.join(inner, "sources", "web.yaml")

            class Options(dict):
                def set(self, key, value):
                    self[key] = value

            context = types.SimpleNamespace(
                view=View(source),
                configuration=types.SimpleNamespace(initialization_options=Options()),
                working_directory=root,
                workspace_folders=[],
            )
            self.assertTrue(plugin.EventSpecPlugin.is_applicable_async(context))
            plugin.EventSpecPlugin.on_pre_start_async(context)
            self.assertEqual(context.configuration.initialization_options, {"root": "file://" + inner})
            self.assertEqual(context.working_directory, inner)

            context.view = View(os.path.join(root, "other.yaml"))
            self.assertFalse(plugin.EventSpecPlugin.is_applicable_async(context))
            with self.assertRaises(api.PluginStartError):
                plugin.EventSpecPlugin.on_pre_start_async(context)

    def test_go_to_event_opens_the_version_picked(self):
        session = Session({"event-spec/catalog": CATALOG})
        window = Window(session, picks=[0, 1])
        plugin.EventSpecGoToEventCommand(window).run()
        self.assertEqual(window.panels[0], (["shop/order_placed", "auth/signed_in"], "Events: local"))
        self.assertEqual(window.panels[1], (["1-1-0", "1-0-0"], "shop/order_placed"))
        self.assertEqual(window.opened, ["/w/specs/1-0-0.yaml"])

    def test_a_registry_copy_opens_read_only(self):
        session = Session({"event-spec/catalog": CATALOG, "event-spec/document": {"text": "name: signed_in\n"}})
        window = Window(session, picks=[1])
        plugin.EventSpecGoToEventCommand(window).run()
        self.assertEqual(session.requests[-1], ("event-spec/document", {"uri": "event-spec:/git/a.yaml"}))
        view = window.new_views[0]
        self.assertEqual((view.text, view.read_only, view.syntax), ("name: signed_in\n", True, "scope:source.yaml"))
        self.assertEqual(view.name, "a.yaml (read-only)")

    def test_go_to_source_and_destination(self):
        session = Session({"event-spec/catalog": CATALOG})
        window = Window(session, picks=[0, 0])
        plugin.EventSpecGoToSourceCommand(window).run()
        plugin.EventSpecGoToDestinationCommand(window).run()
        self.assertEqual(window.opened, ["/w/sources/web.yaml", "/w/destinations/ga4.yaml"])

    def test_new_source_asks_and_opens_the_file(self):
        session = Session(
            {"event-spec/choices": CHOICES},
            {"event-spec.new.source": {"path": "/w/sources/app.yaml"}},
            ["event-spec.new.source"],
        )
        window = Window(session, inputs=["app"], picks=[1])
        command = plugin.EventSpecNewSourceCommand(window)
        self.assertTrue(command.is_enabled())
        command.run()
        self.assertEqual(session.executed, [("event-spec.new.source", [{"name": "app", "language": "typescript"}])])
        self.assertEqual(window.opened, ["/w/sources/app.yaml"])

    def test_new_destination(self):
        session = Session({"event-spec/choices": CHOICES}, {"event-spec.new.destination": {"path": "/w/d/amp.yaml"}})
        window = Window(session, inputs=["amp"], picks=[1])
        plugin.EventSpecNewDestinationCommand(window).run()
        self.assertEqual(session.executed, [("event-spec.new.destination", [{"name": "amp", "provider": "amplitude"}])])

    def test_new_event_needs_namespace_and_name(self):
        session = Session(results={"event-spec.new.event": {"path": "/w/specs/shop/x/1-0-0.yaml"}})
        window = Window(session, inputs=["x", "shop/x"])
        plugin.EventSpecNewEventCommand(window).run()
        self.assertEqual(session.executed, [])
        self.assertIn("namespace/name", window.statuses[-1])
        plugin.EventSpecNewEventCommand(window).run()
        self.assertEqual(session.executed, [("event-spec.new.event", [{"event": "shop/x"}])])
        self.assertEqual(window.opened, ["/w/specs/shop/x/1-0-0.yaml"])

    def test_new_version_of_the_event_spec_in_view(self):
        session = Session(commands=["event-spec.new.version"])
        file = "/w/specs/shop/order_placed/1-0-0.yaml"
        window = Window(session, picks=[1], view=View(file, '$schema: "https://event-spec.io/schemas/event/v1"\n'))
        command = plugin.EventSpecNewVersionCommand(window)
        self.assertTrue(command.is_visible())
        command.run()
        self.assertEqual(session.executed, [("event-spec.new.version", [{"file": "file://" + file, "bump": "major"}])])
        # Not on a source.
        window.view = View("/w/sources/web.yaml", "name: web\n")
        self.assertFalse(command.is_visible())

    def test_a_failed_command_says_so(self):
        session = Session(results={"event-spec.new.event": api.Error("file already exists")})
        window = Window(session, inputs=["shop/x"])
        plugin.EventSpecNewEventCommand(window).run()
        self.assertEqual(window.opened, [])
        self.assertIn("file already exists", window.statuses[-1])

    def test_registry_commands(self):
        session = Session(commands=["event-spec.validate", "event-spec.pull"])
        window = Window(session, view=View("/w/specs/a.yaml"))
        self.assertTrue(plugin.EventSpecPullCommand(window).is_enabled())
        self.assertFalse(plugin.EventSpecPublishCommand(window).is_enabled())
        session.commands.append("event-spec.publish")
        plugin.EventSpecValidateCommand(window).run()
        plugin.EventSpecPublishCommand(window).run()
        self.assertEqual(
            session.executed, [("event-spec.validate", []), ("event-spec.publish", ["file:///w/specs/a.yaml"])]
        )
        self.assertFalse(plugin.EventSpecValidateCommand(Window()).is_enabled())

    def test_new_workspace_runs_init_and_opens_it(self):
        calls = []

        def run(args, **kwargs):
            calls.append((args, kwargs["cwd"]))
            open(os.path.join(kwargs["cwd"], "event-spec.yaml"), "w").close()
            return types.SimpleNamespace(returncode=0, stdout="", stderr="")

        original = plugin.subprocess.run
        plugin.subprocess.run = run
        sublime.settings["command"] = ["/bin/event-spec", "lsp"]
        try:
            with tempfile.TemporaryDirectory() as folder:
                window = Window(inputs=["shop", "https://r.example.com"], picks=[2], folders=[folder])
                command = plugin.EventSpecNewWorkspaceCommand(window)
                self.assertTrue(command.is_enabled())
                command.run()
                self.assertEqual(
                    calls,
                    [
                        (
                            [
                                "/bin/event-spec",
                                "init",
                                "shop",
                                "--registry",
                                "server",
                                "--url",
                                "https://r.example.com",
                            ],
                            folder,
                        )
                    ],
                )
                self.assertEqual(window.opened, [os.path.join(folder, "event-spec.yaml")])
                self.assertEqual(window.prompts[0], ("Workspace name:", os.path.basename(folder)))
                # An existing workspace opens instead.
                command.run()
                self.assertEqual(len(calls), 1)
        finally:
            plugin.subprocess.run = original
            del sublime.settings["command"]
        self.assertFalse(plugin.EventSpecNewWorkspaceCommand(Window()).is_enabled())


if __name__ == "__main__":
    unittest.main()
