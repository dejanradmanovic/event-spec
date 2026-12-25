"""The requests match the Go provider's, bodies byte for byte.

The Go provider records its requests for the inputs below in
provider/rudderstack/testdata/wire_bodies.json (provider/rudderstack/wire_golden_test.go builds the
same inputs). Change both together.

Method and path, the Authorization and Content-Type headers, and bodies are compared; header
names ignore case, which urllib changes.
"""

from __future__ import annotations

import json
from collections.abc import Callable
from dataclasses import replace
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

import pytest
from event_spec_rudderstack import RudderStackConfig, RudderStackProvider

from event_spec import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    PageMessage,
    ProviderConfig,
    TrackMessage,
)
from tests.http_server import Reply, Request, Server

WIRE_REQUESTS = (
    Path(__file__).resolve().parents[5]
    / "provider"
    / "rudderstack"
    / "testdata"
    / "wire_bodies.json"
)
WIRE_TIME = datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC)
WIRE_NOW = datetime(2026, 1, 1, 12, 0, 5, tzinfo=UTC)
"""The clock the provider reads for ``sentAt``."""

# The headers the contract sets; the rest are the HTTP client's own.
WIRE_HEADERS = ("authorization", "content-type")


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
        "unicode": "\u00e9\U0001f600",
        "list": ["x", 1, 2.5, False, None],
        "nested": {"z": {"deep": "b"}, "a": []},
        "empty": {},
    }


def wire_context() -> MessageContext:
    return MessageContext(
        library={"name": "event-spec", "version": "1.0.0"},
        app={
            "name": "Shop",
            "version": "2.1.0",
            "build": "42",
            "namespace": "com.example.shop",
        },
        device={"manufacturer": "Google", "model": "Pixel 9", "name": "pixel", "type": "Mobile"},
        os={"name": "Android", "version": "15"},
        network={"wifi": True, "cellular": False, "carrier": "Carrier"},
        screen={"width": 1080, "height": 2400},
        locale="en-US",
        timezone="Europe/Belgrade",
        user_agent="UA/1.0",
        ip_address="1.2.3.4",
        extra={
            "campaign": {"source": "newsletter"},
            "locale": "context must not override a collected key",
        },
    )


def track(message_id: str, name: str, **kw: Any) -> TrackMessage:
    fields: dict[str, Any] = {
        "timestamp": WIRE_TIME,
        "properties": {},
        "user_id": "",
        "anonymous_id": "",
        "context": MessageContext(),
    }
    fields.update(kw)
    return TrackMessage(message_id=message_id, event_name=name, **fields)


def identify(message_id: str, **kw: Any) -> IdentifyMessage:
    fields: dict[str, Any] = {
        "timestamp": WIRE_TIME,
        "user_id": "",
        "anonymous_id": "",
        "traits": {},
        "context": MessageContext(),
    }
    fields.update(kw)
    return IdentifyMessage(message_id=message_id, **fields)


def group(message_id: str, group_id: str, **kw: Any) -> GroupMessage:
    fields: dict[str, Any] = {
        "timestamp": WIRE_TIME,
        "user_id": "",
        "anonymous_id": "",
        "traits": {},
        "context": MessageContext(),
    }
    fields.update(kw)
    return GroupMessage(message_id=message_id, group_id=group_id, **fields)


def page(message_id: str, name: str, **kw: Any) -> PageMessage:
    fields: dict[str, Any] = {
        "timestamp": WIRE_TIME,
        "user_id": "",
        "anonymous_id": "",
        "properties": {},
        "context": MessageContext(),
    }
    fields.update(kw)
    return PageMessage(message_id=message_id, name=name, **fields)


def alias(message_id: str, user_id: str, previous_id: str, **kw: Any) -> AliasMessage:
    fields: dict[str, Any] = {"timestamp": WIRE_TIME, "context": MessageContext()}
    fields.update(kw)
    return AliasMessage(message_id=message_id, user_id=user_id, previous_id=previous_id, **fields)


Edit = Callable[[RudderStackConfig], RudderStackConfig]
Send = Callable[[RudderStackProvider], None]


def cases(url: str) -> dict[str, tuple[Edit, Send]]:
    def none(c: RudderStackConfig) -> RudderStackConfig:
        return c

    def minimal(p: RudderStackProvider) -> None:
        p.track(track("msg-2", "Session Started", anonymous_id="anon-1"))

    def batch(p: RudderStackProvider) -> None:
        for i, name in enumerate(("First", "Second", "Third")):
            p.track(
                track(
                    f"batch-{name}",
                    name,
                    timestamp=WIRE_TIME + timedelta(milliseconds=i),
                    properties={"index": i},
                    user_id="user-1",
                )
            )

    def calls_in_order(p: RudderStackProvider) -> None:
        p.alias(alias("msg-11", "u2", "u1"))
        minimal(p)
        p.group(group("msg-12", "acme", user_id="u2"))
        p.page(page("msg-13", "Home", user_id="u2"))
        p.identify(identify("msg-14", user_id="u2"))

    return {
        "track_all_types": (
            none,
            lambda p: p.track(
                track(
                    "msg-1",
                    "Product Viewed",
                    properties=wire_properties(),
                    user_id="user-42",
                    anonymous_id="anon-99",
                    context=wire_context(),
                )
            ),
        ),
        "track_minimal": (none, minimal),
        "track_batch": (none, batch),
        "identify": (
            none,
            lambda p: p.identify(
                identify(
                    "msg-3",
                    user_id="user-42",
                    anonymous_id="anon-99",
                    traits={"plan": "pro", "seats": 5, "address": {"city": "Belgrade"}},
                    context=wire_context(),
                )
            ),
        ),
        "identify_no_traits": (none, lambda p: p.identify(identify("msg-4", user_id="user-42"))),
        "identify_anonymous": (
            none,
            lambda p: p.identify(
                identify("msg-5", anonymous_id="anon-1", traits={"theme": "dark"})
            ),
        ),
        "group": (
            none,
            lambda p: p.group(
                group(
                    "msg-6",
                    "acme-corp",
                    user_id="user-42",
                    traits={"industry": "retail", "employees": 250},
                )
            ),
        ),
        "group_no_traits": (none, lambda p: p.group(group("msg-7", "blue", anonymous_id="anon-1"))),
        "page": (
            none,
            lambda p: p.page(
                page(
                    "msg-8",
                    "Pricing",
                    anonymous_id="anon-99",
                    properties={
                        "url": "https://shop.example/pricing?plan=pro",
                        "path": "/pricing",
                        "title": "Pricing",
                    },
                )
            ),
        ),
        "page_unnamed": (none, lambda p: p.page(page("msg-9", "", user_id="user-1"))),
        "alias": (
            none,
            lambda p: p.alias(
                alias("msg-10", "user-new", "anon-old", context=MessageContext(locale="de-DE"))
            ),
        ),
        "calls_in_order": (none, calls_in_order),
        "batch_size": (
            lambda c: replace(c, provider_config=replace(c.provider_config, batch_size=2)),
            batch,
        ),
        "data_plane_with_path": (
            lambda c: replace(c, data_plane_url=url + "/rudderstack/"),
            minimal,
        ),
        "channel": (lambda c: replace(c, channel="web"), minimal),
    }


@pytest.fixture(scope="module")
def go_requests() -> dict[str, list[dict[str, Any]]]:
    recorded: dict[str, list[dict[str, Any]]] = json.loads(
        WIRE_REQUESTS.read_text(encoding="utf-8")
    )
    return recorded


def answer(request: Request) -> Reply:
    """Answers as RudderStack does when it takes the batch."""
    return Reply(200, b'{"success":true}')


def test_every_go_case_is_covered(go_requests: dict[str, list[dict[str, Any]]]) -> None:
    assert set(cases("http://x")) == set(go_requests)


@pytest.mark.parametrize("case", sorted(cases("http://x")))
def test_requests_match_go(
    server: Server, go_requests: dict[str, list[dict[str, Any]]], case: str
) -> None:
    server.handler = answer
    edit, send = cases(server.url)[case]
    config = RudderStackConfig(
        api_key="write-key-wire",
        data_plane_url=server.url,
        provider_config=ProviderConfig(batch_size=1000, flush_interval=3600),
    )
    p = RudderStackProvider(edit(config), now=lambda: WIRE_NOW)
    send(p)
    p.shutdown()

    want = go_requests[case]
    got = server.requests
    assert [f"{r.method} {r.path}" for r in got] == [f"{w['method']} {w['url']}" for w in want]
    for r, w in zip(got, want, strict=True):
        sent = {k.lower(): v for k, v in r.headers.items()}
        headers = {name: sent[name] for name in WIRE_HEADERS if name in sent}
        assert headers == {k.lower(): v for k, v in w["headers"].items()}
        assert r.body.decode() == w["body"]
