"""The requests match the Go provider's, bodies byte for byte.

The Go provider records its requests for the inputs below in
provider/mixpanel/testdata/wire_bodies.json (provider/mixpanel/wire_golden_test.go builds the
same inputs). Change both together.

Method, path and query, the Authorization and Content-Type headers, and bodies are compared;
header names ignore case, which urllib changes.
"""

from __future__ import annotations

import json
from collections.abc import Callable
from dataclasses import replace
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

import pytest
from event_spec_mixpanel import (
    MixpanelApi,
    MixpanelConfig,
    MixpanelProvider,
    MixpanelServiceAccount,
)

from event_spec import (
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    ProviderConfig,
    TrackMessage,
)
from tests.http_server import Reply, Request, Server

WIRE_REQUESTS = (
    Path(__file__).resolve().parents[5] / "provider" / "mixpanel" / "testdata" / "wire_bodies.json"
)
WIRE_TIME = datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC)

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
        "ip": "9.9.9.9",  # a property wins over the context's value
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


Edit = Callable[[MixpanelConfig], MixpanelConfig]
Send = Callable[[MixpanelProvider], None]


def cases(url: str) -> dict[str, tuple[Edit, Send]]:
    def none(c: MixpanelConfig) -> MixpanelConfig:
        return c

    def import_api(c: MixpanelConfig) -> MixpanelConfig:
        return replace(c, api=MixpanelApi.IMPORT)

    def track_all(p: MixpanelProvider) -> None:
        p.track(
            track(
                "msg-1",
                "Product Viewed",
                properties=wire_properties(),
                user_id="user-42",
                anonymous_id="anon-99",
                context=wire_context(),
            )
        )

    def minimal(p: MixpanelProvider) -> None:
        p.track(track("msg-2", "Session Started", anonymous_id="anon-1"))

    def signed_up(*ids: str) -> Send:
        def send(p: MixpanelProvider) -> None:
            for message_id in ids:
                p.track(track(message_id, "Signed Up", user_id="user-1"))

        return send

    def batch(p: MixpanelProvider) -> None:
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

    def calls_in_order(p: MixpanelProvider) -> None:
        p.identify(identify("msg-8", "u1", traits={"plan": "pro"}))
        minimal(p)
        p.group(group("msg-9", "acme", user_id="u1"))
        p.identify(identify("msg-10", "u2"))

    def host_with_path(p: MixpanelProvider) -> None:
        minimal(p)
        p.identify(identify("msg-11", "u1"))

    def import_calls_in_order(p: MixpanelProvider) -> None:
        p.identify(identify("msg-13", "u1", traits={"plan": "pro"}))
        minimal(p)
        p.group(group("msg-14", "acme", user_id="u1"))

    def service_account(p: MixpanelProvider) -> None:
        minimal(p)
        p.identify(identify("msg-12", "u1"))

    account = MixpanelServiceAccount("sa-user.mp-service-account", "sa-secret", "12345")
    return {
        "track_all_types": (none, track_all),
        "track_minimal": (none, minimal),
        "track_user_only": (none, signed_up("msg-3")),
        "track_uuid_message_id": (none, signed_up("0190F2A4-5B6C-4D7E-8F90-A1B2C3D4E5F6")),
        "track_derived_insert_id": (
            none,
            signed_up("order:2026/01/01#a-message-id-longer-than-36"),
        ),
        "track_insert_ids": (
            none,
            signed_up(
                "abcdefghijklmnopqrstuvwxyz0123456789",
                "abcdefghijklmnopqrstuvwxyz0123456789a",
                "order:1",
                "NULL",
            ),
        ),
        "track_batch": (none, batch),
        "identify": (
            none,
            lambda p: p.identify(
                identify(
                    "msg-4",
                    "user-42",
                    anonymous_id="anon-99",
                    traits={"plan": "pro", "seats": 5, "address": {"city": "Belgrade"}},
                    context=wire_context(),
                )
            ),
        ),
        "identify_no_traits": (none, lambda p: p.identify(identify("msg-5", "user-42"))),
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
        "group_without_user": (
            lambda c: replace(c, group_key="team"),
            lambda p: p.group(group("msg-7", "blue", anonymous_id="anon-1")),
        ),
        "calls_in_order": (none, calls_in_order),
        "batch_size": (
            lambda c: replace(c, provider_config=replace(c.provider_config, batch_size=2)),
            batch,
        ),
        "host_with_path": (lambda c: replace(c, host=url + "/mixpanel/"), host_with_path),
        "import_all_types": (import_api, track_all),
        "import_minimal": (import_api, minimal),
        "import_calls_in_order": (import_api, import_calls_in_order),
        # A service account means the import API.
        "service_account": (lambda c: replace(c, service_account=account), service_account),
    }


@pytest.fixture(scope="module")
def go_requests() -> dict[str, list[dict[str, Any]]]:
    recorded: dict[str, list[dict[str, Any]]] = json.loads(
        WIRE_REQUESTS.read_text(encoding="utf-8")
    )
    return recorded


def answer(request: Request) -> Reply:
    """Answers as Mixpanel does when it takes everything."""
    if request.path.split("?", 1)[0].endswith("/import"):
        return Reply(200, b'{"code":200,"status":"OK"}')
    return Reply(200, b'{"status":1,"error":null}')


def test_every_go_case_is_covered(go_requests: dict[str, list[dict[str, Any]]]) -> None:
    assert set(cases("http://x")) == set(go_requests)


@pytest.mark.parametrize("case", sorted(cases("http://x")))
def test_requests_match_go(
    server: Server, go_requests: dict[str, list[dict[str, Any]]], case: str
) -> None:
    server.handler = answer
    edit, send = cases(server.url)[case]
    config = MixpanelConfig(
        api_key="token-wire",
        host=server.url,
        provider_config=ProviderConfig(batch_size=1000, flush_interval=3600),
    )
    p = MixpanelProvider(edit(config))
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
