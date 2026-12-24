from __future__ import annotations

import logging

import pytest

from event_spec import (
    AnalyticsContext,
    Client,
    DeletedEventError,
    Event,
    EventEnvelope,
    EventSchema,
    EventStatus,
    HookContext,
    PropertySchema,
    PropertyType,
    ValidationError,
    ValidationHook,
    ValidationMode,
)
from event_spec.validation import validate_properties
from tests.conftest import CaptureProvider

ORDER = EventSchema(
    "Order Completed",
    {
        "order_id": PropertySchema(PropertyType.STRING, required=True, pattern=r"^ord_\d+$"),
        "total": PropertySchema(PropertyType.NUMBER, required=True, minimum=0),
        "items": PropertySchema(PropertyType.INTEGER, maximum=100),
        "currency": PropertySchema(PropertyType.STRING, enum=("EUR", "USD")),
        "gift": PropertySchema(PropertyType.BOOLEAN),
        "meta": PropertySchema(PropertyType.OBJECT),
        "tags": PropertySchema(PropertyType.ARRAY),
    },
)


def hc(event: str, props: dict[str, object]) -> HookContext:
    ctx = AnalyticsContext()
    return HookContext("track", event, ctx, EventEnvelope(event, props, ctx))


def schema_for(status: EventStatus) -> EventSchema:
    return EventSchema("E", {"x": PropertySchema(PropertyType.STRING, required=True)}, status)


def test_valid_payload_passes() -> None:
    props: dict[str, object] = {
        "order_id": "ord_1",
        "total": 0,
        "items": 3.0,
        "currency": "EUR",
        "gift": False,
        "meta": {"k": 1},
        "tags": ["a"],
        "undeclared": object(),
    }
    assert validate_properties(ORDER, props) == []


def test_every_violation_is_reported() -> None:
    props: dict[str, object] = {
        "order_id": "ORD-1",
        "items": 101,
        "currency": "GBP",
        "gift": 1,
        "meta": [],
    }
    violations = {v.field: v.message for v in validate_properties(ORDER, props)}
    assert violations == {
        "order_id": "must match pattern '^ord_\\\\d+$'",
        "total": "is required",
        "items": "must be <= 100",
        "currency": "must be one of 'EUR', 'USD'",
        "gift": "must be of type boolean, got integer",
        "meta": "must be of type object, got array",
    }


@pytest.mark.parametrize(
    ("ptype", "value", "ok"),
    [
        (PropertyType.NUMBER, True, False),
        (PropertyType.INTEGER, True, False),
        (PropertyType.INTEGER, 2.5, False),
        (PropertyType.NUMBER, float("nan"), False),
        (PropertyType.STRING, None, False),
        (PropertyType.NUMBER, -1.5, True),
    ],
)
def test_json_type_semantics(ptype: PropertyType, value: object, ok: bool) -> None:
    schema = EventSchema("E", {"v": PropertySchema(ptype)})
    assert (validate_properties(schema, {"v": value}) == []) is ok


def test_minimum_violation() -> None:
    [v] = validate_properties(ORDER, {"order_id": "ord_1", "total": -0.01})
    assert (v.field, v.message) == ("total", "must be >= 0")


def test_hook_raises_validation_error() -> None:
    hook = ValidationHook(lambda name: ORDER if name == ORDER.event_name else None)
    with pytest.raises(ValidationError) as info:
        hook.before(hc("Order Completed", {"order_id": "ord_1"}), {})
    assert info.value.event_name == "Order Completed"
    assert "total: is required" in str(info.value)


def test_deleted_event_is_blocked_before_any_provider() -> None:
    p = CaptureProvider()
    client = Client([p], hooks=[ValidationHook(lambda _: schema_for(EventStatus.DELETED))])
    with pytest.raises(DeletedEventError, match="'E' is deleted"):
        client.track(Event("E", {"x": "valid"}))
    assert p.tracks == []


def test_deprecated_event_warns_and_goes_through(caplog: pytest.LogCaptureFixture) -> None:
    p = CaptureProvider()
    client = Client([p], hooks=[ValidationHook(lambda _: schema_for(EventStatus.DEPRECATED))])
    with caplog.at_level(logging.WARNING, logger="event_spec.validation"):
        client.track(Event("E", {"x": "valid"}))
    assert len(p.tracks) == 1
    [record] = caplog.records
    assert record.levelno == logging.WARNING
    assert "deprecated" in record.getMessage()


def test_deprecated_event_is_still_validated() -> None:
    hook = ValidationHook(lambda _: schema_for(EventStatus.DEPRECATED), logging.getLogger("t"))
    with pytest.raises(ValidationError):
        hook.before(hc("E", {}), {})


def test_draft_passes_unchecked() -> None:
    hook = ValidationHook(lambda _: schema_for(EventStatus.DRAFT))
    assert hook.before(hc("E", {}), {}) is None


def test_unregistered_event_passes() -> None:
    assert ValidationHook(lambda _: None).before(hc("Anything", {"x": 1}), {}) is None


def test_warn_mode_logs_and_sends(caplog: pytest.LogCaptureFixture) -> None:
    warn = EventSchema(
        "E", {"x": PropertySchema(PropertyType.STRING, required=True)}, mode=ValidationMode.WARN
    )
    p = CaptureProvider()
    client = Client([p], hooks=[ValidationHook(lambda _: warn)])
    with caplog.at_level(logging.WARNING, logger="event_spec.validation"):
        client.track(Event("E", {"x": 1}))
    assert len(p.tracks) == 1
    [record] = caplog.records
    assert "validation mode warn" in record.getMessage()
    assert "x: must be of type string" in record.getMessage()


def test_warn_mode_still_blocks_deleted_events() -> None:
    deleted = EventSchema("E", status=EventStatus.DELETED, mode=ValidationMode.WARN)
    with pytest.raises(DeletedEventError):
        ValidationHook(lambda _: deleted).before(hc("E", {}), {})
