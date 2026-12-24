"""The requests match the Go provider's, bodies byte for byte.

The Go provider records its requests for the inputs below in
provider/posthog/testdata/wire_bodies.json (provider/posthog/wire_golden_test.go builds the
same inputs). Change both together.

Method, path, the PostHog headers and bodies are compared; header names ignore case, which
urllib changes. PostHog-Request-Id is recorded as <uuid>, and User-Agent and PostHog-Sdk-Info
as <sdk>.
"""

from __future__ import annotations

import json
import re
from collections.abc import Callable
from dataclasses import replace
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

import pytest
from event_spec_posthog import PostHogApi, PostHogConfig, PostHogProvider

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
    Path(__file__).resolve().parents[5] / "provider" / "posthog" / "testdata" / "wire_bodies.json"
)
WIRE_TIME = datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC)
WIRE_NOW = datetime(2026, 1, 1, 12, 0, 5, tzinfo=UTC)

# The headers the contract sets; the rest are the HTTP client's own.
WIRE_HEADERS = (
    "authorization",
    "content-type",
    "user-agent",
    "posthog-sdk-info",
    "posthog-request-id",
    "posthog-attempt",
    "posthog-request-timestamp",
)
UUID = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")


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
        "$ip": "9.9.9.9",  # a property wins over the context's value
    }


def wire_context() -> MessageContext:
    return MessageContext(
        library={"name": "event-spec", "version": "1.0.0"},
        app={
            "name": "Shop",
            "version": "2.1.0",
            "build": "42",
            "namespace": "com.example.shop",
            "unmapped": "x",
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
            "session_id": "sess-abc",
            "string": "context must not override a property",
            "flags": {"dark": True},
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


def identify(message_id: str, user_id: str, **kw: Any) -> IdentifyMessage:
    fields: dict[str, Any] = {
        "timestamp": WIRE_TIME,
        "anonymous_id": "",
        "traits": {},
        "context": MessageContext(),
    }
    fields.update(kw)
    return IdentifyMessage(message_id=message_id, user_id=user_id, **fields)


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


def alias(message_id: str, user_id: str, previous_id: str, **kw: Any) -> AliasMessage:
    return AliasMessage(
        message_id=message_id,
        timestamp=WIRE_TIME,
        user_id=user_id,
        previous_id=previous_id,
        context=kw.get("context", MessageContext()),
    )


Edit = Callable[[PostHogConfig], PostHogConfig]
Send = Callable[[PostHogProvider], None]


def cases(url: str) -> dict[str, tuple[Edit, Send]]:
    def none(c: PostHogConfig) -> PostHogConfig:
        return c

    def minimal(p: PostHogProvider) -> None:
        p.track(track("msg-2", "Session Started", anonymous_id="anon-1"))

    def batch(p: PostHogProvider) -> None:
        for i, name in enumerate(["First", "Second", "Third"]):
            p.track(
                track(
                    f"batch-{name}",
                    name,
                    properties={"index": i},
                    user_id="user-1",
                    timestamp=WIRE_TIME + timedelta(milliseconds=i),
                )
            )

    def calls_in_order(p: PostHogProvider) -> None:
        p.alias(alias("msg-9", "u2", "u1"))
        minimal(p)
        p.identify(identify("msg-10", "u2"))

    def legacy(p: PostHogProvider) -> None:
        minimal(p)
        p.identify(identify("msg-11", "u1", traits={"plan": "pro"}))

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
        "track_uuid_message_id": (
            none,
            lambda p: p.track(
                track("0190F2A4-5B6C-4D7E-8F90-A1B2C3D4E5F6", "Signed Up", user_id="user-1")
            ),
        ),
        "track_batch": (none, batch),
        "identify": (
            none,
            lambda p: p.identify(
                identify(
                    "msg-3",
                    "user-42",
                    anonymous_id="anon-99",
                    traits={"plan": "pro", "seats": 5},
                    context=wire_context(),
                )
            ),
        ),
        "identify_no_traits": (none, lambda p: p.identify(identify("msg-4", "user-42"))),
        "group": (
            none,
            lambda p: p.group(
                group(
                    "msg-5",
                    "acme-corp",
                    user_id="user-42",
                    traits={"industry": "retail", "employees": 250},
                )
            ),
        ),
        "group_without_user": (
            lambda c: replace(c, group_type="team"),
            lambda p: p.group(group("msg-6", "blue")),
        ),
        "page": (
            none,
            lambda p: p.page(
                PageMessage(
                    message_id="msg-7",
                    timestamp=WIRE_TIME,
                    user_id="",
                    anonymous_id="anon-99",
                    name="Pricing",
                    properties={
                        "url": "https://shop.example/pricing?plan=pro",
                        "path": "/pricing",
                        "title": "Pricing",
                    },
                    context=MessageContext(),
                )
            ),
        ),
        "alias": (
            none,
            lambda p: p.alias(
                alias("msg-8", "user-new", "anon-old", context=MessageContext(locale="de-DE"))
            ),
        ),
        "calls_in_order": (none, calls_in_order),
        "batch_size": (
            lambda c: replace(c, provider_config=replace(c.provider_config, batch_size=2)),
            batch,
        ),
        "host_with_path": (lambda c: replace(c, host=url + "/ingest/"), minimal),
        "legacy_batch": (lambda c: replace(c, api=PostHogApi.BATCH), legacy),
    }


@pytest.fixture(scope="module")
def go_requests() -> dict[str, list[dict[str, Any]]]:
    recorded: dict[str, list[dict[str, Any]]] = json.loads(
        WIRE_REQUESTS.read_text(encoding="utf-8")
    )
    return recorded


def answer(request: Request) -> Reply:
    """Answers capture v1 with "ok" for every event, and the legacy endpoint as PostHog
    does."""
    if request.path.endswith("/batch/"):
        return Reply(200, b'{"status":1}')
    events = json.loads(request.body)["batch"]
    results = {e["uuid"]: {"result": "ok"} for e in events}
    return Reply(200, json.dumps({"results": results}).encode())


def test_every_go_case_is_covered(go_requests: dict[str, list[dict[str, Any]]]) -> None:
    assert set(cases("http://x")) == set(go_requests)


@pytest.mark.parametrize("case", sorted(cases("http://x")))
def test_requests_match_go(
    server: Server, go_requests: dict[str, list[dict[str, Any]]], case: str
) -> None:
    server.handler = answer
    edit, send = cases(server.url)[case]
    config = PostHogConfig(
        api_key="phc_wire",
        host=server.url,
        provider_config=ProviderConfig(batch_size=1000, flush_interval=3600),
    )
    p = PostHogProvider(edit(config), now=lambda: WIRE_NOW)
    send(p)
    p.shutdown()

    want = go_requests[case]
    got = server.requests
    assert [f"{r.method} {r.path}" for r in got] == [f"{w['method']} {w['url']}" for w in want]
    for r, w in zip(got, want, strict=True):
        sent = {k.lower(): v for k, v in r.headers.items()}
        headers: dict[str, str] = {}
        for name in WIRE_HEADERS:
            if name not in sent:
                continue
            value = sent[name]
            if name == "posthog-request-id":
                assert UUID.match(value), value
                value = "<uuid>"
            elif name in ("user-agent", "posthog-sdk-info"):
                assert value == "event-spec-python/0.1.0"
                value = "<sdk>"
            headers[name] = value
        assert headers == {k.lower(): v for k, v in w["headers"].items()}
        assert r.body.decode() == w["body"]
