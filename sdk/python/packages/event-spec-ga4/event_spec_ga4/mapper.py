"""Maps calls to Measurement Protocol events, checks what GA4 would drop, and encodes JSON as
the Go provider does."""

from __future__ import annotations

import json
import math
import re
from collections.abc import Mapping
from dataclasses import dataclass, field
from datetime import UTC, datetime
from decimal import Decimal

from event_spec import MessageContext, PageMessage, TrackMessage

from .config import MAX_PARAMS
from .errors import GA4Error

_MAX_NAME_LENGTH = 40
_MAX_USER_PROPERTY_NAME_LENGTH = 24
_MAX_USER_PROPERTY_VALUE_LENGTH = 36

_NAME = re.compile(r"[A-Za-z][A-Za-z0-9_]*")
"""The form of an event, parameter and user property name."""

_RESERVED_EVENTS = frozenset(
    {
        "ad_activeview",
        "ad_click",
        "ad_exposure",
        "ad_query",
        "ad_reward",
        "adunit_exposure",
        "app_clear_data",
        "app_exception",
        "app_install",
        "app_remove",
        "app_store_refund",
        "app_update",
        "app_upgrade",
        "dynamic_link_app_open",
        "dynamic_link_app_update",
        "dynamic_link_first_open",
        "error",
        "firebase_campaign",
        "firebase_in_app_message_action",
        "firebase_in_app_message_dismiss",
        "firebase_in_app_message_impression",
        "first_open",
        "first_visit",
        "notification_dismiss",
        "notification_foreground",
        "notification_open",
        "notification_receive",
        "notification_send",
        "os_update",
        "session_start",
        "user_engagement",
    }
)
"""The event names GA4 reserves."""

_APP_ONLY_EVENTS = frozenset({"ad_impression", "in_app_purchase", "screen_view"})
"""Event names allowed only for app data streams."""

_RESERVED_PREFIXES = ("firebase_", "ga_", "google_")
"""The prefixes GA4 reserves. A leading underscore is reserved too, which the name check
already rules out."""

_RESERVED_USER_PROPERTIES = frozenset(
    {
        "first_open_time",
        "first_visit_time",
        "last_deep_link_referrer",
        "user_id",
        "first_open_after_install",
    }
)

Call = TrackMessage | PageMessage


class EncodeError(ValueError):
    """A value has no JSON representation, such as ``NaN`` or an arbitrary object."""


@dataclass(frozen=True)
class Head:
    """The part of a request that is the same for every event in it, so events are batched by
    it."""

    client_id: str = ""
    app_instance_id: str = ""
    user_id: str = ""
    ip_override: str = ""
    user_properties: Mapping[str, object] = field(default_factory=dict)

    def body(self, events: list[str]) -> str:
        """The request's JSON with ``events``, each already encoded, in the Go provider's key
        order."""
        parts = []
        for key, value in (
            ("client_id", self.client_id),
            ("app_instance_id", self.app_instance_id),
            ("user_id", self.user_id),
            ("ip_override", self.ip_override),
        ):
            if value:
                parts.append(f'"{key}":{string(value)}')
        if self.user_properties:
            props = {k: {"value": v} for k, v in self.user_properties.items()}
            parts.append(f'"user_properties":{encode(props)}')
        parts.append('"events":[' + ",".join(events) + "]")
        return "{" + ",".join(parts) + "}"


def map_call(msg: Call, web: bool, max_value: int) -> tuple[Head, str]:
    """The call's request head and encoded event. Raises :class:`GA4Error` for a call GA4
    would drop. ``web`` is whether the stream is a web data stream; ``max_value`` is the
    longest a nested value's JSON may be."""
    if isinstance(msg, PageMessage):
        op, name = "page", "page_view"
        # url, referrer and title are renamed, replacing a property of the new name.
        renames = {"url": "page_location", "referrer": "page_referrer", "title": "page_title"}
        source = msg.properties or {}
        props: dict[str, object] = {k: v for k, v in source.items() if k not in renames}
        for old, new in renames.items():
            if old in source:
                props[new] = source[old]
        if msg.name:
            props["page_title"] = msg.name
    else:
        op, name = "track", msg.event_name
        props = dict(msg.properties or {})
        _check_event_name(name, web)
    if not msg.anonymous_id:
        id_field = "client_id" if web else "app_instance_id"
        raise GA4Error(f"ga4: the {op} call has no anonymous ID; GA4 needs one as the {id_field}")
    ctx: MessageContext = msg.context
    head = Head(
        client_id=msg.anonymous_id if web else "",
        app_instance_id="" if web else msg.anonymous_id,
        user_id=msg.user_id,
        ip_override=(ctx.ip_address or "") if ctx else "",
    )
    parts = [f'"name":{string(name)}']
    params = _check_params(op, props, max_value)
    if params:
        parts.append(f'"params":{_encode_or_fail(params)}')
    parts.append(f'"timestamp_micros":{_micros(msg.timestamp)}')
    return head, "{" + ",".join(parts) + "}"


def _encode_or_fail(value: object) -> str:
    try:
        return encode(value)
    except EncodeError as err:
        raise GA4Error(f"ga4: encode: {err}") from None


def _micros(ts: datetime) -> int:
    if ts.tzinfo is None:
        ts = ts.replace(tzinfo=UTC)
    delta = ts - datetime(1970, 1, 1, tzinfo=UTC)
    return (delta.days * 86_400 + delta.seconds) * 1_000_000 + delta.microseconds


def _check_event_name(name: str, web: bool) -> None:
    _check_name("event name", name, _MAX_NAME_LENGTH)
    if name in _RESERVED_EVENTS:
        raise GA4Error(f'ga4: the event name "{name}" is reserved by GA4')
    if web and name in _APP_ONLY_EVENTS:
        raise GA4Error(f'ga4: the event "{name}" is only allowed for app data streams')


def _check_name(what: str, name: str, max_length: int) -> None:
    """Raises for a name GA4 would drop: too long, or not a letter followed by letters, digits
    and underscores."""
    if len(name) > max_length:
        raise GA4Error(
            f'ga4: the {what} "{name}" is {len(name)} characters; GA4 takes at most {max_length}'
        )
    if not _NAME.fullmatch(name):
        raise GA4Error(
            f'ga4: the {what} "{name}" must start with a letter and hold only letters, digits'
            " and underscores"
        )


def _reserved_prefix(name: str) -> bool:
    return name.startswith(_RESERVED_PREFIXES)


def _check_params(op: str, params: Mapping[str, object], max_value: int) -> dict[str, object]:
    """The event's parameters as GA4 gets them: without the ``None`` ones, which carry nothing,
    and with each object or array other than items as its JSON, a string of at most
    ``max_value`` characters."""
    out: dict[str, object] = {}
    for key in sorted(params):
        value = params[key]
        if value is None:
            continue
        _check_name("parameter name", key, _MAX_NAME_LENGTH)
        if _reserved_prefix(key) or key == "firebase_conversion":
            raise GA4Error(f'ga4: the parameter name "{key}" is reserved by GA4')
        if key == "items":
            out[key] = _check_items(op, value, max_value)
        else:
            out[key] = _param_value(f'the {op} call\'s parameter "{key}"', value, max_value)
    if len(out) > MAX_PARAMS:
        raise GA4Error(
            f"ga4: the {op} call has {len(out)} parameters; GA4 takes at most {MAX_PARAMS}"
        )
    return out


def _check_items(op: str, value: object, max_value: int) -> list[dict[str, object]]:
    """An ecommerce items array: objects whose values are strings, numbers and booleans, or
    nested values sent as their JSON."""
    if not isinstance(value, list | tuple):
        raise GA4Error(
            f"ga4: the {op} call's items parameter is {kind(value)}; GA4 takes an array of objects"
        )
    out = []
    for i, item in enumerate(value):
        if not isinstance(item, Mapping):
            raise GA4Error(f"ga4: the {op} call's items[{i}] is {kind(item)}; GA4 takes an object")
        clean: dict[str, object] = {}
        for key in sorted(item, key=str):
            iv = item[key]
            if iv is None:
                continue
            k = str(key)
            _check_name("item parameter name", k, _MAX_NAME_LENGTH)
            clean[k] = _param_value(f"the {op} call's items[{i}].{k}", iv, max_value)
        out.append(clean)
    return out


def user_properties(traits: Mapping[str, object]) -> dict[str, object]:
    """Identify traits as GA4 user properties: without the ``None`` ones, a boolean as
    ``"true"`` or ``"false"``, and an object or array as its JSON. GA4 takes only strings and
    numbers, a string of at most 36 characters."""
    out: dict[str, object] = {}
    for key in sorted(traits or {}):
        value = traits[key]
        if value is None:
            continue
        _check_name("user property name", key, _MAX_USER_PROPERTY_NAME_LENGTH)
        if key in _RESERVED_USER_PROPERTIES or _reserved_prefix(key):
            raise GA4Error(f'ga4: the user property name "{key}" is reserved by GA4')
        if isinstance(value, bool):
            value = "true" if value else "false"
        elif _nested(value):
            try:
                value = encode(value)
            except EncodeError as err:
                raise GA4Error(
                    f'ga4: the user property "{key}" can\'t be sent as JSON: {err}'
                ) from None
        elif not _scalar(value):
            raise GA4Error(
                f'ga4: the user property "{key}" is {kind(value)}; GA4 takes a string or a number'
            )
        if isinstance(value, str) and len(value) > _MAX_USER_PROPERTY_VALUE_LENGTH:
            raise GA4Error(
                f'ga4: the user property "{key}" is {len(value)} characters; GA4 takes at most'
                f" {_MAX_USER_PROPERTY_VALUE_LENGTH}"
            )
        out[key] = value
    return out


def _param_value(what: str, value: object, max_value: int) -> object:
    """``value`` as a parameter value: a string, a boolean or a number as it is, and an object
    or array as its JSON, which must be at most ``max_value`` characters."""
    if _scalar(value):
        return value
    if not _nested(value):
        raise GA4Error(f"ga4: {what} is {kind(value)}; GA4 takes strings, numbers and booleans")
    try:
        s = encode(value)
    except EncodeError as err:
        raise GA4Error(f"ga4: {what} can't be sent as JSON: {err}") from None
    if len(s) > max_value:
        raise GA4Error(
            f"ga4: {what} is {len(s)} characters as JSON; GA4 takes at most {max_value}. "
            "Send its fields as parameters of their own with dotted paths in provider_overrides"
        )
    return s


def _nested(value: object) -> bool:
    """Whether ``value`` is an object or an array, which GA4 gets as its JSON."""
    return isinstance(value, Mapping | list | tuple)


def _scalar(value: object) -> bool:
    """Whether ``value`` is a string, a boolean or a finite number."""
    if isinstance(value, str | bool | int):
        return True
    if isinstance(value, float):
        return math.isfinite(value)
    if isinstance(value, Decimal):
        return value.is_finite()
    return False


def kind(value: object) -> str:
    if isinstance(value, Mapping):
        return "an object"
    if isinstance(value, list | tuple):
        return "an array"
    if isinstance(value, float | Decimal):
        return "a number" if _scalar(value) else "not a finite number"
    if isinstance(value, int):
        return "a number"
    return f"a {type(value).__name__}"


def encode(value: object) -> str:
    """Compact JSON written as Go's ``encoding/json`` writes it with HTML escaping off: object
    keys sorted, numbers formatted as Go formats them, U+2028 and U+2029 escaped. A datetime is
    its ISO 8601 time in UTC."""
    return _encode(value)


def string(s: str) -> str:
    """``s`` as a JSON string, written as Go writes it."""
    return json.dumps(s, ensure_ascii=False).translate(_GO_ESCAPES)


def _encode(value: object) -> str:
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
        return _float(value)
    if isinstance(value, Decimal):
        if not value.is_finite():
            raise EncodeError(f"unsupported value: {value}")
        return format(value, "f")
    if isinstance(value, datetime):
        ts = value if value.tzinfo else value.replace(tzinfo=UTC)
        ts = ts.astimezone(UTC)
        return string(ts.strftime("%Y-%m-%dT%H:%M:%S.") + f"{ts.microsecond // 1000:03d}Z")
    if isinstance(value, Mapping):
        keys = sorted(value, key=str)
        return "{" + ",".join(f"{string(str(k))}:{_encode(value[k])}" for k in keys) + "}"
    if isinstance(value, list | tuple):
        return "[" + ",".join(_encode(v) for v in value) + "]"
    raise EncodeError(f"unsupported value: {type(value).__name__}")


_GO_ESCAPES = str.maketrans({"\u2028": "\\u2028", "\u2029": "\\u2029"})


def _float(f: float) -> str:
    """Formats ``f`` as Go does: the shortest digits that round-trip, in plain notation from
    1e-6 up to 1e21 and in exponent notation (``1e+21``, ``1e-7``) outside it."""
    if not math.isfinite(f):
        raise EncodeError(f"unsupported value: {f}")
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
