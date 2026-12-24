"""Maps messages to PostHog events and encodes them as the Go provider does."""

from __future__ import annotations

import json
import math
from collections.abc import Mapping
from dataclasses import dataclass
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

from .uuid5 import event_uuid

Message = TrackMessage | IdentifyMessage | GroupMessage | PageMessage | AliasMessage

_NO_DISTINCT_ID = "the call has neither a user ID nor an anonymous ID"


class EncodeError(ValueError):
    """A value has no JSON representation, such as ``NaN`` or an arbitrary object."""


class Ordered(dict[str, object]):
    """An object written in its own key order; every other object is sorted, as Go writes
    maps."""


@dataclass(frozen=True)
class Event:
    """A PostHog event, encoded when the call was made."""

    uuid: str
    body: bytes


def problem(msg: Message) -> str:
    """Why PostHog would drop the call for want of an ID, or ``""``."""
    if isinstance(msg, IdentifyMessage):
        return "" if msg.user_id else "identify needs a user ID"
    if isinstance(msg, GroupMessage):
        return "" if msg.group_id else "group needs a group ID"
    if isinstance(msg, AliasMessage):
        return "" if msg.user_id and msg.previous_id else "alias needs a user ID and a previous ID"
    return "" if msg.user_id or msg.anonymous_id else _NO_DISTINCT_ID


def event(msg: Message, group_type: str) -> Event:
    """The encoded PostHog event for ``msg``. Raises :class:`EncodeError` for a value JSON
    can't hold."""
    props: dict[str, object]
    if isinstance(msg, TrackMessage):
        name, distinct = msg.event_name, msg.user_id or msg.anonymous_id
        props = properties(msg.properties, msg.context)
    elif isinstance(msg, IdentifyMessage):
        name, distinct = "$identify", msg.user_id
        props = properties({}, msg.context)
        props["$set"] = dict(msg.traits)
        if msg.anonymous_id and msg.anonymous_id != msg.user_id:
            # Merges the anonymous person into the identified one.
            props["$anon_distinct_id"] = msg.anonymous_id
    elif isinstance(msg, GroupMessage):
        name = "$groupidentify"
        distinct = msg.user_id or msg.anonymous_id or f"${group_type}_{msg.group_id}"
        props = properties({}, msg.context)
        props |= {
            "$group_type": group_type,
            "$group_key": msg.group_id,
            "$group_set": dict(msg.traits),
        }
    elif isinstance(msg, PageMessage):
        name, distinct = "$pageview", msg.user_id or msg.anonymous_id
        props = properties(msg.properties, msg.context)
        for key, source in (("$current_url", "url"), ("$pathname", "path")):
            value = msg.properties.get(source)
            if isinstance(value, str) and value:
                props.setdefault(key, value)
        if msg.name:
            props.setdefault("name", msg.name)
    else:
        name, distinct = "$create_alias", msg.user_id
        props = properties({}, msg.context)
        props["alias"] = msg.previous_id
    uuid = event_uuid(msg.message_id)
    e = Ordered(
        event=name,
        uuid=uuid,
        distinct_id=distinct,
        timestamp=timestamp(msg.timestamp),
        properties=props,
    )
    return Event(uuid, encode(e))


def properties(props: Mapping[str, object], mc: MessageContext) -> dict[str, object]:
    """The call's properties, then its context as PostHog's standard properties, then its
    extra attributes as they are. A property the call sets keeps its value: the client has
    already resolved it by the event's property priority."""
    out: dict[str, object] = dict(props)

    def get(obj: Mapping[str, object] | None, key: str) -> object:
        return None if obj is None else obj.get(key)

    standard: dict[str, object] = {
        "$lib": get(mc.library, "name"),
        "$lib_version": get(mc.library, "version"),
        "$app_name": get(mc.app, "name"),
        "$app_version": get(mc.app, "version"),
        "$app_build": get(mc.app, "build"),
        "$app_namespace": get(mc.app, "namespace"),
        "$device_manufacturer": get(mc.device, "manufacturer"),
        "$device_model": get(mc.device, "model"),
        "$device_name": get(mc.device, "name"),
        "$device_type": get(mc.device, "type"),
        "$os_name": get(mc.os, "name"),
        "$os_version": get(mc.os, "version"),
        "$screen_width": get(mc.screen, "width"),
        "$screen_height": get(mc.screen, "height"),
        "$network_wifi": get(mc.network, "wifi"),
        "$network_cellular": get(mc.network, "cellular"),
        "$network_carrier": get(mc.network, "carrier"),
        "$locale": mc.locale,
        "$timezone": mc.timezone,
        "$raw_user_agent": mc.user_agent,
        "$ip": mc.ip_address,
    }
    for key, value in standard.items():
        if value is not None and value != "":
            out.setdefault(key, value)
    for key, value in mc.extra.items():
        out.setdefault(key, value)
    return out


def timestamp(ts: datetime) -> str:
    """UTC with millisecond precision, such as ``2026-01-01T12:00:00.123Z``. A naive time is
    taken as UTC."""
    if ts.tzinfo is None:
        ts = ts.replace(tzinfo=UTC)
    return ts.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%S.") + f"{ts.microsecond // 1000:03d}Z"


def encode(value: object) -> bytes:
    """Compact JSON written as Go's ``encoding/json`` writes it with HTML escaping off: an
    :class:`Ordered` object keeps its key order, every other object has its keys sorted,
    numbers are formatted as Go formats them, and U+2028 and U+2029 are escaped."""
    return _encode(value, "").encode()


def string(s: str) -> str:
    """``s`` as a JSON string, written as Go writes it."""
    return json.dumps(s, ensure_ascii=False).translate(_GO_ESCAPES)


def _encode(value: object, path: str) -> str:
    if value is None:
        return "null"
    if value is True:
        return "true"
    if value is False:
        return "false"
    if isinstance(value, str):
        return string(value)
    if isinstance(value, int):
        return str(value)
    if isinstance(value, float):
        return _float(value, path)
    if isinstance(value, Mapping):
        keys = list(value) if isinstance(value, Ordered) else sorted(value, key=str)
        return (
            "{"
            + ",".join(f"{string(str(k))}:{_encode(value[k], _join(path, k))}" for k in keys)
            + "}"
        )
    if isinstance(value, list | tuple):
        return "[" + ",".join(_encode(v, f"{path}[{i}]") for i, v in enumerate(value)) + "]"
    raise EncodeError(
        f"posthog: {path or 'value'} holds {type(value).__name__}, which cannot be encoded as JSON"
    )


def _join(path: str, key: object) -> str:
    return f"{path}.{key}" if path else str(key)


_GO_ESCAPES = str.maketrans({"\u2028": "\\u2028", "\u2029": "\\u2029"})


def _float(f: float, path: str) -> str:
    """Formats ``f`` as Go does: the shortest digits that round-trip, in plain notation from
    1e-6 up to 1e21 and in exponent notation (``1e+21``, ``1e-7``) outside it."""
    if not math.isfinite(f):
        raise EncodeError(f"posthog: {path or 'value'} holds {f}, which cannot be encoded as JSON")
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
