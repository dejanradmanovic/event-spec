"""The optional call_scope and provider_scope stages, which tracing hooks use to run a call
with their span current."""

from __future__ import annotations

import contextvars
from collections.abc import Iterator
from contextlib import contextmanager

import pytest

from event_spec import (
    BaseHook,
    Client,
    ContextHook,
    Event,
    EventDroppedError,
    HookContext,
    HookHints,
    HookResult,
    ProviderConfig,
    RetryConfig,
    TrackMessage,
    Transport,
)
from tests.conftest import CaptureProvider
from tests.http_server import Server

# Names the scopes the current code runs in, as a tracing hook makes its span current.
scopes: contextvars.ContextVar[tuple[str, ...]] = contextvars.ContextVar("scopes", default=())


class Scoped(BaseHook):
    """Adds its name to the call's scope and to each provider's, and logs every stage with the
    scopes it sees."""

    def __init__(self, name: str, log: list[str]) -> None:
        self.name = name
        self.log = log

    def before(self, hc: HookContext, hints: HookHints) -> None:
        self.log.append(f"{self.name} before {scopes.get()}")

    @contextmanager
    def _scope(self, name: str) -> Iterator[None]:
        token = scopes.set((*scopes.get(), name))
        try:
            yield
        except BaseException as err:
            self.log.append(f"{name} exit {type(err).__name__}")
            raise
        finally:
            scopes.reset(token)

    def call_scope(self, hc: HookContext) -> Iterator[None]:
        return self._scope(self.name)  # type: ignore[return-value]

    def provider_scope(self, hc: HookContext) -> Iterator[None]:
        return self._scope(f"{self.name}/{hc.provider}")  # type: ignore[return-value]

    def after(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
        self.log.append(f"{self.name} after {hc.provider} {scopes.get()}")

    def error(self, hc: HookContext, err: Exception, hints: HookHints) -> None:
        self.log.append(f"{self.name} error {hc.provider}")


class ScopeProvider(CaptureProvider):
    """Records the scopes each track call runs in."""

    def __init__(self, name: str) -> None:
        super().__init__(name=name)
        self.seen: list[tuple[str, ...]] = []

    def track(self, message: TrackMessage) -> None:
        self.seen.append(scopes.get())


class Drop(BaseHook):
    def before(self, hc: HookContext, hints: HookHints) -> None:
        raise EventDroppedError("sampled out")


class Cancel(BaseHook):
    def before(self, hc: HookContext, hints: HookHints) -> None:
        raise ValueError("invalid")


def test_a_scoped_hook_satisfies_the_protocol() -> None:
    assert isinstance(Scoped("a", []), ContextHook)


def test_the_call_runs_inside_each_call_scope_and_providers_inside_provider_scopes() -> None:
    log: list[str] = []
    provider = ScopeProvider("p")
    client = Client(providers=[provider], hooks=[Scoped("a", log), Scoped("b", log)])
    client.track(Event("Clicked"))

    assert provider.seen == [("a", "b", "a/p", "b/p")]
    assert log == [
        "a before ()",
        "b before ('a',)",
        "b after p ('a', 'b', 'a/p', 'b/p')",
        "a after p ('a', 'b', 'a/p', 'b/p')",
    ]
    assert scopes.get() == ()


def test_each_provider_runs_in_its_own_provider_scope() -> None:
    one, two = ScopeProvider("one"), ScopeProvider("two")
    Client(providers=[one, two], hooks=[Scoped("a", [])]).track(Event("Clicked"))
    assert one.seen == [("a", "a/one")]
    assert two.seen == [("a", "a/two")]


def test_plain_hooks_are_not_scoped() -> None:
    provider = ScopeProvider("p")
    Client(providers=[provider], hooks=[BaseHook(), Scoped("a", [])]).track(Event("Clicked"))
    assert provider.seen == [("a", "a/p")]


class Idle(BaseHook):
    """Has scopes but nothing to enter."""

    def call_scope(self, hc: HookContext) -> None:
        return None

    def provider_scope(self, hc: HookContext) -> None:
        return None


def test_a_scope_of_none_is_skipped() -> None:
    provider = ScopeProvider("p")
    Client(providers=[provider], hooks=[Idle(), Scoped("a", []), Idle()]).track(Event("Clicked"))
    assert provider.seen == [("a", "a/p")]


def test_a_provider_failure_leaves_the_scopes_normally() -> None:
    log: list[str] = []
    client = Client(
        providers=[CaptureProvider(name="failing", fail_with=RuntimeError("down"))],
        hooks=[Scoped("a", log)],
    )
    result = client.track_detailed(Event("Clicked"))
    assert len(result.failed) == 1
    assert log == ["a before ()", "a error failing"]


def test_a_dropped_event_leaves_the_call_scopes_with_the_drop() -> None:
    log: list[str] = []
    provider = CaptureProvider()
    client = Client(providers=[provider], hooks=[Scoped("a", log), Drop(), Scoped("b", log)])
    result = client.track_detailed(Event("Clicked"))
    assert result.dropped
    assert result.drop_reason == "sampled out"
    assert log == ["a before ()", "a exit EventDroppedError"]
    assert provider.tracks == []
    assert scopes.get() == ()


def test_a_cancelled_event_leaves_the_call_scopes_with_the_error() -> None:
    log: list[str] = []
    client = Client(providers=[CaptureProvider()], hooks=[Scoped("a", log), Cancel()])
    with pytest.raises(ValueError, match="invalid"):
        client.track(Event("Clicked"))
    assert log == ["a before ()", "a exit ValueError"]


def test_request_headers_are_sent_with_every_attempt(server: Server) -> None:
    calls = 0

    def extra() -> dict[str, str]:
        nonlocal calls
        calls += 1
        return {"traceparent": f"00-trace-{calls}-01", "Content-Type": "text/plain"}

    server.statuses.append(500)
    transport = Transport(
        ProviderConfig(retry=RetryConfig(max_retries=1, jitter=False), request_headers=extra),
        sleep=lambda _: None,
    )
    status = transport.request(
        "POST", server.url + "/v1/track", b"{}", {"Content-Type": "application/json"}
    )

    assert status == 200
    # urllib sends header names capitalized ("Traceparent"); compare them case-insensitively.
    lowered = [{k.lower(): v for k, v in r.headers.items()} for r in server.requests]
    sent = [(h.get("traceparent"), h.get("content-type")) for h in lowered]
    assert sent == [
        ("00-trace-1-01", "application/json"),
        ("00-trace-2-01", "application/json"),
    ]
