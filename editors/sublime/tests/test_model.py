"""Tests of model.py, which needs no Sublime Text: python -m unittest discover -s tests."""

import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))

import model  # noqa: E402

EVENT = {
    "namespace": "shop",
    "name": "order_placed",
    "eventName": "Order Placed",
    "versions": [
        {"version": "1-0-0", "status": "active", "uri": "file:///w/1-0-0.yaml"},
        {"version": "1-1-0", "status": "draft", "uri": "file:///w/1-1-0.yaml", "published": False},
    ],
    "usage": [],
}


class WorkspaceRootTest(unittest.TestCase):
    def test_finds_the_nearest_event_spec_yaml(self):
        with tempfile.TemporaryDirectory() as root:
            inner = os.path.join(root, "plan")
            spec = os.path.join(inner, "specs", "shop", "order_placed")
            os.makedirs(spec)
            for folder in (root, inner):
                open(os.path.join(folder, model.MARKER), "w").close()
            file = os.path.join(spec, "1-0-0.yaml")
            open(file, "w").close()
            self.assertEqual(model.workspace_root(file), inner)
            self.assertEqual(model.workspace_root(root), root)

    def test_none_without_one(self):
        with tempfile.TemporaryDirectory() as root:
            self.assertIsNone(model.workspace_root(os.path.join(root, "a.yaml")))
        self.assertIsNone(model.workspace_root(None))


class CatalogTest(unittest.TestCase):
    def test_event_item(self):
        self.assertEqual(model.event_item(EVENT), ("shop/order_placed", "Order Placed", "1-1-0 draft"))

    def test_unused(self):
        event = dict(EVENT, usage=[{"source": "web", "used": False}, {"source": "app", "used": False}])
        self.assertTrue(model.unused(event))
        self.assertEqual(model.event_item(event)[1], "Order Placed · unused")
        self.assertFalse(model.unused(dict(EVENT, usage=[{"source": "web", "used": True}])))
        self.assertFalse(model.unused(EVENT))

    def test_versions_newest_first(self):
        versions = model.version_items(EVENT)
        self.assertEqual([v["version"] for v in versions], ["1-1-0", "1-0-0"])
        self.assertEqual(model.version_annotation(versions[0]), "draft, not published")
        self.assertEqual(model.version_annotation({"status": "active", "readOnly": True}), "active, read-only")

    def test_registry_label(self):
        self.assertEqual(model.registry_label({"mode": "local"}), "local")
        self.assertEqual(
            model.registry_label({"mode": "git", "ref": "main", "commit": "0123456789"}), "git main @ 0123456"
        )
        self.assertEqual(
            model.registry_label({"mode": "server", "url": "https://registry.example.com/api"}),
            "server registry.example.com",
        )
        self.assertEqual(
            model.registry_label({"mode": "git", "error": "not pulled"}), "git default branch (not pulled)"
        )


class ArgumentsTest(unittest.TestCase):
    def test_init_args(self):
        self.assertEqual(model.init_args("shop", "local"), ["init", "shop"])
        self.assertEqual(
            model.init_args("shop", "git", "git@example.com:plan.git"),
            ["init", "shop", "--registry", "git", "--remote", "git@example.com:plan.git"],
        )
        self.assertEqual(
            model.init_args("shop", "server", "https://r.example.com"),
            ["init", "shop", "--registry", "server", "--url", "https://r.example.com"],
        )

    def test_valid_event_name(self):
        self.assertTrue(model.valid_event_name("shop/order_placed"))
        for bad in ("order_placed", "shop/", "/x", "a/b/c"):
            self.assertFalse(model.valid_event_name(bad), bad)


if __name__ == "__main__":
    unittest.main()
