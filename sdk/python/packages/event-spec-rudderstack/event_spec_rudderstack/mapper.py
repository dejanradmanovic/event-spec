"""Maps calls to RudderStack messages, and encodes them as the Go provider does."""

from __future__ import annotations

import json
import math
import uuid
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

Message = TrackMessage | IdentifyMessage | GroupMessage | PageMessage | AliasMessage

_NO_ID = "the call has neither a user ID nor an anonymous ID"


class EncodeError(ValueError):
    """A value has no JSON representation, such as ``NaN`` or an arbitrary object."""


class Ordered(dict[str, object]):
    """An object written in its own key order; every other object is sorted, as Go writes
    maps."""


def op(msg: Message) -> str:
    """The RudderStack message type, which is the call's name."""
    if isinstance(msg, IdentifyMessage):
        return "identify"
    if isinstance(msg, GroupMessage):
        return "group"
    if isinstance(msg, PageMessage):
        return "page"
    if isinstance(msg, AliasMessage):
        return "alias"
    return "track"


def problem(msg: Message) -> str:
    """Why RudderStack would reject the call, or ``""``."""
    if isinstance(msg, AliasMessage):
        if not msg.user_id or not msg.previous_id:
            return "alias needs a user ID and a previous ID"
        return ""
    if isinstance(msg, GroupMessage) and not msg.group_id:
        return "group needs a group ID"
    if not msg.user_id and not msg.anonymous_id:
        return _NO_ID
    return ""


SENT_AT_BYTES = len('"2006-01-02T15:04:05.000Z"')
"""The size of a ``sentAt`` value as JSON: an ISO 8601 time in quotes."""


@dataclass(frozen=True)
class Encoded:
    """One call, encoded when it was made as the JSON of its RudderStack message around its
    ``sentAt``, which is set when the message is sent: ``head`` ends with ``"sentAt":`` and
    ``tail`` starts with the comma after it."""

    head: bytes
    tail: bytes

    @property
    def size(self) -> int:
        """The message's size in bytes once ``sentAt`` is in."""
        return len(self.head) + SENT_AT_BYTES + len(self.tail)

    def with_sent_at(self, sent_at: str) -> bytes:
        """The message's JSON with its ``sentAt`` set."""
        return self.head + f'"{sent_at}"'.encode() + self.tail


def message(msg: Message, channel: str) -> Encoded:
    """The call as a RudderStack message, encoded, with the Go provider's field order: type,
    messageId, channel, originalTimestamp and sentAt, then the IDs and the call's own fields,
    then context. As RudderStack's own SDKs do, it carries the call's time as
    ``originalTimestamp`` and the send time as ``sentAt``, from which RudderStack corrects the
    time for the sender's clock skew; it sets no ``timestamp``, which RudderStack would keep as
    sent. Empty IDs and names are left out; ``properties`` and ``traits`` are always
    objects."""
    before = Ordered(
        type=op(msg),
        messageId=msg.message_id or str(uuid.uuid4()),
        channel=channel,
        originalTimestamp=timestamp(msg.timestamp),
    )
    out = Ordered()
    if msg.user_id:
        out["userId"] = msg.user_id
    if not isinstance(msg, AliasMessage) and msg.anonymous_id:
        out["anonymousId"] = msg.anonymous_id
    if isinstance(msg, TrackMessage) and msg.event_name:
        out["event"] = msg.event_name
    if isinstance(msg, PageMessage) and msg.name:
        out["name"] = msg.name
    if isinstance(msg, GroupMessage) and msg.group_id:
        out["groupId"] = msg.group_id
    if isinstance(msg, AliasMessage) and msg.previous_id:
        out["previousId"] = msg.previous_id
    if isinstance(msg, TrackMessage | PageMessage):
        out["properties"] = dict(msg.properties or {})
    if isinstance(msg, IdentifyMessage | GroupMessage):
        out["traits"] = dict(msg.traits or {})
    out["context"] = context(msg.context)
    return Encoded(head=encode(before)[:-1] + b',"sentAt":', tail=b"," + encode(out)[1:])


def context(mc: MessageContext) -> dict[str, object]:
    """The call's context in RudderStack's context object, whose keys and sub-keys are the ones
    the runtime collects: library, app, device, os, network and screen as they are, then
    locale, timezone, userAgent and ip, then the call's extra attributes, which don't replace
    a key already set."""
    out: dict[str, object] = {}
    maps: tuple[tuple[str, Mapping[str, object] | None], ...] = (
        ("library", mc.library),
        ("app", mc.app),
        ("device", mc.device),
        ("os", mc.os),
        ("network", mc.network),
        ("screen", mc.screen),
    )
    for key, value in maps:
        if value:
            out[key] = dict(value)
    strings = (
        ("locale", mc.locale),
        ("timezone", mc.timezone),
        ("userAgent", mc.user_agent),
        ("ip", mc.ip_address),
    )
    for key, text in strings:
        if text:
            out[key] = text
    for key, attribute in (mc.extra or {}).items():
        out.setdefault(key, attribute)
    return out


def timestamp(ts: datetime) -> str:
    """ISO 8601 in UTC with milliseconds, such as ``2026-01-01T12:00:00.123Z``. A naive time
    is taken as UTC."""
    if ts.tzinfo is None:
        ts = ts.replace(tzinfo=UTC)
    ts = ts.astimezone(UTC)
    return ts.strftime("%Y-%m-%dT%H:%M:%S.") + f"{ts.microsecond // 1000:03d}Z"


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
        f"rudderstack: {path or 'value'} holds {type(value).__name__}, which cannot be encoded"
        " as JSON"
    )


def _join(path: str, key: object) -> str:
    return f"{path}.{key}" if path else str(key)


_GO_ESCAPES = str.maketrans({"\u2028": "\\u2028", "\u2029": "\\u2029"})


def _float(f: float, path: str) -> str:
    """Formats ``f`` as Go does: the shortest digits that round-trip, in plain notation from
    1e-6 up to 1e21 and in exponent notation (``1e+21``, ``1e-7``) outside it."""
    if not math.isfinite(f):
        raise EncodeError(
            f"rudderstack: {path or 'value'} holds {f}, which cannot be encoded as JSON"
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
