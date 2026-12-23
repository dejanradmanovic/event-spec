"""OpenTelemetry hook for the event-spec runtime.

:class:`OtelHook` records a span per analytics call, a child of the current span, and a child
span per provider with its outcome. Providers, and the requests they make, run with their span
current. :func:`trace_context_headers`, set as a provider's ``request_headers``, adds the trace
context to those requests. Without an OpenTelemetry SDK, the spans are no-ops.
"""

from __future__ import annotations

from collections.abc import Callable, Iterator, Mapping
from contextlib import AbstractContextManager, contextmanager

from opentelemetry import context, propagate, trace
from opentelemetry.propagators.textmap import TextMapPropagator
from opentelemetry.trace import (
    NoOpTracerProvider,
    ProxyTracerProvider,
    Span,
    SpanKind,
    Status,
    StatusCode,
    TracerProvider,
)

from event_spec import BaseHook, HookContext, HookHints, HookResult

__all__ = [
    "DROP_REASON",
    "ERROR_TYPE",
    "EVENT_NAME",
    "OPERATION",
    "OUTCOME",
    "PROVIDER",
    "SCOPE_NAME",
    "USER_ID",
    "OtelHook",
    "trace_context_headers",
]

SCOPE_NAME = "event_spec_otel"
"""Instrumentation scope of the hook's tracer."""

# Span attribute keys. They are the same in every event-spec SDK.
EVENT_NAME = "analytics.event.name"
"""Event name; ``$identify``, ``$group``, ``$page`` or ``$alias`` for the other operations."""
OPERATION = "analytics.operation"
"""``track``, ``identify``, ``group``, ``page`` or ``alias``."""
PROVIDER = "analytics.provider"
"""Provider name, on provider spans."""
OUTCOME = "analytics.outcome"
"""``delivered``, ``failed`` or ``dropped``."""
DROP_REASON = "analytics.drop_reason"
"""Why a hook dropped the event, on call spans."""
ERROR_TYPE = "error.type"
"""Semantic convention: the type of a provider's error."""
USER_ID = "user.id"
"""Semantic convention: the user ID, only with ``record_user_id=True``."""


class OtelHook(BaseHook):
    """Traces analytics calls with OpenTelemetry.

    ``tracer_provider`` defaults to the global one. Its tracer is created here, and the
    OpenTelemetry API hands out a proxy until an SDK is set, so the hook can be created before
    your SDK setup runs.

    ``record_user_id`` records the merged analytics context's user ID as ``user.id`` on call
    spans. It is off by default: a user ID is personal data, and traces are often kept and
    shared more widely than analytics data.
    """

    def __init__(
        self,
        tracer_provider: TracerProvider | None = None,
        *,
        record_user_id: bool = False,
    ) -> None:
        self._tracer = trace.get_tracer(SCOPE_NAME, tracer_provider=tracer_provider)
        self._tracer_provider = tracer_provider
        # Set once a real SDK is seen. The global tracer provider can be set only once, so it
        # never goes back to a no-op.
        self._live = tracer_provider is not None and not _is_noop(tracer_provider)
        self._record_user_id = record_user_id
        # The provider span is kept under a key of this hook's own, so its stages find it even
        # if another hook makes its own span the current one.
        self._provider_key = context.create_key("event-spec.otel.provider")

    def call_scope(self, hc: HookContext) -> AbstractContextManager[object] | None:
        """Runs the rest of the call with the call span current, and ends it after every
        provider. A call a later hook dropped (sampling) or cancelled (validation) is recorded
        as dropped, not as an error."""
        if self._inert():
            return None
        return self._call(hc)

    @contextmanager
    def _call(self, hc: HookContext) -> Iterator[None]:
        span = self._tracer.start_span(f"analytics {hc.operation}", kind=SpanKind.INTERNAL)
        if span.is_recording():
            span.set_attribute(EVENT_NAME, hc.event_name)
            span.set_attribute(OPERATION, hc.operation)
            if self._record_user_id and hc.context.user_id:
                span.set_attribute(USER_ID, hc.context.user_id)
        with trace.use_span(
            span, end_on_exit=True, record_exception=False, set_status_on_exception=False
        ):
            try:
                yield
            except Exception as err:
                if span.is_recording():
                    span.set_attribute(OUTCOME, "dropped")
                    span.set_attribute(DROP_REASON, str(err) or type(err).__name__)
                raise

    def provider_scope(self, hc: HookContext) -> AbstractContextManager[object] | None:
        """Runs one provider's call, and its ``after``, ``error`` and ``finally_``, with the
        provider span current, and ends the span after them."""
        if self._inert():
            return None
        return self._provider(hc)

    @contextmanager
    def _provider(self, hc: HookContext) -> Iterator[None]:
        span = self._tracer.start_span(
            f"analytics {hc.operation} {hc.provider}", kind=SpanKind.INTERNAL
        )
        if span.is_recording():
            span.set_attribute(EVENT_NAME, hc.event_name)
            span.set_attribute(OPERATION, hc.operation)
            span.set_attribute(PROVIDER, hc.provider)
        with trace.use_span(span, end_on_exit=True):
            token = context.attach(context.set_value(self._provider_key, span))
            try:
                yield
            finally:
                context.detach(token)

    def _inert(self) -> bool:
        """True without an SDK, when every span would be a no-op: the call then runs as it
        would without the hook. Checked on each call until an SDK is set."""
        if self._live:
            return False
        if self._tracer_provider is not None:
            return True
        self._live = not _is_noop(trace.get_tracer_provider())
        return not self._live

    def _provider_span(self) -> Span | None:
        span = context.get_value(self._provider_key)
        return span if isinstance(span, Span) else None

    def after(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
        span = self._provider_span()
        if span is not None:
            span.set_attribute(OUTCOME, "dropped" if result.dropped else "delivered")

    def error(self, hc: HookContext, err: Exception, hints: HookHints) -> None:
        span = self._provider_span()
        if span is None or not span.is_recording():
            return
        span.set_attribute(OUTCOME, "failed")
        span.set_attribute(ERROR_TYPE, _qualified_name(type(err)))
        span.record_exception(err)
        span.set_status(Status(StatusCode.ERROR, str(err)))


def trace_context_headers(
    propagator: TextMapPropagator | None = None,
) -> Callable[[], Mapping[str, str]]:
    """Returns a ``ProviderConfig.request_headers`` function that adds the current trace
    context to every provider request, using ``propagator`` or the global one, looked up on
    each request::

        EventSpecProvider(EventSpecConfig(..., provider_config=ProviderConfig(
            request_headers=trace_context_headers())))

    Not needed with ``opentelemetry-instrumentation-urllib``, which adds the headers to every
    request the providers send.
    """

    def headers() -> Mapping[str, str]:
        carrier: dict[str, str] = {}
        (propagator or propagate.get_global_textmap()).inject(carrier)
        return carrier

    return headers


def _is_noop(provider: TracerProvider) -> bool:
    return isinstance(provider, ProxyTracerProvider | NoOpTracerProvider)


def _qualified_name(cls: type) -> str:
    if cls.__module__ == "builtins":
        return cls.__qualname__
    return f"{cls.__module__}.{cls.__qualname__}"
