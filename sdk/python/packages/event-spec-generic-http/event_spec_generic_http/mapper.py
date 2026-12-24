"""Maps messages to the HTTP contract's event objects and encodes them as Go does."""

from __future__ import annotations

import json
import math
from collections.abc import Mapping
from datetime import UTC, datetime
from decimal import Decimal

from event_spec import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    PageMessage,
    TrackMessage,
)

Message = TrackMessage | IdentifyMessage | GroupMessage | PageMessage | AliasMessage

_FIELDS = (
    "type",
    "message_id",
    "timestamp",
    "event_name",
    "name",
    "user_id",
    "anonymous_id",
    "group_id",
    "previous_id",
    "properties",
    "traits",
    "context",
)
"""An event's fields in the order the Go provider writes them."""


class EncodeError(ValueError):
    """A value has no JSON representation, such as ``NaN`` or an arbitrary object."""


class _Event(dict[str, object]):
    """An event object, written in its own field order; every other object is sorted."""


def operation(msg: Message) -> str:
    if isinstance(msg, TrackMessage):
        return "track"
    if isinstance(msg, IdentifyMessage):
        return "identify"
    if isinstance(msg, GroupMessage):
        return "group"
    if isinstance(msg, PageMessage):
        return "page"
    return "alias"


def encode_event(msg: Message) -> bytes:
    """The encoded event object for ``msg``. Raises :class:`EncodeError` for a value JSON
    can't hold."""
    return encode(event(msg))


def event(msg: Message) -> dict[str, object]:
    """The event object for ``msg``. Empty ids are left out; ``properties`` and ``traits``
    are always present, and ``name`` always is for a page."""
    e: dict[str, object] = {
        "type": operation(msg),
        "message_id": msg.message_id,
        "timestamp": timestamp(msg.timestamp),
        "user_id": msg.user_id,
        "context": context(msg.context),
    }
    if isinstance(msg, TrackMessage):
        e |= {
            "event_name": msg.event_name,
            "anonymous_id": msg.anonymous_id,
            "properties": dict(msg.properties),
        }
    elif isinstance(msg, IdentifyMessage):
        e |= {"anonymous_id": msg.anonymous_id, "traits": dict(msg.traits)}
    elif isinstance(msg, GroupMessage):
        e |= {
            "anonymous_id": msg.anonymous_id,
            "group_id": msg.group_id,
            "traits": dict(msg.traits),
        }
    elif isinstance(msg, PageMessage):
        e |= {
            "anonymous_id": msg.anonymous_id,
            "name": msg.name,
            "properties": dict(msg.properties),
        }
    else:
        e["previous_id"] = msg.previous_id
    out = _Event()
    for key in _FIELDS:
        if key not in e:
            continue
        value = e[key]
        if value == "" and key not in ("name", "timestamp", "type"):
            continue
        out[key] = value
    return out


def context(mc: MessageContext) -> dict[str, object]:
    """Flattens the message context into one object. Its standard fields keep their usual
    names (library, app, device, os, network, screen, locale, timezone, user_agent, ip); any
    other context property sits beside them under its own key, and a standard field wins over
    a property of the same name."""
    out: dict[str, object] = dict(mc.extra)
    objects = {
        "library": mc.library,
        "app": mc.app,
        "device": mc.device,
        "os": mc.os,
        "network": mc.network,
        "screen": mc.screen,
    }
    for key, obj in objects.items():
        if obj:
            out[key] = dict(obj)
    strings = {
        "locale": mc.locale,
        "timezone": mc.timezone,
        "user_agent": mc.user_agent,
        "ip": mc.ip_address,
    }
    for key, text in strings.items():
        if text:
            out[key] = text
    return out


def timestamp(ts: datetime) -> str:
    """UTC with millisecond precision, such as ``2026-01-01T12:00:00.123Z``. A naive time is
    taken as UTC."""
    if ts.tzinfo is None:
        ts = ts.replace(tzinfo=UTC)
    return ts.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%S.") + f"{ts.microsecond // 1000:03d}Z"


def encode(value: object) -> bytes:
    """Compact JSON written as Go's ``encoding/json`` writes it with HTML escaping off: an
    event keeps its field order, every other object has its keys sorted, numbers are
    formatted as Go formats them, and U+2028 and U+2029 are escaped."""
    return _encode(value, "").encode()


def _encode(value: object, path: str) -> str:
    if value is None:
        return "null"
    if value is True:
        return "true"
    if value is False:
        return "false"
    if isinstance(value, str):
        return _string(value)
    if isinstance(value, int):
        return str(value)
    if isinstance(value, float):
        return _float(value, path)
    if isinstance(value, Mapping):
        # An event's own keys are already in order; every other object is sorted, as Go
        # writes maps.
        keys = list(value) if isinstance(value, _Event) else sorted(value, key=str)
        return (
            "{"
            + ",".join(f"{_string(str(k))}:{_encode(value[k], _join(path, k))}" for k in keys)
            + "}"
        )
    if isinstance(value, list | tuple):
        return "[" + ",".join(_encode(v, f"{path}[{i}]") for i, v in enumerate(value)) + "]"
    raise EncodeError(
        f"generic-http: {path or 'value'} holds {type(value).__name__}, which cannot be "
        "encoded as JSON"
    )


def _join(path: str, key: object) -> str:
    return f"{path}.{key}" if path else str(key)


_GO_ESCAPES = str.maketrans({"\u2028": "\\u2028", "\u2029": "\\u2029"})


def _string(s: str) -> str:
    return json.dumps(s, ensure_ascii=False).translate(_GO_ESCAPES)


def _float(f: float, path: str) -> str:
    """Formats ``f`` as Go does: the shortest digits that round-trip, in plain notation from
    1e-6 up to 1e21 and in exponent notation (``1e+21``, ``1e-7``) outside it."""
    if not math.isfinite(f):
        raise EncodeError(
            f"generic-http: {path or 'value'} holds {f}, which cannot be encoded as JSON"
        )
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
