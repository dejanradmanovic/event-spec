"""The requests match the Go provider's, bodies byte for byte.

The Go provider records its requests for the inputs below in
provider/generic-http/testdata/wire_bodies.json (provider/generic-http/wire_golden_test.go
builds the same inputs). Change both together.

Method, path, query, the contract's headers and bodies are compared; header names ignore
case, which urllib changes.
"""

from __future__ import annotations

import json
from collections.abc import Callable
from dataclasses import replace
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

import pytest
from event_spec_generic_http import (
    ClientAuth,
    Endpoints,
    GenericHttpConfig,
    GenericHttpProvider,
    GrantType,
    OAuth2,
)

from event_spec import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    PageMessage,
    ProviderConfig,
    RetryConfig,
    TrackMessage,
)
from tests.http_server import Reply, Request, Server

WIRE_REQUESTS = (
    Path(__file__).resolve().parents[5]
    / "provider"
    / "generic-http"
    / "testdata"
    / "wire_bodies.json"
)
WIRE_TIME = datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC)

# Headers every HTTP client sets on its own; the recording leaves Go's out.
CLIENT_HEADERS = {"host", "user-agent", "accept-encoding", "connection", "content-length"}

TOKEN_RESPONSE = (
    b'{"access_token":"access-1","token_type":"Bearer","expires_in":3600,'
    b'"refresh_token":"refresh-2"}'
)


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
        app={"name": "Shop", "build": "42"},
        device={"model": "Pixel 9"},
        os={"name": "Android", "version": "15"},
        network={"wifi": True},
        screen={"width": 1080, "height": 2400},
        locale="en-US",
        timezone="Europe/Belgrade",
        user_agent="UA/1.0",
        ip_address="1.2.3.4",
        extra={"session_id": "sess-abc", "flags": {"dark": True}},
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


def alias(message_id: str, user_id: str, previous_id: str, **kw: Any) -> AliasMessage:
    return AliasMessage(
        message_id=message_id,
        timestamp=WIRE_TIME,
        user_id=user_id,
        previous_id=previous_id,
        context=kw.get("context", MessageContext()),
    )


Send = Callable[[GenericHttpProvider], None]
Edit = Callable[[GenericHttpConfig], GenericHttpConfig]


def minimal(p: GenericHttpProvider) -> None:
    p.track(track("msg-2", "Session Started", anonymous_id="anon-1"))


def cases(url: str) -> dict[str, tuple[Edit, Send]]:
    def same(c: GenericHttpConfig) -> GenericHttpConfig:
        return c

    def batch(p: GenericHttpProvider) -> None:
        for i, name in enumerate(["First", "Second", "Third"]):
            p.track(
                track(
                    f"batch-{name}",
                    name,
                    timestamp=WIRE_TIME + timedelta(milliseconds=i),
                    properties={"index": i},
                    user_id="user-1",
                )
            )

    def several(p: GenericHttpProvider) -> None:
        p.alias(alias("msg-8", "u2", "u1"))
        minimal(p)
        p.identify(identify("msg-9", "u2"))

    def overridden(p: GenericHttpProvider) -> None:
        minimal(p)
        p.identify(identify("msg-10", "u1"))
        p.alias(alias("msg-11", "u2", "u1"))

    def single(p: GenericHttpProvider) -> None:
        minimal(p)
        p.track(track("msg-12", "Second", user_id="u1"))

    token_url = f"{url}/oauth/token"
    return {
        "track_all_types": (
            same,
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
        "track_minimal": (same, minimal),
        "track_batch": (same, batch),
        "identify": (
            same,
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
        "identify_no_traits": (same, lambda p: p.identify(identify("msg-4", "user-42"))),
        "group": (
            same,
            lambda p: p.group(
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
        ),
        "page": (
            same,
            lambda p: p.page(
                PageMessage(
                    message_id="msg-6",
                    timestamp=WIRE_TIME,
                    user_id="",
                    anonymous_id="anon-99",
                    name="Pricing",
                    properties={"path": "/pricing"},
                    context=MessageContext(),
                )
            ),
        ),
        "alias": (
            same,
            lambda p: p.alias(
                alias("msg-7", "user-new", "anon-old", context=MessageContext(locale="de-DE"))
            ),
        ),
        "flush_several_operations": (same, several),
        "endpoints_overridden": (
            lambda c: replace(
                c,
                base_url=f"{url}/api?tenant=acme",
                endpoints=Endpoints(track="/v1/track/custom", alias=f"{url}/elsewhere/merge?v=2"),
            ),
            overridden,
        ),
        "put_headers_api_key": (
            lambda c: replace(
                c, method="PUT", api_key="wire-key", headers={"X-Tenant": "acme", "X-Source": "web"}
            ),
            minimal,
        ),
        "single_event": (lambda c: replace(c, single_event=True), single),
        "oauth2_client_credentials": (
            lambda c: replace(
                c,
                auth=OAuth2(
                    token_url=token_url,
                    client_id="client-1",
                    client_secret="secret-1",
                    scopes=("events:write",),
                    params={"audience": "collector"},
                ),
            ),
            minimal,
        ),
        "oauth2_client_credentials_post": (
            lambda c: replace(
                c,
                auth=OAuth2(
                    token_url=token_url,
                    client_id="client-1",
                    client_secret="secret-1",
                    client_auth=ClientAuth.POST,
                ),
            ),
            minimal,
        ),
        "oauth2_refresh_token": (
            lambda c: replace(
                c,
                auth=OAuth2(
                    token_url=token_url,
                    grant_type=GrantType.REFRESH_TOKEN,
                    client_id="client-1",
                    refresh_token="refresh-1",
                ),
            ),
            minimal,
        ),
    }


@pytest.fixture(scope="module")
def go_requests() -> dict[str, list[dict[str, Any]]]:
    recorded: dict[str, list[dict[str, Any]]] = json.loads(
        WIRE_REQUESTS.read_text(encoding="utf-8")
    )
    return recorded


def answer(request: Request) -> Reply:
    if request.path == "/oauth/token":
        return Reply(200, TOKEN_RESPONSE, {"Content-Type": "application/json"})
    return Reply(200)


def test_every_go_case_is_covered(go_requests: dict[str, list[dict[str, Any]]]) -> None:
    assert set(cases("http://x")) == set(go_requests)


@pytest.mark.parametrize("case", sorted(cases("http://x")))
def test_requests_match_go(
    server: Server, go_requests: dict[str, list[dict[str, Any]]], case: str
) -> None:
    server.handler = answer
    edit, send = cases(server.url)[case]
    config = GenericHttpConfig(
        base_url=server.url,
        provider_config=ProviderConfig(
            batch_size=1000, flush_interval=3600, retry=RetryConfig(max_retries=0)
        ),
    )
    p = GenericHttpProvider(edit(config))
    send(p)
    p.shutdown()

    want = go_requests[case]
    got = server.requests
    assert [f"{r.method} {r.path}" for r in got] == [f"{w['method']} {w['url']}" for w in want]
    for r, w in zip(got, want, strict=True):
        headers = {k.lower(): v for k, v in r.headers.items() if k.lower() not in CLIENT_HEADERS}
        assert headers == {k.lower(): v for k, v in w["headers"].items()}
        assert r.body.decode() == w["body"]
