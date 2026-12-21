"""The request bodies match the Go provider's, byte for byte.

The Go provider records its bodies for the inputs below in
provider/amplitude/testdata/wire_bodies.json (provider/amplitude/wire_golden_test.go builds
the same inputs). Change both together.
"""

from __future__ import annotations

import json
from collections.abc import Callable
from datetime import UTC, datetime, timedelta
from pathlib import Path

import pytest
from event_spec_amplitude import AmplitudeConfig, AmplitudeProvider

from event_spec import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    ProviderConfig,
    TrackMessage,
)
from tests.http_server import Server

WIRE_BODIES = (
    Path(__file__).resolve().parents[5] / "provider" / "amplitude" / "testdata" / "wire_bodies.json"
)
WIRE_TIME = datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC)


def wire_properties() -> dict[str, object]:
    return {
        "string": "signup",
        "int": 3,
        "big": 9007199254740993,
        "whole": 3.0,
        "fraction": 9.5,
        "tenth": 0.1,
        "huge": 1e21,
        "tiny": 1e-7,
        "negzero": -0.0,
        "true": True,
        "false": False,
        "none": None,
        "html": '<a href="x">&</a>',
        "controls": "tab\tnl\ncr\r\x01\x1f\x7f\u2028\u2029",
        "unicode": "é😀",
        "long": "é" * 1500,
        "emoji": "😀" * 1030,
        "list": ["x", 1, 2.5, False, None, "a" * 1100],
        "nested": {"z": {"deep": "b" * 1100}, "a": []},
        "empty": {},
    }


def wire_context() -> MessageContext:
    return MessageContext(
        ip_address="1.2.3.4",
        locale="en-US",
        user_agent="UA/1.0",
        os={"name": "Android", "version": "15"},
        app={"platform": "android", "name": "Shop"},
        extra={
            "session_id": "sess-abc",
            "string": "context must not override a property",
            "flags": {"dark": True},
            "long": "c" * 1100,
        },
    )


def track(name: str, **kw: object) -> TrackMessage:
    fields: dict[str, object] = {
        "message_id": "",
        "timestamp": WIRE_TIME,
        "event_name": name,
        "properties": {},
        "user_id": "",
        "anonymous_id": "",
        "context": MessageContext(),
    }
    fields.update(kw)
    return TrackMessage(**fields)  # type: ignore[arg-type]


def cases(p: AmplitudeProvider) -> dict[str, Callable[[], None]]:
    def batch() -> None:
        for i, name in enumerate(["First", "Second", "Third"]):
            p.track(
                track(
                    name,
                    message_id=f"batch-{name}",
                    timestamp=WIRE_TIME + timedelta(milliseconds=i),
                    properties={"index": i},
                    user_id="user-1",
                )
            )

    return {
        "track_all_types": lambda: p.track(
            track(
                "Product Viewed",
                message_id="msg-1",
                properties=wire_properties(),
                user_id="user-42",
                anonymous_id="anon-99",
                context=wire_context(),
            )
        ),
        "track_minimal": lambda: p.track(track("Session Started", anonymous_id="anon-1")),
        "track_context_only": lambda: p.track(
            track(
                "App Opened",
                message_id="msg-2",
                user_id="user-1",
                context=MessageContext(extra={"session_id": "s-1"}),
            )
        ),
        "track_batch": batch,
        "identify": lambda: p.identify(
            IdentifyMessage(
                message_id="msg-3",
                timestamp=WIRE_TIME,
                user_id="user-42",
                anonymous_id="anon-99",
                traits={"plan": "pro", "seats": 5, "long": "d" * 1100},
                context=wire_context(),
            )
        ),
        "identify_no_traits": lambda: p.identify(
            IdentifyMessage(
                message_id="msg-4",
                timestamp=WIRE_TIME,
                user_id="user-42",
                anonymous_id="",
                traits={},
                context=MessageContext(),
            )
        ),
        "group": lambda: p.group(
            GroupMessage(
                message_id="msg-5",
                timestamp=WIRE_TIME,
                user_id="user-42",
                anonymous_id="",
                group_id="acme-corp",
                traits={"industry": "retail", "employees": 250},
                context=MessageContext(),
            )
        ),
        "alias": lambda: p.alias(
            AliasMessage(
                message_id="msg-6",
                timestamp=WIRE_TIME,
                user_id="user-new",
                previous_id="anon-old",
                context=MessageContext(locale="de-DE"),
            )
        ),
    }


@pytest.fixture(scope="module")
def go_bodies() -> dict[str, str]:
    bodies: dict[str, str] = json.loads(WIRE_BODIES.read_text(encoding="utf-8"))
    return bodies


def test_every_go_case_is_covered(server: Server, go_bodies: dict[str, str]) -> None:
    p = AmplitudeProvider(AmplitudeConfig(api_key="wire-key", endpoint=server.url + "/batch"))
    assert set(cases(p)) == set(go_bodies)
    p.shutdown()


@pytest.mark.parametrize(
    "case",
    [
        "track_all_types",
        "track_minimal",
        "track_context_only",
        "track_batch",
        "identify",
        "identify_no_traits",
        "group",
        "alias",
    ],
)
def test_body_matches_go(server: Server, go_bodies: dict[str, str], case: str) -> None:
    p = AmplitudeProvider(
        AmplitudeConfig(
            api_key="wire-key",
            endpoint=server.url + "/batch",
            provider_config=ProviderConfig(batch_size=1000, flush_interval=3600),
        )
    )
    cases(p)[case]()
    p.flush()
    p.shutdown()
    assert server.bodies == [go_bodies[case].encode()]
