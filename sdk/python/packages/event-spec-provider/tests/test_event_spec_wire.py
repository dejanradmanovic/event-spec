"""The request bodies match the Go provider's.

The Go provider records its bodies for the inputs below in
provider/event-spec/testdata/wire_bodies.json (provider/event-spec/wire_golden_test.go builds
the same inputs, as does the Kotlin provider's parity test). Change them together.
"""

from __future__ import annotations

import json
from collections.abc import Callable
from datetime import UTC, datetime, timedelta
from pathlib import Path

import pytest
from event_spec_provider import EventSpecConfig, EventSpecProvider

from event_spec import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    PageMessage,
    TrackMessage,
)
from tests.http_server import Server

WIRE_BODIES = (
    Path(__file__).resolve().parents[5]
    / "provider"
    / "event-spec"
    / "testdata"
    / "wire_bodies.json"
)
WIRE_TIME = datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC)


def wire_all_types() -> dict[str, object]:
    return {
        "button": "signup",
        "count": 3,
        "big": 9007199254740993,
        "price": 9.5,
        "ok": True,
        "none": None,
        "list": ["x", "y"],
        "nested": {"tags": ["a", 1, False], "depth": {"x": 1}},
        "long": "é" * 1500,
    }


def wire_context() -> MessageContext:
    return MessageContext(
        ip_address="1.2.3.4",
        user_agent="UA/1.0",
        locale="en-US",
        timezone="Europe/Belgrade",
        library={"name": "event-spec", "version": "1.0.0"},
        app={"name": "Shop", "version": "2.1.0", "build": "210"},
        device={"model": "Pixel 9", "manufacturer": "Google"},
        os={"name": "Android", "version": "16"},
        network={"wifi": True, "carrier": "Telenor"},
        screen={"width": 1080, "height": 2400, "density": 2.75},
        extra={
            "session_id": "sess-abc",
            "build": 42,
            "beta": True,
            "flags": {"dark": True},
            "ids": [1, 2],
            "none": None,
        },
    )


def cases(p: EventSpecProvider) -> dict[str, tuple[str, Callable[[], None]]]:
    return {
        "track": (
            "/v1/batch",
            lambda: p.track(
                TrackMessage(
                    message_id="m1",
                    timestamp=WIRE_TIME,
                    event_name="Button Clicked",
                    properties=wire_all_types(),
                    user_id="user-42",
                    anonymous_id="anon-99",
                    context=wire_context(),
                )
            ),
        ),
        "track_bare": (
            "/v1/batch",
            lambda: p.track(
                TrackMessage(
                    message_id="m2",
                    timestamp=WIRE_TIME + timedelta(seconds=1),
                    event_name="Bare",
                    properties={},
                    user_id="",
                    anonymous_id="",
                    context=MessageContext(),
                )
            ),
        ),
        "identify": (
            "/v1/batch",
            lambda: p.identify(
                IdentifyMessage(
                    message_id="m3",
                    timestamp=WIRE_TIME,
                    user_id="user-1",
                    anonymous_id="anon-1",
                    traits=wire_all_types(),
                    context=wire_context(),
                )
            ),
        ),
        "group": (
            "/v1/batch",
            lambda: p.group(
                GroupMessage(
                    message_id="m4",
                    timestamp=WIRE_TIME,
                    user_id="user-1",
                    anonymous_id="anon-1",
                    group_id="acme-corp",
                    traits=wire_all_types(),
                    context=wire_context(),
                )
            ),
        ),
        "page": (
            "/v1/batch",
            lambda: p.page(
                PageMessage(
                    message_id="m5",
                    timestamp=WIRE_TIME,
                    user_id="",
                    anonymous_id="anon-1",
                    name="Home",
                    properties=wire_all_types(),
                    context=wire_context(),
                )
            ),
        ),
        "alias": (
            "/v1/batch",
            lambda: p.alias(
                AliasMessage(
                    message_id="m6",
                    timestamp=WIRE_TIME,
                    user_id="user-new",
                    previous_id="anon-old",
                    context=wire_context(),
                )
            ),
        ),
        "flush": ("/v1/flush", p.flush),
    }


def assert_same_json(got: object, want: object, where: str = "body") -> None:
    """Equal with the same JSON types throughout. Plain ``==`` would accept ``True`` for
    ``1`` and ``3.0`` for ``3``."""
    assert type(got) is type(want), f"{where}: {got!r} is not {want!r}"
    if isinstance(want, dict):
        assert isinstance(got, dict)
        assert got.keys() == want.keys(), f"{where}: keys {sorted(got)} != {sorted(want)}"
        for key in want:
            assert_same_json(got[key], want[key], f"{where}.{key}")
    elif isinstance(want, list):
        assert isinstance(got, list)
        assert len(got) == len(want), f"{where}: length {len(got)} != {len(want)}"
        for i, (g, w) in enumerate(zip(got, want, strict=True)):
            assert_same_json(g, w, f"{where}[{i}]")
    else:
        assert got == want, f"{where}: {got!r} != {want!r}"


@pytest.fixture(scope="module")
def go_bodies() -> dict[str, object]:
    bodies: dict[str, object] = json.loads(WIRE_BODIES.read_text(encoding="utf-8"))
    return bodies


def provider(server: Server) -> EventSpecProvider:
    return EventSpecProvider(
        EventSpecConfig(base_url=server.url, api_key="k", source="android-app")
    )


def test_every_go_case_is_covered(server: Server, go_bodies: dict[str, object]) -> None:
    assert set(cases(provider(server))) == set(go_bodies)


@pytest.mark.parametrize(
    "case", ["track", "track_bare", "identify", "group", "page", "alias", "flush"]
)
def test_body_matches_go(server: Server, go_bodies: dict[str, object], case: str) -> None:
    p = provider(server)
    path, send = cases(p)[case]
    send()
    if case != "flush":
        p.flush()
    request = server.requests[0]
    assert request.path == path
    assert_same_json(json.loads(request.body), go_bodies[case])
