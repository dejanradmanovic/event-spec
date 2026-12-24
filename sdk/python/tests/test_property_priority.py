"""property_priority: which value providers get when a property is also a context attribute."""

from __future__ import annotations

import pytest

from event_spec import (
    AnalyticsContext,
    BaseHook,
    Client,
    Event,
    EventEnvelope,
    HookContext,
    HookHints,
    PropertyPriority,
    TrackOptions,
)
from tests.conftest import CaptureProvider

ATTRIBUTES = {
    "plan": "ctx-plan",
    "device": {"model": "ctx-model", "os": "ios", "screen": {"w": 1, "h": 2}},
}
PROPERTIES = {
    "plan": "event-plan",
    "device": {"model": "event-model", "screen": {"w": 9}},
    "label": "x",
}


class Seen(BaseHook):
    def __init__(self) -> None:
        self.properties: list[object] = []

    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        self.properties.append(dict(hc.message.properties))
        return None


def sent(priority: PropertyPriority | None) -> object:
    p = CaptureProvider()
    seen = Seen()
    client = Client([p], hooks=[seen], context=AnalyticsContext(attributes=ATTRIBUTES))
    client.track(Event("A", PROPERTIES), TrackOptions(property_priority=priority))
    assert seen.properties == [PROPERTIES]
    return p.tracks[0].properties


@pytest.mark.parametrize("priority", [None, PropertyPriority.EVENT_WINS])
def test_event_wins_by_default(priority: PropertyPriority | None) -> None:
    assert sent(priority) == PROPERTIES


def test_context_wins_takes_the_context_value() -> None:
    assert sent(PropertyPriority.CONTEXT_WINS) == {**PROPERTIES, **ATTRIBUTES}


def test_merge_merges_mappings_with_the_event_winning() -> None:
    assert sent(PropertyPriority.MERGE) == {
        "plan": "event-plan",
        "device": {"model": "event-model", "os": "ios", "screen": {"w": 9, "h": 2}},
        "label": "x",
    }
    assert PROPERTIES["device"] == {"model": "event-model", "screen": {"w": 9}}
