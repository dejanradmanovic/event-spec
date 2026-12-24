"""context_properties: the context attributes an event carries, each required."""

from __future__ import annotations

import logging

import pytest

from event_spec import (
    AnalyticsContext,
    Client,
    Event,
    EventSchema,
    TrackOptions,
    ValidationError,
    ValidationHook,
    ValidationMode,
)
from tests.conftest import CaptureProvider

SESSION = EventSchema("Session Started", context_properties=("user_id", "session_id"))


def test_a_listed_context_property_the_context_lacks_is_a_violation() -> None:
    p = CaptureProvider()
    client = Client(
        [p],
        hooks=[ValidationHook(lambda _: SESSION)],
        context=AnalyticsContext(attributes={"locale": "en"}),
    )
    with pytest.raises(ValidationError) as err:
        client.track(Event("Session Started"))
    assert [v.field for v in err.value.violations] == ["context.user_id", "context.session_id"]
    assert p.tracks == []

    client.track(
        Event("Session Started"),
        TrackOptions(context=AnalyticsContext(user_id="u1", attributes={"session_id": "s1"})),
    )
    assert len(p.tracks) == 1


def test_warn_mode_logs_the_violation_and_sends(caplog: pytest.LogCaptureFixture) -> None:
    p = CaptureProvider()
    warn = EventSchema(
        "Session Started", mode=ValidationMode.WARN, context_properties=SESSION.context_properties
    )
    client = Client([p], hooks=[ValidationHook(lambda _: warn)])
    with caplog.at_level(logging.WARNING, logger="event_spec.validation"):
        client.track(Event("Session Started"), TrackOptions(context=AnalyticsContext(user_id="u1")))
    assert len(p.tracks) == 1
    assert "context.session_id" in caplog.text


def test_context_properties_attaches_only_listed_attributes_and_the_identity() -> None:
    p = CaptureProvider()
    client = Client(
        [p],
        context=AnalyticsContext(
            user_id="u1",
            anonymous_id="a1",
            attributes={"session_id": "s1", "locale": "en", "plan": "pro"},
        ),
    )
    client.track(Event("A"), TrackOptions(context_properties=["session_id", "user_id"]))
    client.track(Event("B"))
    narrowed, everything = p.tracks
    assert (narrowed.user_id, narrowed.anonymous_id) == ("u1", "a1")
    assert narrowed.context.locale == ""
    assert narrowed.context.extra == {"session_id": "s1"}
    assert everything.context.locale == "en"
    assert everything.context.extra == {"session_id": "s1", "plan": "pro"}
