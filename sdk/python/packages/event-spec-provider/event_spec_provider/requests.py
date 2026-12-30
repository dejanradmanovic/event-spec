"""Request bodies for the event-spec server: a batch of events, and the flush.

They match the Go provider's: the same fields, with empty optional ones left out, property
values keeping their JSON types, and RFC 3339 timestamps in Go's format. Tests compare them
with the Go provider's recorded bodies.
"""

from __future__ import annotations

import json
from collections.abc import Mapping, Sequence
from datetime import UTC, datetime

from event_spec import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    PageMessage,
    TrackMessage,
)

Payload = dict[str, object]


def track_event(msg: TrackMessage) -> Payload:
    return _drop_empty(
        {
            "type": "track",
            "message_id": msg.message_id,
            "event_name": msg.event_name,
            "properties": msg.properties,
            "context": _context(msg.context, msg.user_id, msg.anonymous_id),
            "timestamp": format_timestamp(msg.timestamp),
        },
        optional=("message_id", "properties"),
    )


def identify_event(msg: IdentifyMessage) -> Payload:
    # The user id is a top-level field here, not part of the context.
    return _drop_empty(
        {
            "type": "identify",
            "message_id": msg.message_id,
            "user_id": msg.user_id,
            "traits": msg.traits,
            "context": _context(msg.context, "", msg.anonymous_id),
            "timestamp": format_timestamp(msg.timestamp),
        },
        optional=("message_id", "user_id", "traits"),
    )


def group_event(msg: GroupMessage) -> Payload:
    return _drop_empty(
        {
            "type": "group",
            "message_id": msg.message_id,
            "group_id": msg.group_id,
            "traits": msg.traits,
            "context": _context(msg.context, msg.user_id, msg.anonymous_id),
            "timestamp": format_timestamp(msg.timestamp),
        },
        optional=("message_id", "traits"),
    )


def page_event(msg: PageMessage) -> Payload:
    return _drop_empty(
        {
            "type": "page",
            "message_id": msg.message_id,
            "name": msg.name,
            "properties": msg.properties,
            "context": _context(msg.context, msg.user_id, msg.anonymous_id),
            "timestamp": format_timestamp(msg.timestamp),
        },
        optional=("message_id", "properties"),
    )


def alias_event(msg: AliasMessage) -> Payload:
    # An alias carries no context.
    return _drop_empty(
        {
            "type": "alias",
            "message_id": msg.message_id,
            "user_id": msg.user_id,
            "previous_id": msg.previous_id,
            "timestamp": format_timestamp(msg.timestamp),
        },
        optional=("message_id", "user_id", "previous_id"),
    )


def flush_body(source: str) -> bytes:
    return encode({"source": source})


def batch_body(source: str, events: Sequence[bytes]) -> bytes:
    """The body of a batch of encoded events."""
    return b'{"source":' + encode(source) + b',"events":[' + b",".join(events) + b"]}"


def encode(value: object) -> bytes:
    """``value`` as JSON.

    Raises ``ValueError`` for a NaN or infinite number, which JSON can't represent, and
    ``TypeError`` for a value of a type it has no form for.
    """
    return json.dumps(value, allow_nan=False, ensure_ascii=False, separators=(",", ":")).encode()


def format_timestamp(ts: datetime) -> str:
    """RFC 3339, as Go formats it: fractional seconds without trailing zeros (or none at
    all), and ``Z`` for UTC. A naive datetime is taken to be UTC."""
    if ts.tzinfo is None:
        ts = ts.replace(tzinfo=UTC)
    fraction = f"{ts.microsecond:06d}".rstrip("0")
    text = ts.strftime("%Y-%m-%dT%H:%M:%S") + (f".{fraction}" if fraction else "")
    offset = ts.utcoffset()
    if not offset:
        return text + "Z"
    minutes = int(offset.total_seconds()) // 60
    sign = "+" if minutes >= 0 else "-"
    hours, minutes = divmod(abs(minutes), 60)
    return f"{text}{sign}{hours:02d}:{minutes:02d}"


def _context(mc: MessageContext, user_id: str, anonymous_id: str) -> Payload:
    """``user_id``, ``anonymous_id`` and ``attributes``, each left out when empty. The
    attributes are the message context put back under the attribute names the client took
    each field from, plus every extra context key, so the relay's client sees the attributes
    the app set and gives its providers the same context."""
    attributes: dict[str, object] = {}
    for name, text in (
        ("user_agent", mc.user_agent),
        ("ip_address", mc.ip_address),
        ("locale", mc.locale),
        ("timezone", mc.timezone),
    ):
        if text:
            attributes[name] = text
    for name, mapping in (
        ("library", mc.library),
        ("app", mc.app),
        ("device", mc.device),
        ("os", mc.os),
        ("network", mc.network),
        ("screen", mc.screen),
    ):
        if mapping:
            attributes[name] = dict(mapping)
    attributes.update(mc.extra)
    return _drop_empty(
        {"user_id": user_id, "anonymous_id": anonymous_id, "attributes": attributes},
        optional=("user_id", "anonymous_id", "attributes"),
    )


def _drop_empty(payload: Payload, optional: tuple[str, ...]) -> Payload:
    """Leaves out the ``optional`` fields that are empty, as Go's ``omitempty`` does."""
    return {
        k: dict(v) if isinstance(v, Mapping) else v
        for k, v in payload.items()
        if k not in optional or v
    }
