from __future__ import annotations

import dataclasses
import logging
import re
import threading
from collections.abc import Iterator, Sequence

import pytest
from event_spec_logging import METADATA_KEY, LoggingHook

from event_spec import (
    AliasMessage,
    AnalyticsContext,
    BaseHook,
    Client,
    Event,
    EventEnvelope,
    GroupMessage,
    Hook,
    HookContext,
    HookHints,
    IdentifyMessage,
    NoopProvider,
    PageMessage,
    ProviderMetadata,
    SamplingHook,
    SamplingPolicy,
    SamplingStrategy,
    TrackMessage,
    TrackOptions,
)

TRACE_ID = re.compile(r"^[0-9a-f]{32}$")


class Records(logging.Handler):
    def __init__(self) -> None:
        super().__init__(logging.DEBUG)
        self.records: list[logging.LogRecord] = []
        self._records_lock = threading.Lock()

    def emit(self, record: logging.LogRecord) -> None:
        with self._records_lock:
            self.records.append(record)

    def messages(self) -> list[str]:
        return [r.getMessage() for r in self.records]

    def with_message(self, message: str) -> list[logging.LogRecord]:
        return [r for r in self.records if r.getMessage() == message]


@pytest.fixture
def logger() -> Iterator[tuple[logging.Logger, Records]]:
    log = logging.getLogger("event_spec_logging.test")
    log.setLevel(logging.INFO)
    log.propagate = False
    handler = Records()
    log.addHandler(handler)
    yield log, handler
    log.removeHandler(handler)


class BackendDownError(Exception):
    def __str__(self) -> str:
        return "backend down"


class NamedProvider(NoopProvider):
    def __init__(self, name: str, *, fails: bool = False) -> None:
        self._name = name
        self._fails = fails

    def metadata(self) -> ProviderMetadata:
        return ProviderMetadata(name=self._name, version="0.0.0")

    def _outcome(self) -> None:
        if self._fails:
            raise BackendDownError

    def track(self, msg: TrackMessage) -> None:
        self._outcome()

    def identify(self, msg: IdentifyMessage) -> None:
        self._outcome()

    def group(self, msg: GroupMessage) -> None:
        self._outcome()

    def page(self, msg: PageMessage) -> None:
        self._outcome()

    def alias(self, msg: AliasMessage) -> None:
        self._outcome()


def track_product_viewed(client: Client) -> None:
    client.track(
        Event(
            name="Product Viewed",
            properties={"product_id": "SKU-1", "email": "a@example.com"},
        ),
        TrackOptions(context=AnalyticsContext(user_id="user-1", anonymous_id="anon-1")),
    )


def field(record: logging.LogRecord, name: str) -> object:
    return record.__dict__.get(name)


def drop_all(_: str) -> SamplingPolicy:
    return SamplingPolicy(strategy=SamplingStrategy.RANDOM, rate=0)


LoggerFixture = tuple[logging.Logger, Records]


def test_logs_the_dispatch_and_each_delivery_joined_by_one_trace_id(
    logger: LoggerFixture,
) -> None:
    log, out = logger
    track_product_viewed(Client([NamedProvider("ok")], hooks=[LoggingHook(log)]))

    dispatch, delivered = out.records
    assert dispatch.levelno == logging.INFO
    assert dispatch.getMessage() == "analytics event"
    assert field(dispatch, "event") == "Product Viewed"
    assert field(dispatch, "operation") == "track"
    assert field(dispatch, "user_id") == "user-1"
    assert field(dispatch, "anonymous_id") == "anon-1"
    assert field(dispatch, "properties") == ["email", "product_id"]
    assert TRACE_ID.match(str(field(dispatch, "trace_id")))

    assert delivered.levelno == logging.INFO
    assert delivered.getMessage() == "analytics event delivered"
    assert field(delivered, "provider") == "ok"
    assert field(delivered, "outcome") == "delivered"
    assert field(delivered, "event") == "Product Viewed"
    assert field(delivered, "trace_id") == field(dispatch, "trace_id")
    latency = field(delivered, "latency_ms")
    assert isinstance(latency, float)
    assert latency >= 0
    assert "user_id" not in delivered.__dict__


def test_logs_a_provider_failure_at_error_with_the_exception(logger: LoggerFixture) -> None:
    log, out = logger
    track_product_viewed(
        Client(
            [NamedProvider("ok"), NamedProvider("failing", fails=True)],
            hooks=[LoggingHook(log)],
        )
    )

    (failed,) = out.with_message("analytics event failed")
    assert failed.levelno == logging.ERROR
    assert field(failed, "provider") == "failing"
    assert field(failed, "outcome") == "failed"
    assert field(failed, "error") == "backend down"
    assert isinstance(field(failed, "latency_ms"), float)
    assert failed.exc_info
    assert isinstance(failed.exc_info[1], BackendDownError)
    assert len(out.records) == 3
    assert len({field(r, "trace_id") for r in out.records}) == 1


def test_gives_each_call_its_own_trace_id(logger: LoggerFixture) -> None:
    log, out = logger
    client = Client([NamedProvider("ok")], hooks=[LoggingHook(log)])
    track_product_viewed(client)
    track_product_viewed(client)
    ids = {field(r, "trace_id") for r in out.with_message("analytics event")}
    assert len(ids) == 2


def test_logs_property_values_only_when_asked_to(logger: LoggerFixture) -> None:
    log, out = logger
    track_product_viewed(
        Client([NamedProvider("ok")], hooks=[LoggingHook(log, property_values=True)])
    )
    assert field(out.records[0], "properties") == {
        "product_id": "SKU-1",
        "email": "a@example.com",
    }


def test_uses_the_trace_id_function_and_generates_one_when_it_returns_nothing(
    logger: LoggerFixture,
) -> None:
    log, out = logger
    active: list[str | None] = ["4bf92f3577b34da6a3ce929d0e0e4736"]
    client = Client([NamedProvider("ok")], hooks=[LoggingHook(log, trace_id=lambda _hc: active[0])])

    client.track(Event(name="Clicked"))
    assert [field(r, "trace_id") for r in out.records] == [active[0], active[0]]

    for value in ("", None):
        out.records.clear()
        active[0] = value
        client.track(Event(name="Clicked"))
        first, last = out.records
        assert TRACE_ID.match(str(field(first, "trace_id")))
        assert field(last, "trace_id") == field(first, "trace_id")


def test_success_lines_use_the_configured_level_failures_always_error(
    logger: LoggerFixture,
) -> None:
    # The logger shows INFO and up; the hook logs successes at DEBUG, so only the failure is
    # written, still with the call's trace ID and latency.
    log, out = logger
    track_product_viewed(
        Client(
            [NamedProvider("ok"), NamedProvider("failing", fails=True)],
            hooks=[LoggingHook(log, level=logging.DEBUG)],
        )
    )
    (only,) = out.records
    assert only.getMessage() == "analytics event failed"
    assert TRACE_ID.match(str(field(only, "trace_id")))
    assert isinstance(field(only, "latency_ms"), float)


def test_identify_is_logged_with_trait_names(logger: LoggerFixture) -> None:
    log, out = logger
    Client([NamedProvider("ok")], hooks=[LoggingHook(log)]).identify("user-1", {"plan": "pro"})
    dispatch = out.records[0]
    assert field(dispatch, "event") == "$identify"
    assert field(dispatch, "operation") == "identify"
    assert field(dispatch, "properties") == ["plan"]
    assert out.messages() == ["analytics event", "analytics event delivered"]


def test_an_event_dropped_before_the_hook_leaves_no_line(logger: LoggerFixture) -> None:
    log, out = logger
    client = Client([NamedProvider("ok")], hooks=[SamplingHook(drop_all), LoggingHook(log)])
    track_product_viewed(client)
    assert out.records == []


def test_an_event_dropped_after_the_hook_logs_the_dispatch_and_the_drop(
    logger: LoggerFixture,
) -> None:
    log, out = logger
    client = Client([NamedProvider("ok")], hooks=[LoggingHook(log), SamplingHook(drop_all)])
    track_product_viewed(client)
    assert out.messages() == ["analytics event", "analytics event dropped"]
    dispatch, dropped = out.records
    assert field(dropped, "outcome") == "dropped"
    assert field(dropped, "drop_reason") == "sampling policy"
    assert field(dropped, "trace_id") == field(dispatch, "trace_id")


def test_passes_the_event_on_unchanged_and_keeps_earlier_hooks_metadata(
    logger: LoggerFixture,
) -> None:
    log, _ = logger
    seen: list[EventEnvelope] = []
    given: list[EventEnvelope] = []

    class Tagger(BaseHook):
        def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
            env = dataclasses.replace(hc.message, metadata={"consent": "granted"})
            given.append(env)
            return env

    class Recorder(BaseHook):
        def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
            seen.append(hc.message)
            return None

    Client([NamedProvider("ok")], hooks=[Tagger(), LoggingHook(log), Recorder()]).track(
        Event(name="Clicked", properties={"a": 1})
    )

    (env,) = seen
    assert env.event_name == "Clicked"
    assert env.properties == {"a": 1}
    assert env.metadata["consent"] == "granted"
    assert METADATA_KEY in env.metadata
    # The envelope the hook was given is not changed.
    assert dict(given[0].metadata) == {"consent": "granted"}


def test_writes_provider_lines_without_state_when_a_later_hook_drops_its_metadata(
    logger: LoggerFixture,
) -> None:
    log, out = logger

    class Replacer(BaseHook):
        def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
            return dataclasses.replace(hc.message, metadata={})

    Client([NamedProvider("ok")], hooks=[LoggingHook(log), Replacer()]).track(Event(name="Clicked"))
    (delivered,) = out.with_message("analytics event delivered")
    assert "trace_id" not in delivered.__dict__
    assert "latency_ms" not in delivered.__dict__


def test_keeps_lines_of_concurrent_calls_apart(logger: LoggerFixture) -> None:
    log, out = logger
    providers = [NamedProvider("a"), NamedProvider("b"), NamedProvider("failing", fails=True)]
    client = Client(providers, hooks=[LoggingHook(log)])
    threads = [threading.Thread(target=track_product_viewed, args=(client,)) for _ in range(20)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()

    per_trace: dict[object, int] = {}
    for r in out.records:
        per_trace[field(r, "trace_id")] = per_trace.get(field(r, "trace_id"), 0) + 1
    assert len(per_trace) == 20
    assert set(per_trace.values()) == {1 + len(providers)}


def test_default_logger_is_named_for_the_package() -> None:
    handler = Records()
    named = logging.getLogger("event_spec.analytics")
    named.addHandler(handler)
    # Unconfigured, it inherits the root logger's WARNING level, so INFO lines need this.
    named.setLevel(logging.INFO)
    try:
        hooks: Sequence[Hook] = [LoggingHook()]
        Client([NamedProvider("ok")], hooks=hooks).track(Event(name="Clicked"))
    finally:
        named.removeHandler(handler)
        named.setLevel(logging.NOTSET)
    assert [r.name for r in handler.records] == ["event_spec.analytics"] * 2
