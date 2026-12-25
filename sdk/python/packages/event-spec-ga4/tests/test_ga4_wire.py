"""The requests match the Go provider's, bodies byte for byte.

The Go provider records its requests for the inputs below in provider/ga4/testdata/wire_bodies.json
(provider/ga4/wire_golden_test.go builds the same inputs). Change both together.

Method, path with its query, the Content-Type header and the body are compared; header names
ignore case, which urllib changes.
"""

from __future__ import annotations

import json
from collections.abc import Callable
from dataclasses import replace
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

import pytest
from event_spec_ga4 import MAX_EVENTS_PER_REQUEST, GA4Config, GA4Provider

from event_spec import (
    IdentifyMessage,
    MessageContext,
    PageMessage,
    ProviderConfig,
    ProxyMode,
    TrackMessage,
)
from tests.http_server import Reply, Request, Server

WIRE_REQUESTS = (
    Path(__file__).resolve().parents[5] / "provider" / "ga4" / "testdata" / "wire_bodies.json"
)
WIRE_TIME = datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC)
"""The event time the Go recording uses."""


def track(name: str, properties: dict[str, Any] | None = None, **kw: Any) -> TrackMessage:
    fields: dict[str, Any] = {
        "message_id": "m",
        "timestamp": WIRE_TIME,
        "event_name": name,
        "properties": properties or {},
        "user_id": "",
        "anonymous_id": "client-1",
        "context": MessageContext(),
    }
    return TrackMessage(**{**fields, **kw})


def step(p: GA4Provider, i: int, name: str, user_id: str, anonymous_id: str) -> None:
    p.track(
        track(
            name,
            {"index": i},
            message_id=f"m-{i}",
            timestamp=WIRE_TIME + timedelta(milliseconds=i),
            user_id=user_id,
            anonymous_id=anonymous_id,
        )
    )


def ping(p: GA4Provider) -> None:
    p.track(track("session_ping"))


def identify(user_id: str, anonymous_id: str, traits: dict[str, Any]) -> IdentifyMessage:
    return IdentifyMessage(
        message_id="m",
        timestamp=WIRE_TIME,
        user_id=user_id,
        anonymous_id=anonymous_id,
        traits=traits,
        context=MessageContext(),
    )


def page(name: str, properties: dict[str, Any] | None = None) -> PageMessage:
    return PageMessage(
        message_id="m",
        timestamp=WIRE_TIME,
        user_id="",
        anonymous_id="client-1",
        name=name,
        properties=properties or {},
        context=MessageContext(),
    )


Edit = Callable[[GA4Config], GA4Config]
Send = Callable[[GA4Provider], None]


def same(c: GA4Config) -> GA4Config:
    return c


def cases(url: str) -> dict[str, tuple[Edit, Send]]:
    def track_all_types(p: GA4Provider) -> None:
        p.track(
            track(
                "view_item",
                {
                    "string": "signup",
                    "int": 3,
                    "big": 9007199254740993,
                    "whole": 3.0,
                    "fraction": 9.5,
                    "tenth": 0.1,
                    "huge": 1e21,
                    "tiny": 1e-7,
                    "yes": True,
                    "no": False,
                    "none": None,
                    "html": '<a href="x">&</a>',
                    "unicode": "\u00e9\U0001f600",
                    "items": [
                        {"item_id": "SKU-1", "price": 9.99, "quantity": 2, "gone": None},
                        {"item_id": "SKU-2"},
                    ],
                },
                user_id="user-42",
                anonymous_id="client-99",
                context=MessageContext(ip_address="1.2.3.4", locale="en-US"),
            )
        )

    def track_nested(p: GA4Provider) -> None:
        p.track(
            track(
                "purchase",
                {
                    "shipping_address": {
                        "zip": "11000",
                        "city": "Beograd \u00e9",
                        "line": '<a & "b">',
                        "none": None,
                    },
                    "tags": ["gift", 2, 2.5, True, None],
                    "deep": {"a": {"b": [{"c": 1}]}},
                    "empty_object": {},
                    "empty_list": [],
                    "items": [{"item_id": "SKU-1", "dims": {"w": 2, "h": 1.5}, "colors": ["red"]}],
                },
            )
        )

    def identify_converted_traits(p: GA4Provider) -> None:
        p.identify(
            identify(
                "user-1",
                "",
                {"opt_in": True, "opt_out": False, "tags": ["a", "b"], "geo": {"cc": "RS"}},
            )
        )
        step(p, 0, "after", "user-1", "client-1")

    def identify_then_track(p: GA4Provider) -> None:
        step(p, 0, "before", "user-1", "client-1")
        p.identify(identify("user-1", "", {"plan": "pro", "seats": 5, "none": None}))
        p.identify(identify("user-1", "", {"plan": "team"}))
        step(p, 1, "after", "user-1", "client-1")

    def identify_anonymous(p: GA4Provider) -> None:
        p.identify(identify("", "client-7", {"theme": "dark"}))
        step(p, 0, "themed", "", "client-7")

    def batch_by_user(p: GA4Provider) -> None:
        for i, anonymous_id in enumerate(
            ["client-a", "client-b", "client-a", "client-b", "client-a"]
        ):
            step(p, i, "step", "", anonymous_id)

    def batch(n: int) -> Send:
        def send(p: GA4Provider) -> None:
            for i in range(n):
                step(p, i, "step", "", "client-1")

        return send

    def app_stream(p: GA4Provider) -> None:
        p.track(
            track(
                "screen_view",
                {"screen_name": "Home"},
                user_id="user-1",
                anonymous_id="0123456789abcdef0123456789abcdef",
            )
        )

    def pc(c: GA4Config, **kw: Any) -> GA4Config:
        return replace(c, provider_config=replace(c.provider_config, **kw))

    return {
        "track_all_types": (same, track_all_types),
        "track_nested": (same, track_nested),
        "identify_converted_traits": (same, identify_converted_traits),
        "analytics_360": (
            lambda c: replace(c, analytics_360=True),
            lambda p: p.track(track("long_value", {"notes": ["n" * 150]})),
        ),
        "track_minimal": (same, ping),
        "page": (
            same,
            lambda p: p.page(
                page(
                    "Pricing",
                    {
                        "url": "https://shop.example/pricing?plan=pro",
                        "referrer": "https://example.com/",
                        "title": "Ignored for the name",
                        "path": "/pricing",
                    },
                )
            ),
        ),
        "page_unnamed": (same, lambda p: p.page(page(""))),
        "identify_then_track": (same, identify_then_track),
        "identify_anonymous": (same, identify_anonymous),
        "batch_by_user": (same, batch_by_user),
        "batch_size": (lambda c: pc(c, batch_size=2), batch(3)),
        "batch_max_events": (same, batch(MAX_EVENTS_PER_REQUEST + 1)),
        "app_stream": (
            lambda c: replace(c, measurement_id="", firebase_app_id="1:123:android:abc"),
            app_stream,
        ),
        "debug": (lambda c: replace(c, debug=True), ping),
        "proxy_with_path": (lambda c: pc(c, proxy_url=url + "/ga/"), ping),
    }


@pytest.fixture(scope="module")
def go_requests() -> dict[str, list[dict[str, Any]]]:
    recorded: dict[str, list[dict[str, Any]]] = json.loads(
        WIRE_REQUESTS.read_text(encoding="utf-8")
    )
    return recorded


def answer(request: Request) -> Reply:
    """Answers as GA4 does: the validation server with its messages, collection with 204."""
    if request.path.startswith("/debug/"):
        return Reply(200, b'{"validationMessages":[]}')
    return Reply(204)


def test_every_go_case_is_covered(go_requests: dict[str, list[dict[str, Any]]]) -> None:
    assert set(cases("http://x")) == set(go_requests)


@pytest.mark.parametrize("case", sorted(cases("http://x")))
def test_requests_match_go(
    server: Server, go_requests: dict[str, list[dict[str, Any]]], case: str
) -> None:
    server.handler = answer
    edit, send = cases(server.url)[case]
    config = GA4Config(
        api_key="secret-wire",
        measurement_id="G-WIRE",
        provider_config=ProviderConfig(
            batch_size=1000,
            flush_interval=3600,
            proxy_url=server.url,
            proxy_mode=ProxyMode.REVERSE_PROXY,
        ),
    )
    p = GA4Provider(edit(config))
    send(p)
    p.shutdown()

    want = go_requests[case]
    got = server.requests
    assert [f"{r.method} {r.path}" for r in got] == [f"{w['method']} {w['url']}" for w in want]
    for r, w in zip(got, want, strict=True):
        sent = {k.lower(): v for k, v in r.headers.items()}
        assert sent["content-type"] == w["headers"]["Content-Type"]
        assert r.body.decode() == w["body"]
