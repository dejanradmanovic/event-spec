"""The Segment provider against a real local HTTP server."""

from __future__ import annotations

import base64
import json
import re
import threading
import time
from collections import deque
from dataclasses import dataclass, field, replace
from datetime import UTC, datetime
from typing import Any

import pytest
from event_spec_segment import (
    EU_HOST,
    MAX_MESSAGE_BYTES,
    MAX_REQUEST_BYTES,
    US_HOST,
    ConfigError,
    SegmentConfig,
    SegmentError,
    SegmentProvider,
)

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
)
from tests.http_server import Reply, Request, Server

TIME = datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC)
WRITE_KEY = "write-key-secret-1"

# The length of a sized() message with an empty "s" property.
_BASE = len(
    '{"type":"track","messageId":"m-00","timestamp":"2026-01-01T12:00:00.123Z",'
    '"userId":"u1","event":"A","properties":{"s":""},"context":{}}'
)
# 17 messages of 29,408 bytes, with the commas between them and the body around them, make
# exactly MAX_REQUEST_BYTES.
FILL = 29_408
PER_REQUEST = 17


@dataclass
class Script:
    """Answers with the queued statuses in order, then with success."""

    statuses: deque[int] = field(default_factory=deque)
    lock: threading.Lock = field(default_factory=threading.Lock)

    def add(self, *statuses: int) -> Script:
        self.statuses.extend(statuses)
        return self

    def __call__(self, request: Request) -> Reply:
        with self.lock:
            status = self.statuses.popleft() if self.statuses else 200
        headers = {"Location": "/elsewhere"} if 300 <= status < 400 else {}
        return Reply(status, b'{"success":true}' if status == 200 else b"", headers)


def batch(request: Request) -> list[dict[str, Any]]:
    """The messages a request carries."""
    out: list[dict[str, Any]] = json.loads(request.body)["batch"]
    return out


def track(name: str = "A", **kw: Any) -> TrackMessage:
    fields: dict[str, Any] = {
        "message_id": f"m-{name}",
        "timestamp": TIME,
        "event_name": name,
        "properties": {},
        "user_id": "u1",
        "anonymous_id": "",
        "context": MessageContext(),
    }
    fields.update(kw)
    return TrackMessage(**fields)


def sized(i: int, size: int) -> TrackMessage:
    """A track call whose message is exactly ``size`` bytes as JSON."""
    return track("A", message_id=f"m-{i:02d}", properties={"s": "x" * (size - _BASE)})


def identify(**kw: Any) -> IdentifyMessage:
    fields: dict[str, Any] = {
        "message_id": "m-i",
        "timestamp": TIME,
        "user_id": "u1",
        "anonymous_id": "",
        "traits": {},
        "context": MessageContext(),
    }
    fields.update(kw)
    return IdentifyMessage(**fields)


def group(**kw: Any) -> GroupMessage:
    fields: dict[str, Any] = {
        "message_id": "m-g",
        "timestamp": TIME,
        "user_id": "u1",
        "anonymous_id": "",
        "group_id": "g1",
        "traits": {},
        "context": MessageContext(),
    }
    fields.update(kw)
    return GroupMessage(**fields)


def page(**kw: Any) -> PageMessage:
    fields: dict[str, Any] = {
        "message_id": "m-p",
        "timestamp": TIME,
        "user_id": "u1",
        "anonymous_id": "",
        "name": "Home",
        "properties": {},
        "context": MessageContext(),
    }
    fields.update(kw)
    return PageMessage(**fields)


def alias(**kw: Any) -> AliasMessage:
    fields: dict[str, Any] = {
        "message_id": "m-a",
        "timestamp": TIME,
        "user_id": "u2",
        "previous_id": "u1",
        "context": MessageContext(),
    }
    fields.update(kw)
    return AliasMessage(**fields)


def config(url: str, **pc: Any) -> SegmentConfig:
    settings: dict[str, Any] = {
        "flush_interval": 3600,
        "retry": RetryConfig(initial_backoff=0.001, max_backoff=0.001, jitter=False),
    }
    settings.update(pc)
    return SegmentConfig(api_key=WRITE_KEY, host=url, provider_config=ProviderConfig(**settings))


def flush_error(p: SegmentProvider) -> SegmentError:
    with pytest.raises(SegmentError) as info:
        p.flush()
    return info.value


# --- configuration -------------------------------------------------------------------------


@pytest.mark.parametrize(
    ("edit", "message"),
    [
        ({"api_key": ""}, "api_key is required"),
        ({"host": "api.segment.io"}, "host: want an http or https URL"),
        ({"host": "https://sg.example?x=1"}, "host: want a URL without a query"),
        ({"host": "https://u:p@sg.example"}, "credentials don't go in the host"),
    ],
)
def test_rejects_an_invalid_configuration(edit: dict[str, Any], message: str) -> None:
    with pytest.raises(ConfigError) as info:
        SegmentProvider(replace(SegmentConfig(api_key="k"), **edit))
    assert message in str(info.value)
    assert "u:p" not in str(info.value)


def test_reports_its_capabilities() -> None:
    m = SegmentProvider(SegmentConfig(api_key="k")).metadata()
    assert m.name == "segment"
    c = m.capabilities
    assert (c.track, c.identify, c.group, c.page, c.alias) == (True, True, True, True, True)


def test_redacts_the_secrets() -> None:
    cfg = SegmentConfig(
        api_key=WRITE_KEY,
        provider_config=ProviderConfig(
            proxy_url="https://user:proxy-pass@proxy.example", proxy_mode=ProxyMode.REVERSE_PROXY
        ),
    )
    bad_host = replace(cfg, host="https://u:host-pass@sg.example")
    for text in (repr(cfg), str(cfg), repr(SegmentProvider(cfg)), repr(bad_host)):
        for secret in (WRITE_KEY, "proxy-pass", "host-pass"):
            assert secret not in text, text
        assert "<redacted>" in text
    assert repr(SegmentProvider(cfg)).startswith("SegmentProvider(")


def test_reads_the_write_key_from_the_environment(
    server: Server, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setenv("SG_WRITE_KEY", WRITE_KEY)
    server.handler = Script()
    p = SegmentProvider(
        replace(config(server.url), api_key="SG_WRITE_KEY", secret_type=SecretType.ENV_VAR)
    )
    p.track(track())
    p.flush()
    auth = "Basic " + base64.b64encode(f"{WRITE_KEY}:".encode()).decode()
    assert server.requests[0].headers["Authorization"] == auth


# --- calls ---------------------------------------------------------------------------------


def test_authenticates_with_the_write_key_as_the_basic_username(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(config(server.url))
    p.track(track())
    p.flush()
    [r] = server.requests
    assert r.path == "/v1/batch"
    assert (
        r.headers["Authorization"] == "Basic " + base64.b64encode(b"write-key-secret-1:").decode()
    )
    assert r.headers["Content-Type"] == "application/json"


NO_ID = "neither a user ID nor an anonymous ID"


@pytest.mark.parametrize(
    ("call", "message"),
    [
        (lambda p: p.track(track(user_id="")), NO_ID),
        (lambda p: p.identify(identify(user_id="")), NO_ID),
        (lambda p: p.page(page(user_id="")), NO_ID),
        (lambda p: p.group(group(group_id="")), "group needs a group ID"),
        (lambda p: p.group(group(user_id="")), NO_ID),
        (lambda p: p.alias(alias(previous_id="")), "alias needs a user ID and a previous ID"),
        (lambda p: p.alias(alias(user_id="")), "alias needs a user ID and a previous ID"),
        (lambda p: p.track(track(properties={"n": float("nan")})), "properties.n holds nan"),
        (lambda p: p.track(track(properties={"o": object()})), "properties.o holds object"),
    ],
)
def test_rejects_a_call_segment_would_reject(server: Server, call: Any, message: str) -> None:
    server.handler = Script()
    p = SegmentProvider(config(server.url))
    with pytest.raises(SegmentError) as info:
        call(p)
    assert str(info.value).startswith("segment: ")
    assert message in str(info.value)
    p.flush()
    assert server.requests == []


def test_rejects_a_message_over_segments_limit(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(config(server.url))
    with pytest.raises(SegmentError) as info:
        p.track(sized(0, MAX_MESSAGE_BYTES + 1))
    assert "the track call is 32769 bytes as JSON; Segment takes at most 32768" in str(info.value)
    p.track(sized(0, MAX_MESSAGE_BYTES))
    p.flush()
    assert len(server.requests) == 1


def test_measures_a_message_in_utf8_bytes() -> None:
    p = SegmentProvider(SegmentConfig(api_key="k"))
    # "é" is 2 bytes in UTF-8: MAX_MESSAGE_BYTES / 2 of them are over the limit.
    with pytest.raises(SegmentError, match="Segment takes at most 32768"):
        p.track(track(properties={"s": "\u00e9" * (MAX_MESSAGE_BYTES // 2)}))


def test_fills_a_request_to_segments_limit_exactly(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(config(server.url, batch_size=1000))
    for i in range(2 * PER_REQUEST):
        p.track(sized(i, FILL))
    p.flush()
    assert [len(r.body) for r in server.requests] == [MAX_REQUEST_BYTES, MAX_REQUEST_BYTES]


def test_splits_a_request_one_byte_over_segments_limit(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(config(server.url, batch_size=1000))
    for i in range(PER_REQUEST):
        p.track(sized(i, FILL + 1 if i == PER_REQUEST - 1 else FILL))
    p.flush()
    assert [len(batch(r)) for r in server.requests] == [PER_REQUEST - 1, 1]


def test_splits_batches_by_size_and_keeps_the_call_order(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(config(server.url, batch_size=1000))
    for i in range(40):
        p.track(sized(i, 30_000))
    p.flush()
    assert len(server.requests) == 3
    ids = [m["messageId"] for r in server.requests for m in batch(r)]
    assert ids == [f"m-{i:02d}" for i in range(40)]
    assert all(len(r.body) <= MAX_REQUEST_BYTES for r in server.requests)


def test_sends_in_batches_of_batch_size(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(config(server.url, batch_size=2))
    for name in "ABCDE":
        p.track(track(name))
    p.flush()
    assert sorted(len(batch(r)) for r in server.requests) == [1, 2, 2]
    ids = [m["messageId"] for r in server.requests for m in batch(r)]
    assert sorted(ids) == [f"m-{name}" for name in "ABCDE"]


def test_sends_empty_traits_and_leaves_out_empty_context(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(config(server.url))
    p.identify(identify(context=MessageContext(locale="", app={}, os={"name": "iOS"})))
    p.flush()
    [message] = batch(server.requests[0])
    assert message["traits"] == {}
    assert message["context"] == {"os": {"name": "iOS"}}


def test_gives_a_call_without_a_message_id_a_random_one(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(config(server.url))
    p.track(track("A", message_id=""))
    p.track(track("B", message_id=""))
    p.flush()
    ids = [m["messageId"] for r in server.requests for m in batch(r)]
    uuid4 = re.compile(r"[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}")
    assert len(ids) == 2
    assert all(uuid4.fullmatch(i) for i in ids), ids
    assert ids[0] != ids[1]


# --- hosts and proxies ---------------------------------------------------------------------


@pytest.mark.parametrize("host", [US_HOST, " "])
def test_sends_to_the_us_host_by_default(server: Server, host: str) -> None:
    server.handler = Script().add(401)
    p = SegmentProvider(
        config(host, proxy_url=server.url, proxy_mode=ProxyMode.CUSTOM),
    )
    p.track(track())
    assert "batch to https://api.segment.io: HTTP 401" in str(flush_error(p))


def test_sends_through_a_reverse_proxy(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(
        config(EU_HOST, proxy_url=server.url + "/sg", proxy_mode=ProxyMode.REVERSE_PROXY)
    )
    p.track(track())
    p.flush()
    assert [r.path for r in server.requests] == ["/sg/v1/batch"]


def test_sends_every_request_to_a_custom_proxy(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(
        config(
            US_HOST, batch_size=1, proxy_url=server.url + "/collect", proxy_mode=ProxyMode.CUSTOM
        )
    )
    p.track(track())
    p.flush()
    p.identify(identify())
    p.flush()
    assert [r.path for r in server.requests] == ["/collect", "/collect"]


# --- responses -----------------------------------------------------------------------------


def test_retries_what_segment_retries_with_the_same_body(server: Server) -> None:
    server.handler = Script().add(429, 503, 408, 460)
    p = SegmentProvider(
        config(server.url, retry=RetryConfig(max_retries=4, initial_backoff=0.001, jitter=False))
    )
    p.track(track())
    p.flush()
    assert len(server.requests) == 5
    assert len({r.body for r in server.requests}) == 1


def test_gives_up_after_the_retries(server: Server) -> None:
    server.handler = Script().add(503, 503, 503, 503)
    p = SegmentProvider(config(server.url))
    p.track(track())
    err = flush_error(p)
    assert "HTTP 503" in str(err)
    assert err.status == 503
    assert len(server.requests) == 4


@pytest.mark.parametrize(
    ("status", "message"),
    [
        (400, "HTTP 400: Segment rejected the batch as malformed or too large"),
        (401, "HTTP 401: Segment rejected the write key"),
        (403, "HTTP 403: Segment rejected the write key"),
        (413, "HTTP 413: the request is too large; lower batch_size"),
        (422, "HTTP 422"),
        (501, "HTTP 501"),
        (302, "HTTP 302: redirects are not followed"),
    ],
)
def test_fails_without_a_retry(server: Server, status: int, message: str) -> None:
    server.handler = Script().add(status)
    p = SegmentProvider(config(server.url))
    p.track(track())
    err = flush_error(p)
    assert f"segment: batch to {server.url}: {message}" in str(err)
    assert WRITE_KEY not in str(err)
    assert err.status == status
    assert len(server.requests) == 1


def test_sends_every_batch_and_joins_the_errors(server: Server) -> None:
    server.handler = Script().add(401, 200, 400)
    p = SegmentProvider(config(server.url, batch_size=1000))
    for i in range(40):
        p.track(sized(i, 30_000))
    err = flush_error(p)
    assert str(err).startswith("segment: 2 requests failed: ")
    assert "HTTP 401" in str(err)
    assert "HTTP 400" in str(err)
    assert len(err.errors) == 2
    assert len(server.requests) == 3


# --- queue ---------------------------------------------------------------------------------


def test_sends_every_call_type(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(config(server.url))
    p.track(track())
    p.identify(identify())
    p.group(group())
    p.page(page())
    p.alias(alias())
    p.flush()
    assert [m["type"] for m in batch(server.requests[0])] == [
        "track",
        "identify",
        "group",
        "page",
        "alias",
    ]


def test_sends_on_the_flush_interval(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(config(server.url, flush_interval=0.05))
    p.track(track())
    deadline = time.monotonic() + 5
    while not server.requests and time.monotonic() < deadline:
        time.sleep(0.01)
    assert len(server.requests) == 1
    p.shutdown()


def test_flushes_on_shutdown(server: Server) -> None:
    server.handler = Script()
    p = SegmentProvider(config(server.url))
    p.track(track())
    time.sleep(0.02)
    assert server.requests == []
    p.shutdown()
    assert len(server.requests) == 1
