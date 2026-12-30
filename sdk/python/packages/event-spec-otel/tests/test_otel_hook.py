from __future__ import annotations

from collections.abc import Iterator

import pytest
from event_spec_otel import (
    DROP_REASON,
    ERROR_TYPE,
    EVENT_NAME,
    OPERATION,
    OUTCOME,
    PROVIDER,
    USER_ID,
    OtelHook,
    trace_context_headers,
)
from event_spec_provider import EventSpecConfig, EventSpecProvider
from opentelemetry import context, trace
from opentelemetry.sdk.trace import ReadableSpan, TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter
from opentelemetry.trace import SpanKind, StatusCode
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator

from event_spec import (
    AnalyticsContext,
    BaseHook,
    Client,
    Event,
    EventSchema,
    Hook,
    HookContext,
    PropertySchema,
    PropertyType,
    ProviderConfig,
    RetryConfig,
    SamplingHook,
    SamplingPolicy,
    SamplingStrategy,
    TrackMessage,
    TrackOptions,
    ValidationError,
    ValidationHook,
)
from tests.conftest import CaptureProvider
from tests.http_server import Server


@pytest.fixture
def exporter() -> InMemorySpanExporter:
    return InMemorySpanExporter()


@pytest.fixture
def tracer_provider(exporter: InMemorySpanExporter) -> Iterator[TracerProvider]:
    tp = TracerProvider()
    tp.add_span_processor(SimpleSpanProcessor(exporter))
    yield tp
    tp.shutdown()


def named(exporter: InMemorySpanExporter, name: str) -> ReadableSpan:
    spans = exporter.get_finished_spans()
    found = [s for s in spans if s.name == name]
    assert found, f"no span {name} in {[s.name for s in spans]}"
    return found[0]


def parent_id(span: ReadableSpan) -> int | None:
    return span.parent.span_id if span.parent is not None else None


def drop_all() -> SamplingHook:
    return SamplingHook(lambda _: SamplingPolicy(SamplingStrategy.RANDOM, 0.0))


def test_records_a_call_span_under_the_current_span_with_a_child_per_provider(
    exporter: InMemorySpanExporter, tracer_provider: TracerProvider
) -> None:
    client = Client(
        providers=[
            CaptureProvider(name="ok"),
            CaptureProvider(name="failing", fail_with=RuntimeError("backend down")),
        ],
        hooks=[OtelHook(tracer_provider)],
    )
    with tracer_provider.get_tracer("test").start_as_current_span("request") as parent:
        client.track(
            Event("Product Viewed"),
            TrackOptions(context=AnalyticsContext(user_id="user-1")),
        )

    spans = exporter.get_finished_spans()
    assert len(spans) == 4
    call = named(exporter, "analytics track")
    assert parent_id(call) == parent.get_span_context().span_id
    assert call.context.trace_id == parent.get_span_context().trace_id
    assert call.kind is SpanKind.INTERNAL
    assert call.attributes is not None
    assert call.attributes[EVENT_NAME] == "Product Viewed"
    assert call.attributes[OPERATION] == "track"
    assert USER_ID not in call.attributes
    assert OUTCOME not in call.attributes
    assert call.status.status_code is StatusCode.UNSET

    ok = named(exporter, "analytics track ok")
    assert parent_id(ok) == call.context.span_id
    assert ok.attributes is not None
    assert ok.attributes[PROVIDER] == "ok"
    assert ok.attributes[OUTCOME] == "delivered"

    failed = named(exporter, "analytics track failing")
    assert parent_id(failed) == call.context.span_id
    assert failed.attributes is not None
    assert failed.attributes[OUTCOME] == "failed"
    assert failed.attributes[ERROR_TYPE] == "RuntimeError"
    assert failed.status.status_code is StatusCode.ERROR
    assert failed.status.description == "backend down"
    assert [e.name for e in failed.events] == ["exception"]

    # Spans are exported as they end: the call span ends after every provider span.
    assert [s.name for s in spans][-2:] == ["analytics track", "request"]


def test_ends_every_span_when_every_provider_fails(
    exporter: InMemorySpanExporter, tracer_provider: TracerProvider
) -> None:
    client = Client(
        providers=[
            CaptureProvider(name="a", fail_with=RuntimeError("down")),
            CaptureProvider(name="b", fail_with=RuntimeError("down")),
        ],
        hooks=[OtelHook(tracer_provider)],
    )
    client.track(Event("Clicked"))
    assert sorted(s.name for s in exporter.get_finished_spans()) == [
        "analytics track",
        "analytics track a",
        "analytics track b",
    ]


def test_records_the_user_id_only_when_asked_to(
    exporter: InMemorySpanExporter, tracer_provider: TracerProvider
) -> None:
    client = Client(
        providers=[CaptureProvider(name="ok")],
        hooks=[OtelHook(tracer_provider, record_user_id=True)],
    )
    client.track(Event("Clicked"), TrackOptions(context=AnalyticsContext(user_id="user-1")))
    call = named(exporter, "analytics track")
    assert call.attributes is not None
    assert call.attributes[USER_ID] == "user-1"


def test_traces_the_other_operations(
    exporter: InMemorySpanExporter, tracer_provider: TracerProvider
) -> None:
    client = Client(providers=[CaptureProvider(name="ok")], hooks=[OtelHook(tracer_provider)])
    client.identify("user-1", {"plan": "pro"})
    call = named(exporter, "analytics identify")
    assert call.attributes is not None
    assert call.attributes[EVENT_NAME] == "$identify"
    named(exporter, "analytics identify ok")


def test_records_an_event_dropped_after_the_hook_as_dropped_not_as_an_error(
    exporter: InMemorySpanExporter, tracer_provider: TracerProvider
) -> None:
    client = Client(
        providers=[CaptureProvider(name="ok")], hooks=[OtelHook(tracer_provider), drop_all()]
    )
    result = client.track_detailed(Event("Clicked"))
    assert result.dropped
    (call,) = exporter.get_finished_spans()
    assert call.attributes is not None
    assert call.attributes[OUTCOME] == "dropped"
    assert "sampling" in str(call.attributes[DROP_REASON])
    assert call.status.status_code is StatusCode.UNSET
    assert call.events == ()


def test_leaves_no_span_for_an_event_dropped_before_the_hook(
    exporter: InMemorySpanExporter, tracer_provider: TracerProvider
) -> None:
    client = Client(
        providers=[CaptureProvider(name="ok")], hooks=[drop_all(), OtelHook(tracer_provider)]
    )
    assert client.track_detailed(Event("Clicked")).dropped
    assert exporter.get_finished_spans() == ()


def test_records_an_invalid_event_as_dropped(
    exporter: InMemorySpanExporter, tracer_provider: TracerProvider
) -> None:
    schema = EventSchema("Clicked", {"button": PropertySchema(PropertyType.STRING, required=True)})
    client = Client(
        providers=[CaptureProvider(name="ok")],
        hooks=[OtelHook(tracer_provider), ValidationHook(lambda _: schema)],
    )
    with pytest.raises(ValidationError):
        client.track(Event("Clicked", {"other": 1}))
    (call,) = exporter.get_finished_spans()
    assert call.attributes is not None
    assert call.attributes[OUTCOME] == "dropped"
    assert "button" in str(call.attributes[DROP_REASON])
    assert call.status.status_code is StatusCode.UNSET


def test_ends_its_own_spans_when_another_hook_makes_its_span_current(
    exporter: InMemorySpanExporter, tracer_provider: TracerProvider
) -> None:
    other = tracer_provider.get_tracer("other")

    class OtherSpanHook(BaseHook):
        def call_scope(self, hc: HookContext) -> object:
            return other.start_as_current_span("other")

        def provider_scope(self, hc: HookContext) -> object:
            return other.start_as_current_span("other provider")

    hooks: list[Hook] = [OtelHook(tracer_provider), OtherSpanHook()]
    Client(providers=[CaptureProvider(name="ok")], hooks=hooks).track(Event("Clicked"))
    provider_span = named(exporter, "analytics track ok")
    assert provider_span.attributes is not None
    assert provider_span.attributes[OUTCOME] == "delivered"
    assert len(exporter.get_finished_spans()) == 4


def test_changes_nothing_without_an_sdk(exporter: InMemorySpanExporter) -> None:
    provider = CaptureProvider(name="ok")
    # No tracer provider: the global one, a no-op because none is set.
    Client(providers=[provider], hooks=[OtelHook()]).track(Event("Clicked", {"a": 1}))
    assert [dict(m.properties) for m in provider.tracks] == [{"a": 1}]
    assert context.get_current() == context.Context()
    assert not trace.get_current_span().get_span_context().is_valid


def test_the_providers_requests_carry_the_current_trace_context(
    exporter: InMemorySpanExporter, tracer_provider: TracerProvider, server: Server
) -> None:
    """The provider sends calls in batches, so its requests carry the span around the flush."""
    server.default_status = 202
    provider = EventSpecProvider(
        EventSpecConfig(
            base_url=server.url,
            api_key="key",
            source="test",
            provider_config=ProviderConfig(
                retry=RetryConfig(max_retries=0),
                request_headers=trace_context_headers(TraceContextTextMapPropagator()),
            ),
        )
    )
    client = Client(providers=[provider], hooks=[OtelHook(tracer_provider)])
    client.identify("user-1", {"plan": "pro"})
    with tracer_provider.get_tracer("test").start_as_current_span("flush"):
        client.flush()

    span = named(exporter, "flush")
    request = server.requests[0]
    headers = {k.lower(): v for k, v in request.headers.items()}
    trace_id = format(span.context.trace_id, "032x")
    span_id = format(span.context.span_id, "016x")
    # version-trace-span-flags; the flags carry the sampled bit (and, with newer SDKs, the
    # random-trace-ID bit).
    version, sent_trace, sent_span, flags = headers["traceparent"].split("-")
    assert (version, sent_trace, sent_span) == ("00", trace_id, span_id)
    assert int(flags, 16) & 1
    assert headers["authorization"] == "Bearer key"  # the provider's own headers are kept


def test_trace_context_headers_add_nothing_outside_a_trace() -> None:
    assert dict(trace_context_headers(TraceContextTextMapPropagator())()) == {}


def test_a_message_reaches_the_provider_unchanged(tracer_provider: TracerProvider) -> None:
    provider = CaptureProvider(name="ok")
    Client(providers=[provider], hooks=[OtelHook(tracer_provider)]).track(
        Event("Clicked", {"a": 1})
    )
    (message,) = provider.tracks
    assert isinstance(message, TrackMessage)
    assert dict(message.properties) == {"a": 1}
