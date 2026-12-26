from __future__ import annotations

import json
import socket
import threading
import time
from datetime import UTC, datetime
from pathlib import Path

import pytest
from event_spec_amplitude import (
    DEFAULT_ENDPOINT,
    AmplitudeConfig,
    AmplitudeError,
    AmplitudeProvider,
    ConfigError,
)

from event_spec import (
    AliasMessage,
    AnalyticsContext,
    BaseHook,
    Client,
    Event,
    HookContext,
    HookHints,
    IdentifyMessage,
    MessageContext,
    PageMessage,
    Provider,
    ProviderConfig,
    ProxyMode,
    QueueClosedError,
    RetryConfig,
    SecretType,
    TrackMessage,
    TrackOptions,
    TransportError,
    UnsupportedOperationError,
)
from tests.http_server import Server

KEY = "sk-secret-amplitude-key"
NOW = datetime(2026, 1, 1, tzinfo=UTC)
FAST_RETRY = RetryConfig(max_retries=2, initial_backoff=0.001, jitter=False)


def make(server: Server, **pc: object) -> AmplitudeProvider:
    settings: dict[str, object] = {"batch_size": 1000, "flush_interval": 3600, "retry": FAST_RETRY}
    settings.update(pc)
    return AmplitudeProvider(
        AmplitudeConfig(
            api_key=KEY,
            endpoint=server.url + "/batch",
            provider_config=ProviderConfig(**settings),  # type: ignore[arg-type]
        )
    )


def track(name: str = "Clicked", **props: object) -> TrackMessage:
    return TrackMessage(
        message_id="m",
        timestamp=NOW,
        event_name=name,
        properties=props,
        user_id="u",
        anonymous_id="a",
        context=MessageContext(),
    )


def events(body: bytes) -> list[dict[str, object]]:
    payload = json.loads(body)
    assert payload["api_key"] == KEY
    result: list[dict[str, object]] = payload["events"]
    return result


def test_metadata_and_protocol(server: Server) -> None:
    p = make(server)
    assert isinstance(p, Provider)
    meta = p.metadata()
    assert (meta.name, meta.version) == ("amplitude", "0.1.0")
    caps = meta.capabilities
    assert (caps.track, caps.identify, caps.group, caps.page, caps.alias) == (
        True,
        True,
        True,
        False,
        True,
    )
    assert list(p.hooks()) == []
    p.shutdown()


def test_default_endpoint() -> None:
    assert (
        AmplitudeConfig(api_key=KEY).endpoint
        == DEFAULT_ENDPOINT
        == ("https://api2.amplitude.com/batch")
    )


def test_page_is_unsupported(server: Server) -> None:
    p = make(server)
    page = PageMessage(
        message_id="m",
        timestamp=NOW,
        user_id="u",
        anonymous_id="",
        name="Home",
        properties={},
        context=MessageContext(),
    )
    with pytest.raises(UnsupportedOperationError) as err:
        p.page(page)
    assert (err.value.operation, err.value.provider) == ("page", "amplitude")
    p.shutdown()
    assert server.requests == []


def test_page_through_the_client_is_recorded_as_failed(server: Server) -> None:
    errors: list[Exception] = []

    class Recorder(BaseHook):
        def error(self, hc: HookContext, err: Exception, hints: HookHints) -> None:
            errors.append(err)

    p = make(server)
    Client([p], hooks=[Recorder()]).page("Home")
    assert [type(e) for e in errors] == [UnsupportedOperationError]
    p.shutdown()
    assert server.requests == []


def test_calls_wait_for_flush_and_go_out_in_one_batch(server: Server) -> None:
    p = make(server)
    for i in range(3):
        p.track(track(f"E{i}"))
    assert server.requests == []
    p.flush()
    [request] = server.requests
    assert request.method == "POST"
    assert request.headers["Content-Type"] == "application/json"
    assert [e["event_type"] for e in events(request.body)] == ["E0", "E1", "E2"]
    p.shutdown()


def test_batches_hold_at_most_batch_size_events(server: Server) -> None:
    p = make(server, batch_size=2)
    for i in range(5):
        p.track(track(f"E{i}"))
    p.flush()
    sent = [events(b) for b in server.bodies]
    assert all(len(batch) <= 2 for batch in sent)
    assert [e["event_type"] for batch in sent for e in batch] == [f"E{i}" for i in range(5)]
    p.shutdown()


def test_flush_interval_sends_in_the_background(server: Server) -> None:
    p = make(server, flush_interval=0.05)
    p.track(track())
    deadline = time.monotonic() + 5
    while not server.requests and time.monotonic() < deadline:
        time.sleep(0.01)
    assert len(server.requests) == 1
    p.shutdown()


def test_shutdown_sends_the_rest_and_closes(server: Server) -> None:
    p = make(server)
    p.track(track())
    p.shutdown()
    assert len(server.requests) == 1
    with pytest.raises(QueueClosedError):
        p.track(track())


def test_calls_keep_their_order(server: Server) -> None:
    p = make(server)
    p.track(track("Before"))
    p.identify(
        IdentifyMessage(
            message_id="i",
            timestamp=NOW,
            user_id="u",
            anonymous_id="a",
            traits={"plan": "pro"},
            context=MessageContext(),
        )
    )
    p.alias(
        AliasMessage(
            message_id="al", timestamp=NOW, user_id="u", previous_id="a", context=MessageContext()
        )
    )
    p.track(track("After"))
    p.flush()
    [body] = server.bodies
    assert [e["event_type"] for e in events(body)] == ["Before", "$identify", "$identify", "After"]
    p.shutdown()


def test_identity_fields(server: Server) -> None:
    p = make(server)
    client = Client([p])
    client.track(
        Event("Signed Up"),
        TrackOptions(context=AnalyticsContext(user_id="user-1", anonymous_id="anon-1")),
    )
    client.alias("user-1", "anon-1")
    client.flush()
    tracked, aliased = events(server.bodies[0])
    assert (tracked["user_id"], tracked["device_id"]) == ("user-1", "anon-1")
    assert (aliased["user_id"], aliased["device_id"]) == ("user-1", "anon-1")
    assert tracked["insert_id"]
    p.shutdown()


def test_retries_retryable_statuses(server: Server) -> None:
    server.statuses.extend([500, 503])
    p = make(server)
    p.track(track())
    p.flush()
    assert len(server.requests) == 3
    assert server.bodies[0] == server.bodies[2]
    p.shutdown()


def test_other_statuses_fail_without_retry(server: Server) -> None:
    server.default_status = 400
    p = make(server)
    p.track(track())
    with pytest.raises(AmplitudeError) as err:
        p.flush()
    assert err.value.status == 400
    assert len(server.requests) == 1


def test_nan_fails_the_batch(server: Server) -> None:
    p = make(server)
    p.track(track(price=float("nan")))
    with pytest.raises(ValueError, match="nan"):
        p.flush()
    assert server.requests == []


def _texts(err: BaseException) -> list[str]:
    out = [str(err), repr(err), *getattr(err, "__notes__", [])]
    if err.__cause__ is not None:
        out += _texts(err.__cause__)
    if err.__context__ is not None:
        out += _texts(err.__context__)
    return out


def test_api_key_is_not_in_repr(server: Server) -> None:
    config = AmplitudeConfig(api_key=KEY, endpoint=server.url + "/batch")
    assert KEY not in repr(config)
    assert KEY not in str(config)
    p = AmplitudeProvider(config)
    assert KEY not in repr(p)
    p.shutdown()


def test_api_key_is_not_in_a_failed_request_error(server: Server) -> None:
    server.default_status = 500
    p = make(server)
    p.track(track())
    with pytest.raises(TransportError) as err:
        p.flush()
    assert err.value.status == 500
    assert "HTTP 500" in str(err.value)
    assert all(KEY not in text for text in _texts(err.value))
    assert len(server.requests) == 3


def test_api_key_is_not_in_a_network_error() -> None:
    # Accepts each connection and closes it without answering.
    listener = socket.create_server(("127.0.0.1", 0))
    stop = threading.Event()

    def drop() -> None:
        while not stop.is_set():
            try:
                conn, _ = listener.accept()
            except OSError:  # the listener was closed
                return
            conn.close()

    threading.Thread(target=drop, daemon=True).start()
    p = AmplitudeProvider(
        AmplitudeConfig(
            api_key=KEY,
            endpoint=f"http://127.0.0.1:{listener.getsockname()[1]}/batch",
            provider_config=ProviderConfig(retry=FAST_RETRY, timeout=2),
        )
    )
    p.track(track())
    with pytest.raises(TransportError) as err:
        p.flush()
    stop.set()
    listener.close()
    assert err.value.status is None
    assert "after 3 attempt(s)" in str(err.value)
    assert all(KEY not in text for text in _texts(err.value))


def test_api_key_from_env_var(server: Server, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("AMPLITUDE_KEY", KEY)
    p = AmplitudeProvider(
        AmplitudeConfig(
            api_key="${AMPLITUDE_KEY}",
            secret_type=SecretType.ENV_VAR,
            endpoint=server.url + "/batch",
        )
    )
    p.track(track())
    p.flush()
    events(server.bodies[0])  # asserts the resolved key was sent
    p.shutdown()


def test_api_key_from_file(server: Server, tmp_path: Path) -> None:
    secret = tmp_path / "key"
    secret.write_text(f"  {KEY}\n", encoding="utf-8")
    p = AmplitudeProvider(
        AmplitudeConfig(
            api_key=str(secret), secret_type=SecretType.FILE, endpoint=server.url + "/batch"
        )
    )
    p.track(track())
    p.flush()
    events(server.bodies[0])
    p.shutdown()


def test_reverse_proxy(server: Server) -> None:
    base = server.url
    p = AmplitudeProvider(
        AmplitudeConfig(
            api_key=KEY,
            endpoint="https://api2.amplitude.com/batch",
            provider_config=ProviderConfig(
                proxy_url=base + "/amp", proxy_mode=ProxyMode.REVERSE_PROXY
            ),
        )
    )
    p.track(track())
    p.flush()
    assert server.requests[0].path == "/amp/batch"
    p.shutdown()


def test_an_empty_api_key_is_refused() -> None:
    with pytest.raises(ConfigError, match="amplitude: api_key is required"):
        AmplitudeProvider(AmplitudeConfig(api_key=""))
