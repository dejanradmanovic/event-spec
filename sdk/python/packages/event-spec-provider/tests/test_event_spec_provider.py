from __future__ import annotations

import json
import socket
import threading
import time
from collections.abc import Callable
from datetime import UTC, datetime, timedelta, timezone

import pytest
from event_spec_provider import (
    EventSpecConfig,
    EventSpecProvider,
    EventSpecServerError,
    ProviderShutdownError,
)
from event_spec_provider.requests import format_timestamp

from event_spec import (
    AnalyticsContext,
    Client,
    Event,
    MessageContext,
    Provider,
    ProviderConfig,
    ProxyMode,
    RetryConfig,
    SecretType,
    TrackMessage,
    TrackOptions,
    TransportError,
)
from tests.http_server import Server

KEY = "es-secret-api-key"
NOW = datetime(2026, 1, 1, tzinfo=UTC)
FAST_RETRY = RetryConfig(max_retries=2, initial_backoff=0.001, jitter=False)


def make(server: Server, base_url: str | None = None, **pc: object) -> EventSpecProvider:
    settings: dict[str, object] = {"retry": FAST_RETRY}
    settings.update(pc)
    return EventSpecProvider(
        EventSpecConfig(
            base_url=server.url if base_url is None else base_url,
            api_key=KEY,
            source="api",
            provider_config=ProviderConfig(**settings),  # type: ignore[arg-type]
        )
    )


def track(message_id: str = "m", **props: object) -> TrackMessage:
    return TrackMessage(
        message_id=message_id,
        timestamp=NOW,
        event_name="Clicked",
        properties=props,
        user_id="u",
        anonymous_id="",
        context=MessageContext(),
    )


def body(server: Server, i: int = 0) -> dict[str, object]:
    result: dict[str, object] = json.loads(server.requests[i].body)
    return result


def events(server: Server, i: int = 0) -> list[dict[str, object]]:
    """The events of request ``i``, which is a batch."""
    assert server.requests[i].path == "/v1/batch"
    result = body(server, i)["events"]
    assert isinstance(result, list)
    return result


def ids(server: Server) -> list[list[object]]:
    """The message IDs of each batch."""
    batches = [json.loads(r.body) for r in server.requests if r.path == "/v1/batch"]
    return [[e["message_id"] for e in b["events"]] for b in batches]


def send(p: EventSpecProvider, *messages: TrackMessage) -> None:
    for msg in messages:
        p.track(msg)
    p.flush()


def test_metadata_and_protocol(server: Server) -> None:
    p = make(server)
    assert isinstance(p, Provider)
    meta = p.metadata()
    assert (meta.name, meta.version) == ("event-spec", "1.0.0")
    caps = meta.capabilities
    assert (caps.track, caps.identify, caps.group, caps.page, caps.alias) == (True,) * 5
    assert list(p.hooks()) == []


def test_every_operation_goes_into_one_batch_with_the_bearer_token(server: Server) -> None:
    p = make(server)
    client = Client([p])
    client.track(Event("Clicked"))
    client.identify("u1", {"plan": "pro"})
    client.group("g1")
    client.page("Home")
    client.alias("u1", "a1")
    client.flush()
    assert [(r.method, r.path) for r in server.requests] == [
        ("POST", "/v1/batch"),
        ("POST", "/v1/flush"),
    ]
    kinds = [e["type"] for e in events(server)]
    assert kinds == ["track", "identify", "group", "page", "alias"]
    for r in server.requests:
        assert r.headers["Authorization"] == f"Bearer {KEY}"
        assert r.headers["Content-Type"] == "application/json"
        assert r.headers["Accept"] == "application/json"
        assert json.loads(r.body)["source"] == "api"


def test_property_values_keep_their_json_types(server: Server) -> None:
    message = track(count=3, price=9.5, ok=True, off=False, nested={"a": [1, {"b": 2}]})
    send(make(server), message)
    props = events(server)[0]["properties"]
    assert isinstance(props, dict)
    assert type(props["count"]) is int
    assert props["count"] == 3
    assert type(props["price"]) is float
    assert props["price"] == 9.5
    assert props["ok"] is True
    assert props["off"] is False
    assert props["nested"] == {"a": [1, {"b": 2}]}
    assert b'"count":3,' in server.bodies[0]


def test_context_from_the_client(server: Server) -> None:
    client = Client([make(server)])
    client.track(
        Event("Clicked", {"x": 1}),
        TrackOptions(
            context=AnalyticsContext(
                user_id="u1",
                anonymous_id="a1",
                attributes={"user_agent": "UA/2", "ip_address": "5.6.7.8", "session_id": "s1"},
            )
        ),
    )
    client.flush()
    assert events(server)[0]["context"] == {
        "user_id": "u1",
        "anonymous_id": "a1",
        "attributes": {"user_agent": "UA/2", "ip_address": "5.6.7.8", "session_id": "s1"},
    }


@pytest.mark.parametrize("status", [200, 201, 202, 204])
def test_any_2xx_is_success(server: Server, status: int) -> None:
    server.default_status = status
    send(make(server), track())
    assert len(server.requests) == 2


def test_other_statuses_fail_with_the_status(server: Server) -> None:
    server.default_status = 400
    with pytest.raises(EventSpecServerError) as err:
        send(make(server), track())
    assert (err.value.status, err.value.path) == (400, "/v1/batch")
    assert len(server.requests) == 1


def test_retryable_statuses_are_retried(server: Server) -> None:
    server.statuses.extend([503, 429])
    send(make(server), track())
    assert [r.path for r in server.requests] == ["/v1/batch"] * 3 + ["/v1/flush"]


def test_retries_stop_at_the_maximum(server: Server) -> None:
    server.default_status = 500
    with pytest.raises(TransportError) as err:
        send(make(server), track())
    assert err.value.status == 500
    assert len(server.requests) == 3


def test_network_errors_are_retried() -> None:
    listener = socket.create_server(("127.0.0.1", 0))
    accepted = 0

    def drop() -> None:
        nonlocal accepted
        while True:
            try:
                conn, _ = listener.accept()
            except OSError:  # the listener was closed
                return
            accepted += 1
            conn.close()

    threading.Thread(target=drop, daemon=True).start()
    p = EventSpecProvider(
        EventSpecConfig(
            base_url=f"http://127.0.0.1:{listener.getsockname()[1]}",
            api_key=KEY,
            source="api",
            provider_config=ProviderConfig(retry=FAST_RETRY, timeout=2),
        )
    )
    with pytest.raises(TransportError) as err:
        send(p, track())
    listener.close()
    assert err.value.status is None
    assert accepted == 3
    assert KEY not in str(err.value)


def test_shutdown_flushes_once_then_every_call_raises(server: Server) -> None:
    p = make(server)
    p.shutdown()
    assert [r.path for r in server.requests] == ["/v1/flush"]
    assert body(server) == {"source": "api"}
    calls: list[Callable[[], None]] = [lambda: p.track(track()), p.flush, p.shutdown]
    for call in calls:
        with pytest.raises(ProviderShutdownError):
            call()
    assert len(server.requests) == 1


def test_nan_fails_without_a_request(server: Server) -> None:
    with pytest.raises(ValueError, match="JSON"):
        make(server).track(track(price=float("nan")))
    assert server.requests == []


def test_api_key_is_not_in_repr(server: Server) -> None:
    config = EventSpecConfig(base_url=server.url, api_key=KEY, source="api")
    assert KEY not in repr(config)
    assert KEY not in str(config)
    assert KEY not in repr(EventSpecProvider(config))


@pytest.mark.parametrize("status", [400, 500])
def test_api_key_is_not_in_a_failed_request_error(server: Server, status: int) -> None:
    server.default_status = status
    with pytest.raises((EventSpecServerError, TransportError)) as err:
        send(make(server), track())
    texts = [str(err.value), repr(err.value), *getattr(err.value, "__notes__", [])]
    assert all(KEY not in t for t in texts)


def test_api_key_from_env_var(server: Server, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("EVENT_SPEC_KEY", KEY)
    p = EventSpecProvider(
        EventSpecConfig(
            base_url=server.url,
            api_key="EVENT_SPEC_KEY",
            source="api",
            secret_type=SecretType.ENV_VAR,
        )
    )
    p.flush()
    assert server.requests[0].headers["Authorization"] == f"Bearer {KEY}"


def test_trailing_slash_in_base_url(server: Server) -> None:
    make(server, base_url=server.url + "/").flush()
    assert server.requests[0].path == "/v1/flush"


def test_reverse_proxy(server: Server) -> None:
    make(
        server,
        base_url="https://events.example.com",
        proxy_url=server.url + "/es",
        proxy_mode=ProxyMode.REVERSE_PROXY,
    ).flush()
    assert server.requests[0].path == "/es/v1/flush"


@pytest.mark.parametrize(
    ("ts", "want"),
    [
        (datetime(2026, 1, 1, 12, 0, 0, tzinfo=UTC), "2026-01-01T12:00:00Z"),
        (datetime(2026, 1, 1, 12, 0, 0, 123_000, tzinfo=UTC), "2026-01-01T12:00:00.123Z"),
        (datetime(2026, 1, 1, 12, 0, 0, 123_456, tzinfo=UTC), "2026-01-01T12:00:00.123456Z"),
        (datetime(2026, 1, 1, 12, 0, 0, 100), "2026-01-01T12:00:00.0001Z"),
        (
            datetime(2026, 1, 1, 14, 30, tzinfo=timezone(timedelta(hours=2, minutes=30))),
            "2026-01-01T14:30:00+02:30",
        ),
        (
            datetime(2026, 1, 1, 7, 0, tzinfo=timezone(timedelta(hours=-5))),
            "2026-01-01T07:00:00-05:00",
        ),
    ],
)
def test_timestamps_are_rfc3339_like_go(ts: datetime, want: str) -> None:
    assert format_timestamp(ts) == want


def test_a_full_batch_is_sent_without_a_flush(server: Server) -> None:
    p = make(server, batch_size=2)
    p.track(track("1"))
    p.track(track("2"))
    deadline = time.monotonic() + 5
    while not server.requests and time.monotonic() < deadline:
        time.sleep(0.001)
    p.shutdown()
    assert ids(server) == [["1", "2"]]


def test_a_batch_is_split_by_bytes(server: Server) -> None:
    text = "é" * 200_000  # two bytes each
    send(make(server), *(track(i, text=text) for i in ("1", "2", "3")))
    assert ids(server) == [["1", "2"], ["3"]]


@pytest.mark.parametrize("status", [400, 413])
def test_a_refused_batch_is_sent_again_in_halves(server: Server, status: int) -> None:
    server.statuses.extend([status, 202, status, status, 202])
    with pytest.raises(EventSpecServerError) as err:
        send(make(server), *(track(i) for i in ("1", "2", "3", "4")))
    assert err.value.status == status
    assert ids(server) == [["1", "2", "3", "4"], ["1", "2"], ["3", "4"], ["3"], ["4"]]


def test_a_batch_refused_for_another_reason_is_not_split(server: Server) -> None:
    server.default_status = 401
    with pytest.raises(EventSpecServerError):
        send(make(server), track("1"), track("2"))
    assert ids(server) == [["1", "2"]]


def test_shutdown_sends_what_is_queued(server: Server) -> None:
    p = make(server)
    p.track(track("1"))
    p.shutdown()
    assert [r.path for r in server.requests] == ["/v1/batch", "/v1/flush"]
