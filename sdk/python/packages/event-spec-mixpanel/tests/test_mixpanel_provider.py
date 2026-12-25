"""The Mixpanel provider against a real local HTTP server."""

from __future__ import annotations

import base64
import json
import threading
import time
import urllib.parse
from collections import deque
from dataclasses import dataclass, field, replace
from datetime import UTC, datetime
from typing import Any

import pytest
from event_spec_mixpanel import (
    EU_HOST,
    US_HOST,
    ConfigError,
    MixpanelApi,
    MixpanelConfig,
    MixpanelError,
    MixpanelProvider,
    MixpanelServiceAccount,
)
from event_spec_mixpanel.mapper import insert_id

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

TIME = datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC)
TOKEN = "token-secret-1"


@dataclass
class Script:
    """Replies in order, each a status and a raw body; without one, Mixpanel's answer on
    success."""

    replies: deque[tuple[int, bytes | None]] = field(default_factory=deque)
    lock: threading.Lock = field(default_factory=threading.Lock)

    def add(self, status: int = 200, body: bytes | None = None) -> Script:
        self.replies.append((status, body))
        return self

    def __call__(self, request: Request) -> Reply:
        with self.lock:
            status, body = self.replies.popleft() if self.replies else (200, None)
        headers = {"Location": "/elsewhere"} if 300 <= status < 400 else {}
        if body is None:
            if status != 200:
                body = b""
            elif path(request).endswith("/import"):
                body = b'{"code":200,"status":"OK"}'
            else:
                body = b'{"status":1,"error":null}'
        return Reply(status, body, headers)


def path(request: Request) -> str:
    return request.path.split("?", 1)[0]


def items(request: Request) -> list[dict[str, Any]]:
    """The events or updates a request carries."""
    body = request.body.decode()
    if request.headers.get("Content-Type") == "application/x-www-form-urlencoded":
        fields = urllib.parse.parse_qs(body)
        assert list(fields) == ["data"]
        body = fields["data"][0]
    out: list[dict[str, Any]] = json.loads(body)
    return out


def track(name: str) -> TrackMessage:
    return TrackMessage(
        message_id=f"m-{name}",
        timestamp=TIME,
        event_name=name,
        properties={},
        user_id="u1",
        anonymous_id="",
        context=MessageContext(),
    )


def identify(user_id: str = "u1") -> IdentifyMessage:
    return IdentifyMessage(
        message_id="m-i",
        timestamp=TIME,
        user_id=user_id,
        anonymous_id="",
        traits={},
        context=MessageContext(),
    )


def group(group_id: str = "g1", user_id: str = "") -> GroupMessage:
    return GroupMessage(
        message_id="m-g",
        timestamp=TIME,
        user_id=user_id,
        anonymous_id="",
        group_id=group_id,
        traits={},
        context=MessageContext(),
    )


def config(url: str, **kw: Any) -> MixpanelConfig:
    return MixpanelConfig(
        api_key=TOKEN,
        host=url,
        provider_config=ProviderConfig(
            flush_interval=3600,
            retry=RetryConfig(initial_backoff=0.001, max_backoff=0.001, jitter=False),
        ),
        **kw,
    )


def flush_error(p: MixpanelProvider) -> MixpanelError:
    with pytest.raises(MixpanelError) as info:
        p.flush()
    return info.value


ACCOUNT = MixpanelServiceAccount("sa", "sa-secret-1", "7")

# --- configuration -------------------------------------------------------------------------


@pytest.mark.parametrize(
    ("edit", "message"),
    [
        ({"api_key": ""}, "api_key is required"),
        ({"host": "api.mixpanel.com"}, "host: want an http or https URL"),
        ({"host": "https://mp.example?x=1"}, "host: want a URL without a query"),
        ({"host": "https://u:p@mp.example"}, "credentials don't go in the host"),
        ({"service_account": replace(ACCOUNT, username="")}, "the username is required"),
        ({"service_account": replace(ACCOUNT, secret="")}, "the secret is required"),
        ({"service_account": replace(ACCOUNT, project_id="")}, "the project ID is required"),
        (
            {"api": MixpanelApi.TRACK, "service_account": ACCOUNT},
            "service account: it authenticates /import; set api to MixpanelApi.IMPORT",
        ),
    ],
)
def test_rejects_an_invalid_configuration(edit: dict[str, Any], message: str) -> None:
    with pytest.raises(ConfigError) as info:
        MixpanelProvider(replace(MixpanelConfig(api_key="k"), **edit))
    assert message in str(info.value)
    assert "u:p" not in str(info.value)


def test_reports_its_capabilities() -> None:
    m = MixpanelProvider(MixpanelConfig(api_key="k")).metadata()
    assert m.name == "mixpanel"
    c = m.capabilities
    assert (c.track, c.identify, c.group, c.page, c.alias) == (True, True, True, False, False)


def test_redacts_the_secrets() -> None:
    cfg = MixpanelConfig(
        api_key=TOKEN,
        service_account=ACCOUNT,
        provider_config=ProviderConfig(
            proxy_url="https://user:proxy-pass@proxy.example", proxy_mode=ProxyMode.REVERSE_PROXY
        ),
    )
    for text in (repr(cfg), str(cfg), repr(MixpanelProvider(cfg)), repr(ACCOUNT), str(ACCOUNT)):
        for secret in (TOKEN, "sa-secret-1", "proxy-pass"):
            assert secret not in text, text
        assert "<redacted>" in text


def test_reads_the_token_and_the_secret_from_the_environment(
    server: Server, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setenv("MP_TOKEN", TOKEN)
    monkeypatch.setenv("MP_SECRET", "sa-secret-1")
    server.handler = Script()
    p = MixpanelProvider(
        replace(
            config(server.url),
            api_key="MP_TOKEN",
            service_account=replace(ACCOUNT, secret="MP_SECRET"),
            secret_type=SecretType.ENV_VAR,
        )
    )
    p.track(track("A"))
    p.identify(identify())
    p.flush()
    auth = "Basic " + base64.b64encode(b"sa:sa-secret-1").decode()
    assert server.requests[0].headers["Authorization"] == auth
    assert items(server.requests[1])[0]["$token"] == TOKEN


# --- sending -------------------------------------------------------------------------------


def test_page_and_alias_are_unsupported(server: Server) -> None:
    server.handler = Script()
    p = MixpanelProvider(config(server.url))
    with pytest.raises(UnsupportedOperationError):
        p.page(
            PageMessage(
                message_id="m",
                timestamp=TIME,
                user_id="u1",
                anonymous_id="",
                name="Home",
                properties={},
                context=MessageContext(),
            )
        )
    with pytest.raises(UnsupportedOperationError):
        p.alias(
            AliasMessage(
                message_id="m",
                timestamp=TIME,
                user_id="u1",
                previous_id="a",
                context=MessageContext(),
            )
        )
    p.flush()
    assert server.requests == []


def test_rejects_a_call_mixpanel_would_reject() -> None:
    p = MixpanelProvider(MixpanelConfig(api_key="k"))
    with pytest.raises(MixpanelError, match="identify needs a user ID"):
        p.identify(identify(""))
    with pytest.raises(MixpanelError, match="group needs a group ID"):
        p.group(group(""))
    with pytest.raises(MixpanelError, match="cannot be encoded as JSON"):
        p.track(replace(track("A"), properties={"nan": float("nan")}))


def test_track_api_sends_what_an_app_can_send(server: Server) -> None:
    server.handler = Script()
    p = MixpanelProvider(config(server.url))
    p.track(track("A"))
    p.identify(identify())
    p.flush()
    assert [r.path for r in server.requests] == ["/track?ip=1&verbose=1", "/engage?ip=1&verbose=1"]
    for r in server.requests:
        assert "Authorization" not in r.headers
        assert r.headers["Content-Type"] == "application/x-www-form-urlencoded"
    props = items(server.requests[0])[0]["properties"]
    assert props["token"] == TOKEN
    # /track places the event at the request's address.
    assert "ip" not in props


def test_a_service_account_means_the_import_api(server: Server) -> None:
    server.handler = Script()
    p = MixpanelProvider(config(server.url, service_account=ACCOUNT))
    p.track(track("A"))
    p.flush()
    assert [r.path for r in server.requests] == ["/import?strict=1&project_id=7"]
    r = server.requests[0]
    assert r.headers["Authorization"] == "Basic " + base64.b64encode(b"sa:sa-secret-1").decode()
    props = items(r)[0]["properties"]
    assert "token" not in props
    # /import would place the event at the server's address.
    assert props["ip"] == "0"


def test_import_api_authenticates_with_the_token(server: Server) -> None:
    server.handler = Script()
    p = MixpanelProvider(config(server.url, api=MixpanelApi.IMPORT))
    p.track(track("A"))
    p.flush()
    assert [r.path for r in server.requests] == ["/import?strict=1"]
    want = "Basic " + base64.b64encode(f"{TOKEN}:".encode()).decode()
    assert server.requests[0].headers["Authorization"] == want


def test_sends_through_a_reverse_proxy(server: Server) -> None:
    server.handler = Script()
    cfg = config(EU_HOST)
    cfg = replace(
        cfg,
        provider_config=replace(
            cfg.provider_config,
            proxy_url=server.url + "/mp",
            proxy_mode=ProxyMode.REVERSE_PROXY,
        ),
    )
    p = MixpanelProvider(cfg)
    p.track(track("A"))
    p.flush()
    assert [r.path for r in server.requests] == ["/mp/track?ip=1&verbose=1"]


def test_sends_every_request_to_a_custom_proxy(server: Server) -> None:
    server.handler = Script()
    cfg = config(US_HOST)
    cfg = replace(
        cfg,
        provider_config=replace(
            cfg.provider_config, proxy_url=server.url + "/collect", proxy_mode=ProxyMode.CUSTOM
        ),
    )
    p = MixpanelProvider(cfg)
    p.track(track("A"))
    p.identify(identify())
    p.flush()
    assert [path(r) for r in server.requests] == ["/collect", "/collect"]


def test_caps_batches_at_mixpanels_limit(server: Server) -> None:
    server.handler = Script()
    cfg = config(server.url)
    cfg = replace(cfg, provider_config=replace(cfg.provider_config, batch_size=5000))
    p = MixpanelProvider(cfg)
    for i in range(2001):
        p.track(track(str(i)))
    p.flush()
    assert [len(items(r)) for r in server.requests] == [2000, 1]


def test_retries_rate_limits_and_server_errors_with_the_same_body(server: Server) -> None:
    server.handler = Script().add(429).add(503)
    p = MixpanelProvider(config(server.url))
    p.track(track("A"))
    p.flush()
    assert len(server.requests) == 3
    assert len({r.body for r in server.requests}) == 1


@pytest.mark.parametrize(
    ("status", "message"),
    [
        (401, "HTTP 401: Mixpanel rejected the credentials"),
        (403, "HTTP 403: Mixpanel refused the request; check that host is the project's region"),
        (413, "HTTP 413: the request is too large; lower batch_size"),
        (302, "HTTP 302: redirects are not followed"),
        (400, "HTTP 400"),
    ],
)
def test_client_errors_fail_without_a_retry(server: Server, status: int, message: str) -> None:
    server.handler = Script().add(status)
    p = MixpanelProvider(config(server.url))
    p.track(track("A"))
    err = flush_error(p)
    assert f"events to {server.url}: {message}" in str(err)
    assert err.status == status
    assert TOKEN not in str(err)
    assert len(server.requests) == 1


def test_reports_the_events_the_import_api_rejected(server: Server) -> None:
    body = json.dumps(
        {
            "code": 400,
            "error": "some data points in the request failed validation",
            "failed_records": [
                {
                    "index": 0,
                    "$insert_id": "m-A",
                    "field": "properties.time",
                    "message": "'properties.time' is invalid",
                },
                {
                    "index": 2,
                    "$insert_id": "m-C",
                    "field": "properties.time",
                    "message": "'properties.time' is invalid",
                },
            ],
            "num_records_imported": 1,
            "status": "Bad Request",
        }
    ).encode()
    server.handler = Script().add(400, body)
    p = MixpanelProvider(config(server.url, api=MixpanelApi.IMPORT))
    for name in "ABC":
        p.track(track(name))
    assert str(flush_error(p)) == (
        "mixpanel: Mixpanel rejected 2 of 3 events: properties.time: 'properties.time' is invalid"
    )
    assert len(server.requests) == 1


@pytest.mark.parametrize(
    ("body", "message"),
    [
        (
            b'{"status":0,"error":"$set must be an object"}',
            "Mixpanel rejected the updates: $set must be an object",
        ),
        (b"0", "unexpected response; check that host is a Mixpanel API host"),
        (b"<html>", "unexpected response; check that host is a Mixpanel API host"),
    ],
)
def test_reports_what_the_profile_api_rejected(server: Server, body: bytes, message: str) -> None:
    server.handler = Script().add(200, body)
    p = MixpanelProvider(config(server.url))
    p.identify(identify())
    assert str(flush_error(p)) == f"mixpanel: user profiles to {server.url}: {message}"


def test_reports_what_the_track_and_group_apis_rejected(server: Server) -> None:
    server.handler = (
        Script()
        .add(200, b'{"status":0,"error":"event name is required"}')
        .add(200, b'{"status":0,"error":"bad"}')
    )
    p = MixpanelProvider(config(server.url))
    p.track(track("A"))
    assert str(flush_error(p)) == (
        f"mixpanel: events to {server.url}: Mixpanel rejected the events: event name is required"
    )
    p.group(group())
    assert str(flush_error(p)) == (
        f"mixpanel: group profiles to {server.url}: Mixpanel rejected the updates: bad"
    )


def test_sends_every_request_and_joins_the_errors(server: Server) -> None:
    server.handler = Script().add(401).add(200, b'{"status":0,"error":"bad"}')
    p = MixpanelProvider(config(server.url))
    p.track(track("A"))
    p.group(group())
    p.identify(identify())
    err = flush_error(p)
    assert str(err).startswith("mixpanel: 2 requests failed: ")
    assert "HTTP 401" in str(err)
    assert "rejected the updates: bad" in str(err)
    assert len(err.errors) == 2
    assert [path(r) for r in server.requests] == ["/track", "/engage", "/groups"]


def test_sends_on_the_flush_interval(server: Server) -> None:
    server.handler = Script()
    cfg = config(server.url)
    p = MixpanelProvider(
        replace(cfg, provider_config=replace(cfg.provider_config, flush_interval=0.05))
    )
    p.track(track("A"))
    deadline = time.monotonic() + 5
    while not server.requests and time.monotonic() < deadline:
        time.sleep(0.01)
    assert len(server.requests) == 1
    p.shutdown()


def test_flushes_on_shutdown(server: Server) -> None:
    server.handler = Script()
    p = MixpanelProvider(config(server.url))
    p.track(track("A"))
    time.sleep(0.02)
    assert server.requests == []
    p.shutdown()
    assert len(server.requests) == 1


def test_derives_insert_ids_as_the_other_sdks_do() -> None:
    assert insert_id("abc-123") == "abc-123"
    assert insert_id("NULL") != "NULL"
    assert insert_id("order:1") == insert_id("order:1") != "order:1"
    assert len(insert_id("")) == 36
    assert insert_id("") != insert_id("")
