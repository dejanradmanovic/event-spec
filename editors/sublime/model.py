"""What the package shows of the language server's catalog, apart from Sublime Text's API."""

from __future__ import annotations

import os
from typing import Any

MARKER = "event-spec.yaml"


def workspace_root(path: str | None) -> str | None:
    """The nearest folder, from path's up, with an event-spec.yaml."""
    if not path:
        return None
    folder = path if os.path.isdir(path) else os.path.dirname(path)
    while True:
        if os.path.isfile(os.path.join(folder, MARKER)):
            return folder
        parent = os.path.dirname(folder)
        if parent == folder:
            return None
        folder = parent


def event_id(event: dict[str, Any]) -> str:
    return "{}/{}".format(event.get("namespace", ""), event.get("name", ""))


def latest(event: dict[str, Any]) -> dict[str, Any] | None:
    versions = event.get("versions") or []
    return versions[-1] if versions else None


def unused(event: dict[str, Any]) -> bool:
    """Whether some source that includes the event and is scanned doesn't call it, and none does."""
    usage = event.get("usage") or []
    return bool(usage) and not any(u.get("used") for u in usage)


def event_item(event: dict[str, Any]) -> tuple[str, str, str]:
    """The trigger, details and annotation of an event in a quick panel."""
    last = latest(event) or {}
    annotation = " ".join(filter(None, [last.get("version", ""), last.get("status", "")]))
    details = event.get("eventName", "")
    if unused(event):
        details = (details + " · " if details else "") + "unused"
    return event_id(event), details, annotation


def version_items(event: dict[str, Any]) -> list[dict[str, Any]]:
    """An event's versions, newest first."""
    return list(reversed(event.get("versions") or []))


def version_annotation(version: dict[str, Any]) -> str:
    parts = [version.get("status", "")]
    if version.get("published") is False:
        parts.append("not published")
    if version.get("readOnly"):
        parts.append("read-only")
    return ", ".join(p for p in parts if p)


def registry_label(registry: dict[str, Any]) -> str:
    """The registry the catalog comes from, for a quick panel's placeholder."""
    mode = registry.get("mode", "local")
    if mode == "git":
        ref = registry.get("ref") or "default branch"
        commit = (registry.get("commit") or "")[:7]
        label = "git " + ref + (" @ " + commit if commit else "")
    elif mode == "server":
        url = registry.get("url", "")
        label = "server " + (url.split("://", 1)[-1].split("/", 1)[0] if url else "")
    else:
        label = "local"
    if registry.get("error"):
        label += " (" + registry["error"] + ")"
    return label.strip()


def init_args(name: str, registry: str, location: str = "") -> list[str]:
    """event-spec init's arguments for a new workspace."""
    args = ["init"]
    if name:
        args.append(name)
    if registry and registry != "local":
        args += ["--registry", registry]
        if registry == "git" and location:
            args += ["--remote", location]
        if registry == "server" and location:
            args += ["--url", location]
    return args


def valid_event_name(value: str) -> bool:
    """Whether value is namespace/name, as event-spec.new.event takes it."""
    parts = value.split("/")
    return len(parts) == 2 and all(parts)
