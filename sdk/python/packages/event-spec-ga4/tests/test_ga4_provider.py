"""The GA4 provider against a real local HTTP server."""

from __future__ import annotations

import json
import math
import threading
from collections import deque
from dataclasses import dataclass, field, replace
from datetime import UTC, datetime
from decimal import Decimal
from typing import Any

import pytest
from event_spec_ga4 import MAX_REQUEST_BYTES, ConfigError, GA4Config, GA4Error, GA4Provider, Region
from event_spec_ga4.mapper import encode
from event_spec_ga4.provider import Users

from event_spec import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    PageMessage,
    ProviderConfig,
    ProxyMode,
    RetryConfig,
    SecretType,
    TrackMessage,
    UnsupportedOperationError,
)
from tests.http_server import Reply, Request, Server

SECRET = "api-secret-1"
WHEN = datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC)


@dataclass
class Script:
    """Answers with the queued replies in order, then with 204."""

    replies: deque[Reply] = field(default_factory=deque)
    lock: threading.Lock = field(default_factory=threading.Lock)

    def add(self, *replies: Reply | int) -> Script:
        self.replies.extend(r if isinstance(r, Reply) else Reply(r) for r in replies)
        return self

    def __call__(self, request: Request) -> Reply:
        with self.lock:
            reply = self.replies.popleft() if self.replies else Reply(204)
        if 300 <= reply.status < 400:
            reply = replace(reply, headers={"Location": "/elsewhere"})
        return reply


def config(url: str, **kw: Any) -> GA4Config:
    pc: dict[str, Any] = {
        "flush_interval": 3600,
        "proxy_url": url,
        "proxy_mode": ProxyMode.REVERSE_PROXY,
        "retry": RetryConfig(initial_backoff=0.001, max_backoff=0.001, jitter=False),
    }
    pc.update(kw.pop("pc", {}))
    return GA4Config(
        api_key=SECRET, measurement_id="G-TEST", provider_config=ProviderConfig(**pc), **kw
    )


def track(name: str = "ok", props: dict[str, Any] | None = None, **kw: Any) -> TrackMessage:
    fields: dict[str, Any] = {
        "message_id": "m",
        "timestamp": WHEN,
        "event_name": name,
        "properties": props or {},
        "user_id": "",
        "anonymous_id": "client-1",
        "context": MessageContext(),
    }
    return TrackMessage(**{**fields, **kw})


def identify(traits: dict[str, Any], user_id: str = "u", anonymous_id: str = "") -> IdentifyMessage:
    return IdentifyMessage(
        message_id="m",
        timestamp=WHEN,
        user_id=user_id,
        anonymous_id=anonymous_id,
        traits=traits,
        context=MessageContext(),
    )


def body(r: Request) -> dict[str, Any]:
    parsed: dict[str, Any] = json.loads(r.body)
    return parsed


def params(r: Request) -> dict[str, Any]:
    p: dict[str, Any] = body(r)["events"][0].get("params", {})
    return p


def flush_error(p: GA4Provider) -> GA4Error:
    with pytest.raises(GA4Error) as info:
        p.flush()
    return info.value


# --- configuration -------------------------------------------------------------------------


@pytest.mark.parametrize(
    ("edit", "message"),
    [
        ({"api_key": ""}, "api_key is required"),
        ({"measurement_id": ""}, "measurement_id (a web data stream) or firebase_app_id"),
        ({"firebase_app_id": "1:2:android:3"}, "not both"),
        ({"region": "us"}, "region 'us': want 'global' or 'eu'"),
    ],
)
def test_rejects_an_invalid_configuration(edit: dict[str, Any], message: str) -> None:
    with pytest.raises(ConfigError) as info:
        GA4Provider(replace(config("http://x"), **edit))
    assert message in str(info.value)


def test_redacts_the_secret_and_the_proxy_url() -> None:
    c = config("https://u:pw@proxy.example")
    for s in (repr(c), repr(GA4Provider(c))):
        assert "measurement_id='G-TEST'" in s
        assert SECRET not in s
        assert "pw@" not in s


def test_reports_its_capabilities() -> None:
    m = GA4Provider(config("http://x")).metadata()
    assert m.name == "ga4"
    c = m.capabilities
    assert (c.track, c.identify, c.group, c.page, c.alias) == (True, True, False, True, False)
    off = GA4Provider(config("http://x", disable_identify_user_properties=True))
    assert not off.metadata().capabilities.identify


def test_reads_the_secret_from_the_environment(
    server: Server, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setenv("GA4_API_SECRET", "from-env")
    server.handler = Script()
    p = GA4Provider(
        replace(config(server.url), api_key="GA4_API_SECRET", secret_type=SecretType.ENV_VAR)
    )
    p.track(track())
    p.flush()
    assert "api_secret=from-env&" in server.requests[0].path


# --- endpoint -------------------------------------------------------------------------------


def test_sends_to_the_stream_and_merges_a_proxy_query(server: Server) -> None:
    server.handler = Script()
    p = GA4Provider(config(server.url))
    p.track(track())
    p.flush()
    custom = GA4Provider(
        config(
            server.url,
            region=Region.EU,
            pc={"proxy_mode": ProxyMode.CUSTOM, "proxy_url": f"{server.url}/collect?k=v"},
        )
    )
    custom.track(track())
    custom.flush()
    assert [r.path for r in server.requests] == [
        "/mp/collect?api_secret=api-secret-1&measurement_id=G-TEST",
        "/collect?api_secret=api-secret-1&k=v&measurement_id=G-TEST",
    ]


def test_escapes_the_query_as_go_does(server: Server) -> None:
    server.handler = Script()
    p = GA4Provider(
        replace(config(server.url), api_key="a b/c", measurement_id="", firebase_app_id="1:2:ios:3")
    )
    p.track(track())
    p.flush()
    assert (
        server.requests[0].path == "/mp/collect?api_secret=a+b%2Fc&firebase_app_id=1%3A2%3Aios%3A3"
    )


def test_raises_for_unsupported_operations() -> None:
    p = GA4Provider(config("http://x"))
    with pytest.raises(UnsupportedOperationError):
        p.group(
            GroupMessage(
                message_id="m",
                timestamp=WHEN,
                user_id="u",
                anonymous_id="",
                group_id="g",
                traits={},
                context=MessageContext(),
            )
        )
    with pytest.raises(UnsupportedOperationError):
        p.alias(
            AliasMessage(
                message_id="m",
                timestamp=WHEN,
                user_id="u",
                previous_id="p",
                context=MessageContext(),
            )
        )
    off = GA4Provider(config("http://x", disable_identify_user_properties=True))
    with pytest.raises(UnsupportedOperationError):
        off.identify(identify({"a": 1}))


# --- what GA4 drops ---------------------------------------------------------------------------


@pytest.mark.parametrize(
    ("msg", "message"),
    [
        (track("a" * 41), "is 41 characters; GA4 takes at most 40"),
        (track("1abc"), "must start with a letter"),
        (track("session_start"), "is reserved by GA4"),
        (track("screen_view"), "only allowed for app data streams"),
        (track("ok", {"ga_x": 1}), '"ga_x" is reserved'),
        (track("ok", {"firebase_conversion": 1}), "is reserved"),
        (track("ok", {f"p{i}": i for i in range(26)}), "has 26 parameters; GA4 takes at most 25"),
        (track("ok", {"n": math.nan}), "is not a finite number"),
        (track("ok", {"d": Decimal("NaN")}), "is not a finite number"),
        (track("ok", {"d": WHEN}), "is a datetime; GA4 takes strings, numbers and booleans"),
        (
            track("ok", {"o": {"a": "x" * 100}}),
            'parameter "o" is 108 characters as JSON; GA4 takes at most 100',
        ),
        (track("ok", {"o": {"n": math.inf}}), "can't be sent as JSON"),
        (track("ok", {"o": {"n": object()}}), "can't be sent as JSON"),
        (track("ok", {"items": {"a": 1}}), "items parameter is an object"),
        (track("ok", {"items": [1.5]}), "items[0] is a number"),
        (track("ok", {"items": [{"a": ["x" * 100]}]}), "items[0].a is 104 characters as JSON"),
        (track("ok", anonymous_id=""), "needs one as the client_id"),
        (
            track("ok", {f"p{i}": "x" * (MAX_REQUEST_BYTES // 25) for i in range(25)}),
            "a GA4 request must be under 130 kB",
        ),
    ],
)
def test_rejects_what_ga4_drops(msg: TrackMessage, message: str) -> None:
    with pytest.raises(GA4Error) as info:
        GA4Provider(config("http://x")).track(msg)
    assert message in str(info.value)


def test_names_the_app_instance_id_for_an_app_stream() -> None:
    p = GA4Provider(replace(config("http://x"), measurement_id="", firebase_app_id="1:2:android:3"))
    with pytest.raises(GA4Error, match="needs one as the app_instance_id"):
        p.track(track(anonymous_id=""))


@pytest.mark.parametrize(
    ("traits", "message"),
    [
        ({"a" * 25: 1}, "is 25 characters; GA4 takes at most 24"),
        ({"user_id": "x"}, "is reserved by GA4"),
        ({"google_x": "x"}, "is reserved by GA4"),
        ({"plan": "x" * 37}, '"plan" is 37 characters; GA4 takes at most 36'),
        ({"address": {"city": "x" * 30}}, '"address" is 41 characters'),
        ({"at": WHEN}, "is a datetime; GA4 takes a string or a number"),
        ({f"t{i}": i for i in range(26)}, "has 26 user properties"),
    ],
)
def test_rejects_traits_ga4_drops(traits: dict[str, Any], message: str) -> None:
    with pytest.raises(GA4Error) as info:
        GA4Provider(config("http://x")).identify(identify(traits))
    assert message in str(info.value)


def test_rejects_an_identify_without_ids() -> None:
    with pytest.raises(GA4Error, match="neither a user ID nor an anonymous ID"):
        GA4Provider(config("http://x")).identify(identify({}, user_id=""))


# --- what is sent -----------------------------------------------------------------------------


def test_sends_nested_values_as_json(server: Server) -> None:
    server.handler = Script()
    p = GA4Provider(config(server.url))
    p.identify(identify({"opt_in": True, "tags": ("a", "b"), "plan": "pro"}, "", "client-1"))
    p.track(
        track(
            "checkout",
            {
                "address": {"zip": "11000", "city": "Belgrade", "html": "<&>"},
                "when": {"at": datetime(2026, 1, 1, tzinfo=UTC)},
                "optional": {"x": None, "y": 2, "d": Decimal("1.50")},
                "items": [{"item_id": "a", "dims": {"w": 2, "h": 1}}],
            },
        )
    )
    p.flush()
    [r] = server.requests
    got = params(r)
    assert got["address"] == '{"city":"Belgrade","html":"<&>","zip":"11000"}'
    assert got["when"] == '{"at":"2026-01-01T00:00:00.000Z"}'
    assert got["optional"] == '{"d":1.50,"x":null,"y":2}'
    assert got["items"][0]["dims"] == '{"h":1,"w":2}'
    assert body(r)["user_properties"] == {
        "opt_in": {"value": "true"},
        "plan": {"value": "pro"},
        "tags": {"value": '["a","b"]'},
    }


def test_allows_longer_json_for_360(server: Server) -> None:
    server.handler = Script()
    long = {"o": {"a": "x" * 200}}
    with pytest.raises(GA4Error):
        GA4Provider(config(server.url)).track(track("ok", long))
    p360 = GA4Provider(config(server.url, analytics_360=True))
    p360.track(track("ok", long))
    with pytest.raises(GA4Error, match="at most 500"):
        p360.track(track("ok", {"o": {"a": "x" * 500}}))
    p360.flush()
    assert len(params(server.requests[0])["o"]) == 208


@pytest.mark.parametrize(
    ("value", "want"),
    [
        (3.0, "3"),
        (1e21, "1e+21"),
        (1e20, "100000000000000000000"),
        (1e-7, "1e-7"),
        (1.5e-7, "1.5e-7"),
        (1e-6, "0.000001"),
        (-2.5e22, "-2.5e+22"),
        (0.1, "0.1"),
        (-0.0, "-0"),
        (9007199254740993, "9007199254740993"),
        (123.456, "123.456"),
        ("a\u2028\x01\b\f", '"a\\u2028\\u0001\\b\\f"'),
    ],
)
def test_writes_json_as_go_does(value: object, want: str) -> None:
    assert encode(value) == want


def test_sends_the_ip_address_as_ip_override(server: Server) -> None:
    server.handler = Script()
    p = GA4Provider(config(server.url))
    p.track(track(context=MessageContext(ip_address="9.9.9.9")))
    p.flush()
    assert body(server.requests[0])["ip_override"] == "9.9.9.9"


def test_sends_traits_only_with_later_events(server: Server) -> None:
    server.handler = Script()
    p = GA4Provider(config(server.url))
    p.track(track("before", user_id="u"))
    p.identify(identify({"plan": "pro"}))
    p.track(track("after", user_id="u"))
    p.flush()
    assert [body(r).get("user_properties") for r in server.requests] == [
        None,
        {"plan": {"value": "pro"}},
    ]


# --- delivery ---------------------------------------------------------------------------------


def test_retries_throttling_and_server_errors(server: Server) -> None:
    server.handler = Script().add(429, 500, 503)
    p = GA4Provider(config(server.url))
    p.track(track())
    p.flush()
    assert len(server.requests) == 4
    assert len(set(server.bodies)) == 1


def test_fails_other_4xx_without_retrying(server: Server) -> None:
    server.handler = Script().add(400)
    p = GA4Provider(config(server.url))
    p.track(track())
    err = flush_error(p)
    assert str(err) == "ga4: 1 event to www.google-analytics.com: HTTP 400"
    assert err.status == 400
    assert len(server.requests) == 1


def test_does_not_follow_redirects(server: Server) -> None:
    server.handler = Script().add(302)
    p = GA4Provider(config(server.url))
    p.track(track())
    assert "HTTP 302: redirects are not followed" in str(flush_error(p))
    assert len(server.requests) == 1


def test_keeps_the_secret_out_of_a_network_error() -> None:
    p = GA4Provider(config("http://127.0.0.1:1", pc={"retry": RetryConfig(max_retries=0)}))
    p.track(track())
    message = str(flush_error(p))
    assert "request failed" in message
    assert SECRET not in message


def test_fails_on_validation_messages_in_debug_mode(server: Server) -> None:
    server.handler = Script().add(
        Reply(
            200,
            b'{"validationMessages":[{"fieldPath":"events[0].name","description":"bad",'
            b'"validationCode":"NAME_INVALID"}]}',
        )
    )
    p = GA4Provider(config(server.url, debug=True))
    p.track(track())
    assert "the validation server reports events[0].name: NAME_INVALID: bad" in str(flush_error(p))
    assert server.requests[0].path.startswith("/debug/mp/collect?")


def test_attempts_every_request_of_a_flush(server: Server) -> None:
    server.handler = Script().add(400, 400)
    p = GA4Provider(config(server.url))
    p.track(track("a", anonymous_id="c1"))
    p.track(track("b", anonymous_id="c2"))
    err = flush_error(p)
    assert str(err).startswith("ga4: 2 requests failed")
    assert len(err.errors) == 2
    assert len(server.requests) == 2


def test_sends_a_page_as_page_view(server: Server) -> None:
    server.handler = Script()
    p = GA4Provider(config(server.url))
    p.page(
        PageMessage(
            message_id="m",
            timestamp=WHEN,
            user_id="",
            anonymous_id="client-1",
            name="",
            properties={"title": "T", "page_title": "replaced", "url": "https://x/"},
            context=MessageContext(),
        )
    )
    p.flush()
    event = body(server.requests[0])["events"][0]
    assert event["name"] == "page_view"
    assert event["params"] == {"page_title": "T", "page_location": "https://x/"}


def test_forgets_the_user_seen_longest_ago() -> None:
    u = Users(2)
    u.merge("a", {"x": 1})
    u.merge("b", {"x": 2})
    u.get("a")
    u.merge("c", {"x": 3})
    assert u.get("b") is None
    assert u.get("a") == {"x": 1}
    assert len(u) == 2
