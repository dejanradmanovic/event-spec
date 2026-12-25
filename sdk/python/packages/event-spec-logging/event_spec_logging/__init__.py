"""Logging hook for the event-spec runtime.

:class:`LoggingHook` writes one line when a call is dispatched, then one per provider:
delivered or dropped at the configured level, failed at ``ERROR``. A call a later hook drops
(:class:`~event_spec.EventDroppedError`, such as sampling) gets a dropped line with the hook's
``drop_reason``. Every line of a call carries
the same ``trace_id``. The fields are passed as ``extra``, so they are attributes of the log
record and a structured formatter writes them as fields.
"""

from __future__ import annotations

import dataclasses
import logging
import secrets
import time
from collections.abc import Callable, Iterator
from contextlib import AbstractContextManager, contextmanager
from dataclasses import dataclass

from event_spec import (
    BaseHook,
    EventDroppedError,
    EventEnvelope,
    HookContext,
    HookHints,
    HookResult,
)

__all__ = ["METADATA_KEY", "LoggingHook", "TraceIdFunc"]

TraceIdFunc = Callable[[HookContext], str | None]
"""Returns the active trace's ID, or ``None`` (or ``""``) to have one generated."""

METADATA_KEY = "event-spec.logging"
"""Key under which ``before`` leaves the call's state in the envelope's metadata."""


@dataclass(frozen=True)
class _CallState:
    trace_id: str
    start_ns: int


class LoggingHook(BaseHook):
    """Logs every analytics call and each provider's outcome.

    Only property names are logged unless ``property_values`` is set, because analytics
    properties often carry personal data.

    Register it after hooks that drop events, such as sampling, to log only the events that
    are sent: a hook that drops an event before this one leaves no line, and one that drops it
    after leaves the dispatch line and a dropped line with its reason.

    :param logger: where lines are written. Defaults to the ``event_spec.analytics`` logger.
    :param level: level of the dispatch, delivered and dropped lines. Failures always use
        ``logging.ERROR``.
    :param property_values: log property names and values instead of names only. Only set it
        where the logs may hold the personal data that analytics properties can carry.
    :param trace_id: returns the active trace's ID. When it returns ``None`` or ``""``, a random
        W3C-format ID is generated per call.
    """

    def __init__(
        self,
        logger: logging.Logger | None = None,
        *,
        level: int = logging.INFO,
        property_values: bool = False,
        trace_id: TraceIdFunc | None = None,
    ) -> None:
        self._logger = logger if logger is not None else logging.getLogger("event_spec.analytics")
        self._level = level
        self._property_values = property_values
        self._trace_id = trace_id

    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        state = _CallState(
            trace_id=self._active_trace_id(hc) or secrets.token_hex(16),
            start_ns=time.perf_counter_ns(),
        )
        env = hc.message
        if self._logger.isEnabledFor(self._level):
            fields: dict[str, object] = {
                "event": hc.event_name,
                "operation": hc.operation,
                "user_id": hc.context.user_id,
                "anonymous_id": hc.context.anonymous_id,
            }
            if env.properties:
                fields["properties"] = (
                    dict(env.properties) if self._property_values else sorted(env.properties)
                )
            fields["trace_id"] = state.trace_id
            self._logger.log(self._level, "analytics event", extra=fields)

        # A new envelope: the one this hook was given, and its metadata, are left unchanged.
        return dataclasses.replace(env, metadata={**env.metadata, METADATA_KEY: state})

    def call_scope(self, hc: HookContext) -> AbstractContextManager[object] | None:
        """Logs a drop by a later hook, as it leaves the call."""
        if not self._logger.isEnabledFor(self._level):
            return None
        return self._call(hc)

    @contextmanager
    def _call(self, hc: HookContext) -> Iterator[None]:
        try:
            yield
        except EventDroppedError as err:
            fields: dict[str, object] = {
                "event": hc.event_name,
                "operation": hc.operation,
                "outcome": "dropped",
            }
            if err.reason:
                fields["drop_reason"] = err.reason
            state = hc.message.metadata.get(METADATA_KEY)
            trace_id = (
                state.trace_id if isinstance(state, _CallState) else self._active_trace_id(hc)
            )
            if trace_id:
                fields["trace_id"] = trace_id
            self._logger.log(self._level, "analytics event dropped", extra=fields)
            raise

    def after(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
        if not self._logger.isEnabledFor(self._level):
            return
        if result.dropped:
            self._logger.log(
                self._level, "analytics event dropped", extra=self._outcome(hc, "dropped")
            )
        else:
            self._logger.log(
                self._level, "analytics event delivered", extra=self._outcome(hc, "delivered")
            )

    def error(self, hc: HookContext, err: Exception, hints: HookHints) -> None:
        if not self._logger.isEnabledFor(logging.ERROR):
            return
        fields = self._outcome(hc, "failed")
        fields["error"] = str(err) or type(err).__name__
        self._logger.error("analytics event failed", exc_info=err, extra=fields)

    def _outcome(self, hc: HookContext, outcome: str) -> dict[str, object]:
        fields: dict[str, object] = {
            "event": hc.event_name,
            "operation": hc.operation,
            "provider": hc.provider,
            "outcome": outcome,
        }
        state = hc.message.metadata.get(METADATA_KEY)
        if isinstance(state, _CallState):
            fields["latency_ms"] = (time.perf_counter_ns() - state.start_ns) // 1_000 / 1_000
        # Without state (a later hook replaced the envelope and dropped its metadata), fall
        # back to the active trace's ID, and never generate one, which would match no other line.
        trace_id = state.trace_id if isinstance(state, _CallState) else self._active_trace_id(hc)
        if trace_id:
            fields["trace_id"] = trace_id
        return fields

    def _active_trace_id(self, hc: HookContext) -> str | None:
        if self._trace_id is None:
            return None
        return self._trace_id(hc) or None
