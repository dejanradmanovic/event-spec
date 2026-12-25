"""provider_overrides: renaming the event and its properties per destination."""

from __future__ import annotations

from event_spec import (
    BaseHook,
    Client,
    Event,
    EventEnvelope,
    HookContext,
    HookHints,
    ProviderOverride,
    TrackOptions,
)
from tests.conftest import CaptureProvider


class Seen(BaseHook):
    def __init__(self) -> None:
        self.properties: list[object] = []

    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        self.properties.append(dict(hc.message.properties))
        return None


def overrides(**entries: ProviderOverride) -> TrackOptions:
    return TrackOptions(provider_overrides=entries)


def test_renames_per_destination_name_winning_over_type() -> None:
    ga4, ga4_eu, amp = CaptureProvider("ga4"), CaptureProvider("ga4"), CaptureProvider("amplitude")
    seen = Seen()
    client = Client([ga4, amp], named_providers={"ga4-eu": ga4_eu}, hooks=[seen])
    props = {"product_id": "p1", "price": 9.5}
    options = TrackOptions(
        provider_overrides={
            "ga4": ProviderOverride("view_item", {"product_id": "item_id"}),
            "ga4-eu": ProviderOverride("view_item_eu", {"product_id": "item"}),
        }
    )
    result = client.track_detailed(Event("Product Viewed", props), options)

    assert (ga4.tracks[0].event_name, dict(ga4.tracks[0].properties)) == (
        "view_item",
        {"item_id": "p1", "price": 9.5},
    )
    assert (ga4_eu.tracks[0].event_name, dict(ga4_eu.tracks[0].properties)) == (
        "view_item_eu",
        {"item": "p1", "price": 9.5},
    )
    assert (amp.tracks[0].event_name, dict(amp.tracks[0].properties)) == ("Product Viewed", props)
    assert seen.properties == [props]
    assert props == {"product_id": "p1", "price": 9.5}
    assert sorted(r.provider_name for r in result.success) == ["amplitude", "ga4", "ga4"]


def test_type_name_applies_to_a_named_provider() -> None:
    eu = CaptureProvider("ga4")
    client = Client(named_providers={"ga4-eu": eu})
    client.track(Event("A", {"a": 1}), overrides(ga4=ProviderOverride("b", {"a": "x"})))
    assert (eu.tracks[0].event_name, dict(eu.tracks[0].properties)) == ("b", {"x": 1})


def test_swap_and_replace() -> None:
    p = CaptureProvider("ga4")
    client = Client([p])
    props = {"a": 1, "b": 2, "c": 3}
    client.track(
        Event("E", props),
        overrides(ga4=ProviderOverride(property_map={"a": "b", "b": "a", "missing": "m"})),
    )
    assert dict(p.tracks[0].properties) == {"a": 2, "b": 1, "c": 3}

    # A renamed property replaces one the call sends under the new name.
    client.track(Event("E", props), overrides(ga4=ProviderOverride(property_map={"a": "c"})))
    assert dict(p.tracks[1].properties) == {"b": 2, "c": 1}


def test_other_operations_rename_but_keep_their_names() -> None:
    p = CaptureProvider("ga4")
    client = Client([p])
    options = overrides(ga4=ProviderOverride("ignored", {"plan": "tier"}))
    client.identify("u1", {"plan": "pro"}, options)
    client.group("g1", {"plan": "pro"}, options)
    client.page("Home", {"plan": "pro"}, options)

    assert dict(p.identifies[0].traits) == {"tier": "pro"}
    assert p.groups[0].group_id == "g1"
    assert dict(p.groups[0].traits) == {"tier": "pro", "group_id": "g1"}
    assert p.pages[0].name == "Home"
    assert p.pages[0].properties.get("tier") == "pro"
    assert "plan" not in p.pages[0].properties


def test_no_overrides_send_unchanged() -> None:
    p = CaptureProvider("ga4")
    client = Client([p])
    client.track(Event("E", {"a": 1}), TrackOptions(provider_overrides={}))
    client.track(Event("E", {"a": 1}), overrides(other=ProviderOverride("x", {"a": "b"})))
    assert [(t.event_name, dict(t.properties)) for t in p.tracks] == [
        ("E", {"a": 1}),
        ("E", {"a": 1}),
    ]


def test_dotted_paths_move_fields_out_of_objects() -> None:
    ga4 = CaptureProvider("ga4")
    client = Client([ga4])
    address = {"city": "Belgrade", "zip": "11000", "geo": {"lat": 44.8}}
    props = {"order_id": "o1", "shipping_address": address, "note": "x"}
    pm = {
        "shipping_address.city": "ship_city",
        "shipping_address.geo.lat": "ship_lat",
        "shipping_address": "ship_rest",
        "note.missing": "nothing",
        "order_id.x": "nothing2",
        "absent.field": "nothing3",
    }
    client.track(Event("E", props), overrides(ga4=ProviderOverride(property_map=pm)))
    assert ga4.tracks[0].properties == {
        "order_id": "o1",
        "note": "x",
        "ship_city": "Belgrade",
        "ship_lat": 44.8,
        "ship_rest": {"zip": "11000"},
    }
    assert address == {"city": "Belgrade", "zip": "11000", "geo": {"lat": 44.8}}

    ga4.tracks.clear()
    client.track(
        Event("E", {"a": {"b": 1}}),
        overrides(ga4=ProviderOverride(property_map={"a.b": "b"})),
    )
    assert ga4.tracks[0].properties == {"b": 1}
