"""Maps calls to Mixpanel events and profile updates, and encodes them as the Go provider
does."""

from __future__ import annotations

import json
import math
import re
import uuid
from collections.abc import Mapping
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta
from decimal import Decimal

from event_spec import GroupMessage, IdentifyMessage, MessageContext, TrackMessage

from .config import MixpanelApi

Message = TrackMessage | IdentifyMessage | GroupMessage

_EPOCH = datetime(1970, 1, 1, tzinfo=UTC)

_INVALID_IDS = frozenset(
    {
        "anon",
        "anonymous",
        "nil",
        "none",
        "null",
        "n/a",
        "na",
        "undefined",
        "unknown",
        "<nil>",
        "0",
        "-1",
        "true",
        "false",
        "[]",
        "{}",
        "00000000-0000-0000-0000-000000000000",
    }
)
"""The values Mixpanel rejects as an ``$insert_id``."""

_INSERT_ID = re.compile(r"[A-Za-z0-9-]{0,36}")


class EncodeError(ValueError):
    """A value has no JSON representation, such as ``NaN`` or an arbitrary object."""


class Ordered(dict[str, object]):
    """An object written in its own key order; every other object is sorted, as Go writes
    maps."""


@dataclass(frozen=True)
class Call:
    """One call, encoded when it was made: an event, or a user or group profile update, or
    both updates for a group call with a user."""

    event: bytes | None = None
    profile: bytes | None = None
    group: bytes | None = None


def problem(msg: Message) -> str:
    """Why Mixpanel would reject the call for want of an ID, or ``""``."""
    if isinstance(msg, IdentifyMessage):
        return "" if msg.user_id else "identify needs a user ID"
    if isinstance(msg, GroupMessage):
        return "" if msg.group_id else "group needs a group ID"
    return ""


def call(msg: Message, token: str, group_key: str, api: MixpanelApi) -> Call:
    """The encoded requests for ``msg``. For ``/track``, an event carries the token. Raises
    :class:`EncodeError` for a value JSON can't hold."""
    if isinstance(msg, IdentifyMessage):
        return Call(
            profile=encode(
                Ordered({"$token": token, "$distinct_id": msg.user_id, "$set": dict(msg.traits)})
            )
        )
    if isinstance(msg, GroupMessage):
        group = Ordered(
            {
                "$token": token,
                "$group_key": group_key,
                "$group_id": msg.group_id,
                "$set": dict(msg.traits),
            }
        )
        profile = None
        if msg.user_id:
            # Makes the user a member of the group, as Mixpanel's own SDKs do.
            profile = encode(
                Ordered(
                    {
                        "$token": token,
                        "$distinct_id": msg.user_id,
                        "$union": {group_key: [msg.group_id]},
                    }
                )
            )
        return Call(profile=profile, group=encode(group))
    props = properties(msg.properties, msg.context, api)
    props["time"] = milliseconds(msg.timestamp)
    props["distinct_id"] = msg.user_id or msg.anonymous_id
    props["$insert_id"] = insert_id(msg.message_id)
    # Simplified ID Merge links the anonymous and the identified user through these.
    if msg.user_id:
        props["$user_id"] = msg.user_id
    if msg.anonymous_id:
        props["$device_id"] = msg.anonymous_id
    if api is MixpanelApi.TRACK:
        props["token"] = token
    return Call(event=encode(Ordered({"event": msg.event_name, "properties": props})))


def properties(
    props: Mapping[str, object], mc: MessageContext, api: MixpanelApi
) -> dict[str, object]:
    """The call's properties, then its context as Mixpanel's default properties, then its
    extra attributes as they are. A property the call sets keeps its value: the client has
    already resolved it by the event's property priority."""
    out: dict[str, object] = dict(props)

    def get(obj: Mapping[str, object] | None, key: str) -> object:
        return None if obj is None else obj.get(key)

    # Without one, /import would place the event at the sender's address: a server's. /track
    # places it at the request's address, which in an app is the user's.
    ip = mc.ip_address or ("0" if api is MixpanelApi.IMPORT else None)
    standard: dict[str, object] = {
        "mp_lib": get(mc.library, "name"),
        "$lib_version": get(mc.library, "version"),
        "$app_version_string": get(mc.app, "version"),
        "$app_build_number": get(mc.app, "build"),
        "$manufacturer": get(mc.device, "manufacturer"),
        "$model": get(mc.device, "model"),
        "$device": get(mc.device, "name"),
        "$os": get(mc.os, "name"),
        "$os_version": get(mc.os, "version"),
        "$screen_width": get(mc.screen, "width"),
        "$screen_height": get(mc.screen, "height"),
        "$wifi": get(mc.network, "wifi"),
        "$carrier": get(mc.network, "carrier"),
        "$mp_user_agent": mc.user_agent,
        "ip": ip,
    }
    for key, value in standard.items():
        if value is not None and value != "":
            out.setdefault(key, value)
    for key, value in mc.extra.items():
        out.setdefault(key, value)
    return out


def insert_id(message_id: str) -> str:
    """The ``$insert_id`` Mixpanel deduplicates an event by. A message ID Mixpanel accepts, at
    most 36 letters, digits and dashes, is used as is; any other is turned into a UUID version
    5 in the URL namespace, so every SDK and every retry sends the same one. A call without a
    message ID gets a random UUID."""
    if not message_id:
        return str(uuid.uuid4())
    if _INSERT_ID.fullmatch(message_id) and message_id.lower() not in _INVALID_IDS:
        return message_id
    return str(uuid.uuid5(uuid.NAMESPACE_URL, message_id))


def milliseconds(ts: datetime) -> int:
    """Milliseconds since the Unix epoch, truncated as Go's ``UnixMilli`` does. A naive time is
    taken as UTC."""
    if ts.tzinfo is None:
        ts = ts.replace(tzinfo=UTC)
    return (ts - _EPOCH) // timedelta(milliseconds=1)


def encode_list(items: list[bytes]) -> bytes:
    """A JSON array of encoded values."""
    return b"[" + b",".join(items) + b"]"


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
        f"mixpanel: {path or 'value'} holds {type(value).__name__}, which cannot be encoded as JSON"
    )


def _join(path: str, key: object) -> str:
    return f"{path}.{key}" if path else str(key)


_GO_ESCAPES = str.maketrans({"\u2028": "\\u2028", "\u2029": "\\u2029"})


def _float(f: float, path: str) -> str:
    """Formats ``f`` as Go does: the shortest digits that round-trip, in plain notation from
    1e-6 up to 1e21 and in exponent notation (``1e+21``, ``1e-7``) outside it."""
    if not math.isfinite(f):
        raise EncodeError(f"mixpanel: {path or 'value'} holds {f}, which cannot be encoded as JSON")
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
