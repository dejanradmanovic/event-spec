"""Runs the Python code the generator emits (the codegen golden files) against this runtime.

The golden tests in codegen/ prove the generator's output is stable; these prove it works:
draft events are suppressed, optional properties are sent only when set, and keyword-named
properties go out under their spec names.
"""

from __future__ import annotations

import importlib.util
import logging
import sys
from pathlib import Path
from types import ModuleType
from typing import Any

import pytest

from event_spec import (
    AnalyticsContext,
    Client,
    SamplingHook,
    TrackOptions,
    ValidationError,
    ValidationHook,
)
from event_spec.sampling import hash_keep
from tests.conftest import CaptureProvider

GOLDEN = Path(__file__).resolve().parents[3] / "codegen" / "testdata" / "golden"


def load(name: str) -> Any:
    """Imports a golden directory as a package, under a name of its own."""
    path = GOLDEN / name
    module_name = f"generated_{name}"
    if module_name in sys.modules:
        return sys.modules[module_name]
    spec = importlib.util.spec_from_file_location(
        module_name, path / "__init__.py", submodule_search_locations=[str(path)]
    )
    assert spec is not None
    assert spec.loader is not None
    module: ModuleType = importlib.util.module_from_spec(spec)
    sys.modules[module_name] = module
    spec.loader.exec_module(module)
    return module


@pytest.fixture
def capture() -> CaptureProvider:
    # Named amplitude: the golden events that list destinations all include it.
    return CaptureProvider("amplitude")


def test_required_and_optional_properties(capture: CaptureProvider) -> None:
    plan = load("python")
    es = plan.EventSpec(Client([capture]))
    es.product_viewed({"category": "clothing", "product_id": "p1"})
    es.product_viewed({"category": "other", "product_id": "p2", "currency": "EUR"})
    first, second = capture.tracks
    assert first.event_name == "Product Viewed"
    assert first.properties == {"category": "clothing", "product_id": "p1"}
    # The spec's provider_overrides send currency to amplitude as currency_code.
    assert second.properties == {"category": "other", "product_id": "p2", "currency_code": "EUR"}


def test_module_function_and_no_props_event(capture: CaptureProvider) -> None:
    plan = load("python")
    client = Client([capture])
    plan.session_started(client)
    plan.product_viewed(client, {"category": "electronics", "product_id": "p3"})
    assert [m.event_name for m in capture.tracks] == ["Session Started", "Product Viewed"]
    assert capture.tracks[0].properties == {}


def test_options_reach_the_client(capture: CaptureProvider) -> None:
    plan = load("python")
    es = plan.EventSpec(Client([capture]))
    es.session_started(TrackOptions(context=AnalyticsContext(user_id="u1")))
    es.session_started(TrackOptions(noop=True))
    [msg] = capture.tracks
    assert msg.user_id == "u1"


def test_draft_event_is_suppressed(capture: CaptureProvider) -> None:
    plan = load("python_status")
    es = plan.EventSpec(Client([capture]))
    es.wishlist_shared({"wishlist_id": "w1"})
    plan.wishlist_shared(Client([capture]), {"wishlist_id": "w1"})
    assert capture.tracks == []


def test_draft_event_dispatches_when_allowed_and_keeps_caller_options(
    capture: CaptureProvider,
) -> None:
    plan = load("python_status")
    es = plan.EventSpec(Client([capture], allow_draft_dispatch=True))
    es.wishlist_shared({"wishlist_id": "w1"}, TrackOptions(context=AnalyticsContext(user_id="u1")))
    [msg] = capture.tracks
    assert (msg.event_name, msg.user_id) == ("Wishlist Shared", "u1")
    assert msg.properties == {"wishlist_id": "w1"}


def test_deprecated_event_is_marked_and_still_sent(capture: CaptureProvider) -> None:
    plan = load("python_status")
    assert plan.checkout_abandoned.__deprecated__ == "Use checkout_started instead."
    assert plan.EventSpec.checkout_abandoned.__deprecated__ == "Use checkout_started instead."
    plan.EventSpec(Client([capture])).checkout_abandoned({"cart_id": "c1"})
    assert capture.tracks[0].properties == {"cart_id": "c1"}


def test_keyword_properties_use_spec_names_on_the_wire(capture: CaptureProvider) -> None:
    plan = load("python_keywords")
    es = plan.EventSpec(Client([capture]))
    es.return_({"from_": "store", "class_": "business", "global_": True})
    es.return_({"from_": "web"})
    first, second = capture.tracks
    assert first.event_name == "Return"
    assert first.properties == {"from": "store", "class": "business", "global": True}
    assert second.properties == {"from": "web"}


def test_identify_group_page_and_alias_events_call_their_type(capture: CaptureProvider) -> None:
    plan = load("python_types")
    es = plan.EventSpec(Client([capture], allow_draft_dispatch=True))
    es.user_identified("u1", {"plan": "pro"})
    es.account_grouped("g1", {"seats": 3})
    es.page_viewed("Pricing", {"path": "/pricing"})
    es.user_aliased("u1", "anon-1")
    assert capture.tracks == []
    [identify] = capture.identifies
    assert (identify.user_id, identify.traits) == ("u1", {"plan": "pro"})
    [group] = capture.groups
    assert (group.group_id, group.traits) == ("g1", {"seats": 3, "group_id": "g1"})
    [page] = capture.pages
    assert (page.name, page.properties) == ("Pricing", {"path": "/pricing", "name": "Pricing"})
    [alias] = capture.aliases
    assert (alias.user_id, alias.previous_id) == ("u1", "anon-1")


def test_draft_page_event_is_dropped_by_default(capture: CaptureProvider) -> None:
    plan = load("python_types")
    plan.EventSpec(Client([capture])).page_viewed("Pricing", {"path": "/pricing"})
    assert capture.pages == []


def test_catalog_drives_the_hooks_without_setup(
    capture: CaptureProvider, caplog: pytest.LogCaptureFixture
) -> None:
    plan = load("python")
    hooks = [SamplingHook(plan.sampling_lookup), ValidationHook(plan.schema_lookup)]
    es = plan.EventSpec(Client([capture], hooks=hooks))

    # product_viewed: hooks.validation.mode warn, so a bad product_id is logged and sent.
    # A user ID that hashes into the kept half of hooks.sampling (user_id_hash, 0.5).
    kept = next(f"u{i}" for i in range(100) if hash_keep(f"u{i}", 0.5))
    opts = TrackOptions(context=AnalyticsContext(user_id=kept))
    with caplog.at_level(logging.WARNING, logger="event_spec.validation"):
        es.product_viewed({"category": "other", "product_id": "not-a-sku"}, opts)
    assert len(capture.tracks) == 1
    assert "product_id: must match pattern" in caplog.text

    dropped = next(f"u{i}" for i in range(100) if not hash_keep(f"u{i}", 0.5))
    es.product_viewed(
        {"category": "other", "product_id": "SKU-1"},
        TrackOptions(context=AnalyticsContext(user_id=dropped)),
    )
    assert len(capture.tracks) == 1


def test_catalog_strict_event_is_dropped(capture: CaptureProvider) -> None:
    plan = load("python_status")
    es = plan.EventSpec(Client([capture], hooks=[ValidationHook(plan.schema_lookup)]))
    with pytest.raises(ValidationError):
        es.checkout_abandoned({"cart_id": "c1", "cart_value": -5})  # type: ignore[deprecated, unused-ignore]
    assert capture.tracks == []


def test_generated_call_goes_only_to_the_spec_destinations() -> None:
    # product_viewed lists amplitude and warehouse; its source lists amplitude and relay.
    plan = load("python")
    amp, seg, wh = CaptureProvider("amplitude"), CaptureProvider("segment"), CaptureProvider("x")
    relay = CaptureProvider("y")
    es = plan.EventSpec(Client([amp, seg], named_providers={"warehouse": wh, "relay": relay}))
    es.product_viewed({"category": "other", "product_id": "SKU-1"})
    assert [len(amp.tracks), len(seg.tracks), len(wh.tracks), len(relay.tracks)] == [1, 0, 0, 0]

    # The caller's destinations win over the spec's.
    es.product_viewed(
        {"category": "other", "product_id": "SKU-1"}, TrackOptions(destinations=["segment"])
    )
    assert [len(amp.tracks), len(seg.tracks), len(wh.tracks), len(relay.tracks)] == [1, 1, 0, 0]

    # session_started lists none, so it goes to every destination of the source.
    es.session_started()
    assert [len(amp.tracks), len(seg.tracks), len(wh.tracks), len(relay.tracks)] == [2, 1, 0, 1]


def test_destinations_register_each_provider_under_its_name() -> None:
    plan = load("python")
    amplitude, relay, other = (
        CaptureProvider("any-type"),
        CaptureProvider("any-type"),
        CaptureProvider("other"),
    )
    destinations = plan.Destinations(amplitude=amplitude, relay=relay)
    assert destinations.named_providers() == {"amplitude": amplitude, "relay": relay}
    assert plan.Destination.AMPLITUDE == "amplitude"
    client = Client([other], named_providers=destinations.named_providers())
    plan.EventSpec(client).session_started()
    assert len(amplitude.tracks) == len(relay.tracks) == 1
    assert other.tracks == []


def test_a_source_without_destinations_declares_none() -> None:
    assert not hasattr(load("python_status"), "Destinations")


def test_generated_call_applies_the_spec_provider_overrides() -> None:
    # product_viewed renames currency for amplitude, and the event and two properties for ga4.
    plan = load("python")
    amp, ga4 = CaptureProvider("amplitude"), CaptureProvider("ga4")
    es = plan.EventSpec(Client([amp, ga4]))
    props = {"category": "other", "product_id": "SKU-1", "currency": "EUR"}
    es.product_viewed(props, TrackOptions(destinations=["amplitude", "ga4"]))
    assert amp.tracks[0].event_name == "Product Viewed"
    assert amp.tracks[0].properties == {
        "category": "other",
        "product_id": "SKU-1",
        "currency_code": "EUR",
    }
    assert ga4.tracks[0].event_name == "view_item"
    assert ga4.tracks[0].properties == {
        "item_category": "other",
        "item_id": "SKU-1",
        "currency": "EUR",
    }
