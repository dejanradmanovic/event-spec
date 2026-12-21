"""The hook protocol: middleware around every event.

Ordering is governance-first. ``before`` runs global hooks, then client hooks, then provider
hooks, **once** per event, and gates every provider. ``after``, ``error`` and ``finally_``
run once **per provider result**, in reverse order.
"""

from __future__ import annotations

from collections.abc import Mapping
from dataclasses import dataclass, field
from typing import Literal, Protocol, runtime_checkable

from .context import AnalyticsContext

Operation = Literal["track", "identify", "group", "page", "alias"]
HookHints = Mapping[str, object]


@dataclass(frozen=True)
class EventEnvelope:
    """The event as ``before`` hooks see it.

    ``properties`` is the client's own copy of the caller's mapping, so a hook can't change
    what the caller passed in. To change the event, return a new envelope from ``before``
    (``dataclasses.replace(hc.message, properties={...})``); it replaces the event for every
    later hook and for the providers.
    """

    event_name: str
    properties: Mapping[str, object]
    context: AnalyticsContext
    metadata: Mapping[str, object] = field(default_factory=dict)


@dataclass(frozen=True)
class HookContext:
    """What a hook is told about the event being processed.

    In ``before``, ``message`` is the current :class:`EventEnvelope`. ``provider`` is set
    only in ``after``, ``error`` and ``finally_``.
    """

    operation: Operation
    event_name: str
    context: AnalyticsContext
    message: EventEnvelope
    provider: str = ""


@dataclass(frozen=True)
class HookResult:
    """The outcome for one provider, passed to ``after`` and ``finally_``."""

    delivered: bool
    dropped: bool = False
    error: Exception | None = None


@runtime_checkable
class Hook(Protocol):
    """Middleware for the event pipeline. Subclass :class:`BaseHook` to implement only the
    stages you need."""

    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        """Runs once, before any provider. Return an envelope to replace the event, ``None``
        to keep it. Raise :class:`~event_spec.errors.EventDroppedError` to drop the event
        quietly, or any other exception to cancel it with that error."""
        ...

    def after(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
        """Runs per provider that accepted the event, in reverse hook order."""
        ...

    def error(self, hc: HookContext, err: Exception, hints: HookHints) -> None:
        """Runs per provider that failed, in reverse hook order. Exceptions raised here are
        logged and swallowed."""
        ...

    def finally_(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
        """Always runs after ``after`` or ``error``, in reverse hook order. (Named with a
        trailing underscore because ``finally`` is a keyword.)"""
        ...


class BaseHook:
    """A hook whose stages all do nothing. Subclass it and override what you need."""

    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        return None

    def after(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
        return None

    def error(self, hc: HookContext, err: Exception, hints: HookHints) -> None:
        return None

    def finally_(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
        return None
