"""Maps event-spec messages to Amplitude's batch API payload and encodes it.

The encoding matches the Go provider byte for byte: the same field order, sorted property
keys, compact separators, numbers formatted the way Go formats them, and ``<``, ``>``, ``&``,
U+2028 and U+2029 escaped. Tests compare it against the Go provider's recorded bodies.
"""

from __future__ import annotations

import json
import math
from collections.abc import Mapping
from datetime import UTC, datetime, timedelta
from decimal import Decimal
from typing import TypeAlias

from event_spec import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    PageMessage,
    TrackMessage,
)

MAX_STRING_CHARS = 1024
"""Amplitude truncates longer strings; the provider does it first, as the Go provider does."""

AmplitudeEvent: TypeAlias = dict[str, object]
"""One event of the batch payload, its keys in the order they are encoded."""

Message: TypeAlias = TrackMessage | IdentifyMessage | GroupMessage | PageMessage | AliasMessage

_EPOCH = datetime(1970, 1, 1, tzinfo=UTC)
_MILLISECOND = timedelta(milliseconds=1)


def map_track(msg: TrackMessage) -> AmplitudeEvent:
    return _event(
        msg.context,
        user_id=msg.user_id,
        device_id=msg.anonymous_id,
        event_type=msg.event_name,
        time=_millis(msg.timestamp),
        event_properties=_coerce_mapping(msg.properties),
        insert_id=msg.message_id,
    )


def map_identify(msg: IdentifyMessage) -> AmplitudeEvent:
    return _event(
        msg.context,
        user_id=msg.user_id,
        device_id=msg.anonymous_id,
        event_type="$identify",
        time=_millis(msg.timestamp),
        user_properties={"$set": _coerce_mapping(msg.traits)},
        insert_id=msg.message_id,
    )


def map_group(msg: GroupMessage) -> AmplitudeEvent:
    return _event(
        msg.context,
        user_id=msg.user_id,
        device_id=msg.anonymous_id,
        event_type="$groupidentify",
        time=_millis(msg.timestamp),
        group_type="group",
        group_value=msg.group_id,
        group_properties={"$set": _coerce_mapping(msg.traits)},
        insert_id=msg.message_id,
    )


def map_alias(msg: AliasMessage) -> AmplitudeEvent:
    """An ``$identify`` that links ``previous_id`` (as ``device_id``) to ``user_id``, which
    merges the two identities in Amplitude."""
    return _event(
        msg.context,
        user_id=msg.user_id,
        device_id=msg.previous_id,
        event_type="$identify",
        time=_millis(msg.timestamp),
        insert_id=msg.message_id,
    )


def encode_batch(api_key: str, events: list[AmplitudeEvent]) -> bytes:
    """The request body for Amplitude's batch endpoint.

    Raises ``ValueError`` for a NaN or infinite number, and ``TypeError`` for a value JSON
    can't represent, as the Go provider fails to encode them.
    """
    encoded = ",".join(
        "{" + ",".join(f"{_encode_string(k)}:{_encode(v)}" for k, v in ev.items()) + "}"
        for ev in events
    )
    return f'{{"api_key":{_encode_string(api_key)},"events":[{encoded}]}}'.encode()


# Field order of the payload's events: the order of the Go provider's struct fields.
_FIELDS = (
    "user_id",
    "device_id",
    "event_type",
    "time",
    "event_properties",
    "user_properties",
    "group_type",
    "group_value",
    "group_properties",
    "insert_id",
    "ip",
    "language",
    "os_name",
    "platform",
)
_ALWAYS = frozenset({"event_type", "time"})


def _event(context: MessageContext, **fields: object) -> AmplitudeEvent:
    fields.update(_context_fields(context))
    props = fields.get("event_properties")
    if context.extra:
        # A key that is also an event property keeps the property's value: the client has
        # already resolved it by the event's property_priority.
        merged = dict(props) if isinstance(props, dict) else {}
        for key, value in context.extra.items():
            if key not in merged:
                merged[key] = _coerce(value)
        fields["event_properties"] = merged
    # Empty fields are left out, as the Go provider's `omitempty` does.
    return {k: fields[k] for k in _FIELDS if k in fields and (k in _ALWAYS or fields[k])}


def _context_fields(context: MessageContext) -> dict[str, object]:
    out: dict[str, object] = {"ip": context.ip_address, "language": context.locale}
    os_name = (context.os or {}).get("name")
    if isinstance(os_name, str):
        out["os_name"] = os_name
    platform = (context.app or {}).get("platform")
    if isinstance(platform, str):
        out["platform"] = platform
    return out


def _millis(ts: datetime) -> int:
    if ts.tzinfo is None:
        ts = ts.replace(tzinfo=UTC)
    return (ts - _EPOCH) // _MILLISECOND


def _coerce_mapping(values: Mapping[str, object]) -> dict[str, object]:
    return {key: _coerce(value) for key, value in values.items()}


def _coerce(value: object) -> object:
    """Truncates strings to :data:`MAX_STRING_CHARS` code points, recursively."""
    if isinstance(value, str):
        return value[:MAX_STRING_CHARS]
    if isinstance(value, Mapping):
        return _coerce_mapping(value)
    if isinstance(value, list | tuple):
        return [_coerce(v) for v in value]
    return value


def _encode(value: object) -> str:
    if value is None:
        return "null"
    if value is True:
        return "true"
    if value is False:
        return "false"
    if isinstance(value, str):
        return _encode_string(value)
    if isinstance(value, int):
        return str(value)
    if isinstance(value, float):
        return _encode_float(value)
    if isinstance(value, Mapping):
        # Sorted by key, as Go encodes maps. Only the payload's own objects, encoded in
        # encode_batch, keep their field order.
        items = sorted((str(k), v) for k, v in value.items())
        return "{" + ",".join(f"{_encode_string(k)}:{_encode(v)}" for k, v in items) + "}"
    if isinstance(value, list | tuple):
        return "[" + ",".join(_encode(v) for v in value) + "]"
    raise TypeError(f"amplitude: cannot encode a value of type {type(value).__name__}")


_GO_ESCAPES = str.maketrans(
    {"<": "\\u003c", ">": "\\u003e", "&": "\\u0026", "\u2028": "\\u2028", "\u2029": "\\u2029"}
)


def _encode_string(s: str) -> str:
    return json.dumps(s, ensure_ascii=False).translate(_GO_ESCAPES)


def _encode_float(f: float) -> str:
    """Formats ``f`` as Go's encoding/json does: the shortest digits that round-trip, in
    plain notation from 1e-6 up to 1e21 and in exponent notation (``1e+21``, ``1e-7``)
    outside it."""
    if not math.isfinite(f):
        raise ValueError(f"amplitude: cannot encode {f} in JSON")
    if f == 0:
        return "-0" if math.copysign(1, f) < 0 else "0"
    shortest = Decimal(repr(f)).normalize()
    if 1e-6 <= abs(f) < 1e21:
        return format(shortest, "f")
    sign, digits, exponent = shortest.as_tuple()
    assert isinstance(exponent, int)
    mantissa = "".join(map(str, digits))
    exp = exponent + len(mantissa) - 1
    if len(mantissa) > 1:
        mantissa = mantissa[0] + "." + mantissa[1:]
    return f"{'-' if sign else ''}{mantissa}e{'+' if exp >= 0 else '-'}{abs(exp)}"
