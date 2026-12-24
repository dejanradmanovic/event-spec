from __future__ import annotations

import json
import re
import threading
from collections import deque
from collections.abc import Callable
from dataclasses import dataclass, field
from datetime import UTC, datetime
from typing import Any

import pytest
from event_spec_posthog import (
    US_HOST,
    ConfigError,
    PostHogApi,
    PostHogConfig,
    PostHogError,
    PostHogProvider,
)
from event_spec_posthog.uuid5 import event_uuid

from event_spec import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    PageMessage,
    ProviderCapabilities,
    ProviderConfig,
    ProxyMode,
    RetryConfig,
    SecretType,
    TrackMessage,
)
from tests.http_server import Reply, Request, Server

TIME = datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC)
UUID = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")


@dataclass
class Script:
    """Replies in order. Each is a status and the result for each event of the batch in
    order ("retry", "drop:events_over_quota", …), events past the list being ok; or a raw
    body."""

    replies: deque[tuple[int, list[str], bytes | None]] = field(default_factory=deque)
    lock: threading.Lock = field(default_factory=threading.Lock)

    def add(
        self, status: int = 200, results: list[str] | None = None, body: bytes | None = None
    ) -> Script:
        self.replies.append((status, results or [], body))
        return self

    def __call__(self, request: Request) -> Reply:
        with self.lock:
            status, results, body = self.replies.popleft() if self.replies else (200, [], None)
        headers = {"Location": "/elsewhere"} if 300 <= status < 400 else {}
        if body is not None:
            return Reply(status, body, headers)
        if status != 200 or request.path.endswith("/batch/"):
            return Reply(status, b"", headers)
        out: dict[str, Any] = {}
        for i, e in enumerate(events(request)):
            parts = (results[i] if i < len(results) else "ok").split(":", 1)
            r: dict[str, str] = {"result": parts[0]}
            if len(parts) == 2:
                r["details"] = parts[1]
            out[e["uuid"]] = r
        return Reply(200, json.dumps({"results": out}).encode())


def events(request: Request) -> list[dict[str, Any]]:
    body: list[dict[str, Any]] = json.loads(request.body)["batch"]
    return body


def names(request: Request) -> str:
    return " ".join(e["event"] for e in events(request))


def header(request: Request, name: str) -> str | None:
    return {k.lower(): v for k, v in request.headers.items()}.get(name)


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


def config(server: Server, retries: int = 3, **kw: Any) -> PostHogConfig:
    pc = ProviderConfig(
        flush_interval=3600,
        retry=RetryConfig(max_retries=retries, initial_backoff=0.001, jitter=False),
        **kw.pop("provider", {}),
    )
    return PostHogConfig(api_key="phc_secret_key", host=server.url, provider_config=pc, **kw)


# --- configuration -------------------------------------------------------------------------


@pytest.mark.parametrize(
    ("api_key", "host", "message"),
    [
        ("", US_HOST, "api_key is required"),
        ("k", "us.i.posthog.com", "host: want an http or https URL"),
        ("k", "https://ph.example?x=1", "host: want a URL without a query"),
        ("k", "https://u:p@ph.example", "credentials don't go in the host"),
    ],
)
def test_rejects_an_invalid_configuration(api_key: str, host: str, message: str) -> None:
    with pytest.raises(ConfigError, match=re.escape(message)) as info:
        PostHogProvider(PostHogConfig(api_key=api_key, host=host))
    assert "u:p" not in str(info.value)


def test_reads_the_api_key_from_the_environment(
    server: Server, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setenv("POSTHOG_KEY", "phc_from_env")
    server.handler = Script()
    p = PostHogProvider(
        PostHogConfig(api_key="${POSTHOG_KEY}", host=server.url, secret_type=SecretType.ENV_VAR)
    )
    p.track(track("A"))
    p.flush()
    assert header(server.requests[0], "authorization") == "Bearer phc_from_env"


def test_reports_every_operation() -> None:
    m = PostHogProvider(PostHogConfig(api_key="k")).metadata()
    assert m.name == "posthog"
    assert m.capabilities == ProviderCapabilities(
        track=True, identify=True, group=True, page=True, alias=True
    )


def test_redacts_the_api_key_and_proxy_url() -> None:
    cfg = PostHogConfig(
        api_key="phc_secret_key",
        provider_config=ProviderConfig(
            proxy_url="https://user:proxy-pass@proxy.example", proxy_mode=ProxyMode.REVERSE_PROXY
        ),
    )
    for text in (repr(cfg), repr(PostHogProvider(cfg))):
        assert "phc_secret_key" not in text
        assert "proxy-pass" not in text
        assert "<redacted>" in text


# --- sending -------------------------------------------------------------------------------


def test_sends_to_the_default_host_through_a_reverse_proxy(server: Server) -> None:
    server.handler = Script()
    p = PostHogProvider(
        PostHogConfig(
            api_key="phc_secret_key",
            host=US_HOST,
            provider_config=ProviderConfig(
                flush_interval=3600,
                proxy_url=server.url + "/ph",
                proxy_mode=ProxyMode.REVERSE_PROXY,
            ),
        )
    )
    p.track(track("A"))
    p.flush()
    assert [r.path for r in server.requests] == ["/ph/i/v1/analytics/events"]
    assert header(server.requests[0], "authorization") == "Bearer phc_secret_key"


def test_sends_calls_in_order_in_one_batch(server: Server) -> None:
    server.handler = Script()
    p = PostHogProvider(config(server))
    mc = MessageContext()
    p.identify(IdentifyMessage("", TIME, "u1", "", {"plan": "pro"}, mc))
    p.track(track("A"))
    p.group(GroupMessage("", TIME, "u1", "", "acme", {}, mc))
    p.page(PageMessage("", TIME, "u1", "", "Home", {}, mc))
    p.alias(AliasMessage("", TIME, "u1", "anon", mc))
    p.flush()
    assert len(server.requests) == 1
    assert names(server.requests[0]) == "$identify A $groupidentify $pageview $create_alias"
    assert all(UUID.match(e["uuid"]) for e in events(server.requests[0]))


def test_rejects_a_call_posthog_would_drop() -> None:
    p = PostHogProvider(PostHogConfig(api_key="k"))
    mc = MessageContext()
    calls: list[tuple[Callable[[], None], str]] = [
        (lambda: p.track(TrackMessage("", TIME, "A", {}, "", "", mc)), "neither a user ID"),
        (lambda: p.page(PageMessage("", TIME, "", "", "Home", {}, mc)), "neither"),
        (lambda: p.identify(IdentifyMessage("", TIME, "", "anon", {}, mc)), "identify needs"),
        (lambda: p.group(GroupMessage("", TIME, "u1", "", "", {}, mc)), "group needs"),
        (lambda: p.alias(AliasMessage("", TIME, "u1", "", mc)), "alias needs"),
    ]
    for call, message in calls:
        with pytest.raises(PostHogError, match=message):
            call()


def test_rejects_a_value_json_cant_hold() -> None:
    p = PostHogProvider(PostHogConfig(api_key="k"))
    msg = TrackMessage("", TIME, "A", {"bad": float("nan")}, "u1", "", MessageContext())
    with pytest.raises(PostHogError, match=r"properties\.bad holds nan"):
        p.track(msg)


def test_retries_server_errors_with_the_same_request_id_and_uuids(server: Server) -> None:
    server.handler = Script().add(503).add(404)
    p = PostHogProvider(config(server))
    p.track(track("A"))
    p.flush()
    got = server.requests
    assert len(got) == 3
    for i, r in enumerate(got):
        assert header(r, "posthog-attempt") == str(i + 1)
        assert header(r, "posthog-request-id") == header(got[0], "posthog-request-id")
        assert events(r)[0]["uuid"] == events(got[0])[0]["uuid"]


def test_gives_each_batch_its_own_request_id(server: Server) -> None:
    server.handler = Script()
    p = PostHogProvider(config(server))
    for name in ("A", "B"):
        p.track(track(name))
        p.flush()
    a, b = server.requests
    assert header(a, "posthog-request-id") != header(b, "posthog-request-id")


@pytest.mark.parametrize(
    ("status", "message"),
    [
        (400, "HTTP 400"),
        (401, "HTTP 401: PostHog rejected the project API key"),
        (402, "HTTP 402: the PostHog project is over its billing quota"),
        (413, "HTTP 413: the request is too large"),
        (302, "HTTP 302: redirects are not followed"),
    ],
)
def test_client_errors_fail_without_a_retry(server: Server, status: int, message: str) -> None:
    server.handler = Script().add(status)
    p = PostHogProvider(config(server))
    p.track(track("A"))
    with pytest.raises(PostHogError, match=re.escape(message)) as info:
        p.flush()
    assert info.value.status == status
    assert "phc_secret_key" not in str(info.value)
    assert len(server.requests) == 1


def test_resends_only_the_events_to_retry(server: Server) -> None:
    server.handler = Script().add(results=["ok", "retry:not_persisted", "ok"])
    p = PostHogProvider(config(server))
    for name in ("A", "B", "C"):
        p.track(track(name))
    p.flush()
    first, second = server.requests
    assert names(second) == "B"
    assert header(second, "posthog-request-id") == header(first, "posthog-request-id")
    assert header(second, "posthog-attempt") == "2"


def test_reports_dropped_events(server: Server) -> None:
    server.handler = Script().add(
        results=["drop:events_over_quota", "ok", "warning:person_processing_disabled"]
    )
    p = PostHogProvider(config(server))
    for name in ("A", "B", "C"):
        p.track(track(name))
    with pytest.raises(PostHogError, match=r"dropped 1 of 3 events: events_over_quota$"):
        p.flush()
    assert len(server.requests) == 1


def test_gives_up_on_events_still_to_retry(server: Server) -> None:
    script = Script()
    for _ in range(5):
        script.add(results=["retry"])
    server.handler = script
    p = PostHogProvider(config(server, retries=2))
    p.track(track("A"))
    with pytest.raises(PostHogError, match="1 events were still not stored after 3 attempts"):
        p.flush()
    assert len(server.requests) == 3


def test_a_success_without_results_fails(server: Server) -> None:
    server.handler = Script().add(body=b'{"status":1}')
    p = PostHogProvider(config(server))
    p.track(track("A"))
    with pytest.raises(PostHogError, match="no per-event results"):
        p.flush()
    assert len(server.requests) == 1


def test_legacy_batch_sends_the_key_in_the_body(server: Server) -> None:
    server.handler = Script().add(200).add(503)
    p = PostHogProvider(config(server, api=PostHogApi.BATCH))
    p.track(track("A"))
    p.flush()
    p.track(track("B"))
    p.flush()
    got = server.requests
    assert len(got) == 3
    assert got[0].path == "/batch/"
    assert header(got[0], "authorization") is None
    assert b'"api_key":"phc_secret_key"' in got[0].body


def test_derives_event_uuids_as_the_other_sdks_do() -> None:
    assert (
        event_uuid("ABCDEF01-2345-6789-ABCD-EF0123456789") == "abcdef01-2345-6789-abcd-ef0123456789"
    )
    assert event_uuid("msg-1") == "688f4877-4ce3-5a23-9833-f56cc57e134a"
    random = event_uuid("")
    assert UUID.match(random)
    assert random != event_uuid("")
