"""The built-in validation hook.

It checks event properties against the event's spec, and gates dispatch on the event's
lifecycle status: ``deleted`` events are blocked, ``deprecated`` ones log a warning and go
through, ``draft`` and unregistered events pass unchecked.

The checks are the ones an event spec can declare (``type``, ``required``, ``enum``,
``pattern``, ``minimum``, ``maximum``), with JSON Schema draft-07 semantics, the same as the
Go runtime's schema validation. They are implemented here rather than with a JSON Schema
library so the core package keeps no dependencies.
"""

from __future__ import annotations

import logging
import math
import re
from collections.abc import Callable, Mapping, Sequence
from dataclasses import dataclass, field
from enum import StrEnum
from functools import cache

from .client import EventStatus
from .context import AnalyticsContext
from .errors import EventSpecError
from .hooks import BaseHook, EventEnvelope, HookContext, HookHints


class PropertyType(StrEnum):
    STRING = "string"
    NUMBER = "number"
    INTEGER = "integer"
    BOOLEAN = "boolean"
    OBJECT = "object"
    ARRAY = "array"


@dataclass(frozen=True)
class PropertySchema:
    type: PropertyType
    required: bool = False
    enum: Sequence[str] = ()
    pattern: str = ""
    """A regular expression the value must match somewhere (not anchored, as in JSON
    Schema). Python's ``re`` dialect, which agrees with the ECMA-262 dialect JSON Schema uses
    for the patterns specs normally contain."""
    minimum: float | None = None
    maximum: float | None = None


class ValidationMode(StrEnum):
    """How the hook treats an event that fails validation; an event spec sets it with
    ``hooks.validation.mode``."""

    STRICT = "strict"
    """Drop it with :class:`ValidationError` (the default)."""
    WARN = "warn"
    """Log the violations at WARNING level and send it anyway."""


@dataclass(frozen=True)
class EventSchema:
    event_name: str
    properties: Mapping[str, PropertySchema] = field(default_factory=dict)
    status: EventStatus = EventStatus.ACTIVE
    mode: ValidationMode = ValidationMode.STRICT
    context_properties: Sequence[str] = ()
    """The spec's ``context_properties``: context properties the call's context must carry.
    A missing one is a violation. ``user_id`` and ``anonymous_id`` are the context's identity
    fields; any other name is a key of its ``attributes``."""


SchemaLookup = Callable[[str], EventSchema | None]
"""Returns an event's schema, or ``None`` for events without a spec (they pass through)."""


@dataclass(frozen=True)
class Violation:
    field: str
    message: str


class ValidationError(EventSpecError):
    """Raised for an event whose properties don't match its schema. Cancels the event."""

    def __init__(self, event_name: str, violations: Sequence[Violation]) -> None:
        self.event_name = event_name
        self.violations = tuple(violations)
        detail = "; ".join(f"{v.field}: {v.message}" if v.field else v.message for v in violations)
        super().__init__(f"event {event_name!r} failed schema validation: {detail}")


class DeletedEventError(EventSpecError):
    """Raised for an event whose spec status is ``deleted``, so a retired event still called
    somewhere fails loudly instead of silently losing data."""

    def __init__(self, event_name: str) -> None:
        self.event_name = event_name
        super().__init__(f"event {event_name!r} is deleted and cannot be dispatched")


class ValidationHook(BaseHook):
    """Validates properties and gates lifecycle status in the ``before`` stage.

    Deprecation warnings go to ``logger`` (default: the ``event_spec.validation`` logger) at
    WARNING level, once per call of a deprecated event. A logger, rather than
    ``warnings.warn``, because ``DeprecationWarning`` is hidden by default outside
    ``__main__`` and these calls happen in library and service code.
    """

    def __init__(self, lookup: SchemaLookup, logger: logging.Logger | None = None) -> None:
        self._lookup = lookup
        self._logger = logger or logging.getLogger("event_spec.validation")

    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        schema = self._lookup(hc.event_name)
        if schema is None:
            return None
        if schema.status is EventStatus.DELETED:
            raise DeletedEventError(hc.event_name)
        if schema.status is EventStatus.DEPRECATED:
            self._logger.warning(
                "event %r is deprecated; update its call sites", hc.event_name,
                extra={"event_name": hc.event_name},
            )  # fmt: skip
        if schema.status is EventStatus.DRAFT:
            return None
        violations = validate_properties(schema, hc.message.properties)
        violations += missing_context(schema.context_properties, hc.context)
        if violations and schema.mode is ValidationMode.WARN:
            self._logger.warning(
                "event %r failed schema validation; sending it anyway (validation mode warn): %s",
                hc.event_name, "; ".join(f"{v.field}: {v.message}" for v in violations),
                extra={"event_name": hc.event_name},
            )  # fmt: skip
            return None
        if violations:
            raise ValidationError(hc.event_name, violations)
        return None


def missing_context(
    context_properties: Sequence[str], context: AnalyticsContext
) -> list[Violation]:
    """A violation for each name in ``context_properties``, an event spec's
    ``context_properties``, that ``context`` doesn't carry. ``user_id`` and ``anonymous_id``
    are the context's identity fields; any other name is a key of its attributes."""
    missing: list[Violation] = []
    for name in context_properties:
        if name == "user_id":
            present = bool(context.user_id)
        elif name == "anonymous_id":
            present = bool(context.anonymous_id)
        else:
            present = context.attributes.get(name) is not None
        if not present:
            missing.append(Violation(f"context.{name}", "required context property is missing"))
    return missing


def validate_properties(schema: EventSchema, properties: Mapping[str, object]) -> list[Violation]:
    """Returns every violation of ``schema`` in ``properties``; empty when they are valid.
    Properties the schema doesn't declare are allowed."""
    violations: list[Violation] = []
    for name, prop in schema.properties.items():
        if name not in properties:
            if prop.required:
                violations.append(Violation(name, "is required"))
            continue
        violations.extend(_check(name, prop, properties[name]))
    return violations


def _check(name: str, prop: PropertySchema, value: object) -> list[Violation]:
    if not _has_type(value, prop.type):
        return [Violation(name, f"must be of type {prop.type.value}, got {_json_type(value)}")]
    out: list[Violation] = []
    if prop.enum and value not in prop.enum:
        allowed = ", ".join(repr(v) for v in prop.enum)
        out.append(Violation(name, f"must be one of {allowed}"))
    if prop.pattern and isinstance(value, str) and not _compiled(prop.pattern).search(value):
        out.append(Violation(name, f"must match pattern {prop.pattern!r}"))
    if _is_number(value):
        number = float(value)  # type: ignore[arg-type]
        if prop.minimum is not None and number < prop.minimum:
            out.append(Violation(name, f"must be >= {prop.minimum:g}"))
        if prop.maximum is not None and number > prop.maximum:
            out.append(Violation(name, f"must be <= {prop.maximum:g}"))
    return out


def _is_number(value: object) -> bool:
    # bool is an int subclass in Python, but true/false are not numbers in JSON.
    return isinstance(value, int | float) and not isinstance(value, bool)


def _has_type(value: object, t: PropertyType) -> bool:
    match t:
        case PropertyType.STRING:
            return isinstance(value, str)
        case PropertyType.BOOLEAN:
            return isinstance(value, bool)
        case PropertyType.NUMBER:
            return _is_number(value) and math.isfinite(float(value))  # type: ignore[arg-type]
        case PropertyType.INTEGER:
            # As in JSON Schema, 3.0 is an integer.
            return _is_number(value) and float(value).is_integer()  # type: ignore[arg-type]
        case PropertyType.OBJECT:
            return isinstance(value, Mapping)
        case PropertyType.ARRAY:
            return isinstance(value, list | tuple)


def _json_type(value: object) -> str:
    if value is None:
        return "null"
    if isinstance(value, bool):
        return "boolean"
    if isinstance(value, int):
        return "integer"
    if isinstance(value, float):
        return "number"
    if isinstance(value, str):
        return "string"
    if isinstance(value, Mapping):
        return "object"
    if isinstance(value, list | tuple):
        return "array"
    return type(value).__name__


@cache
def _compiled(pattern: str) -> re.Pattern[str]:
    return re.compile(pattern)
