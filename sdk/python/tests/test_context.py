from __future__ import annotations

import asyncio
import threading

import event_spec
from event_spec import AnalyticsContext, Client, Event, TrackOptions, merge, transaction
from tests.conftest import CaptureProvider


def test_merge_non_empty_override_wins_and_attributes_merge_by_key() -> None:
    base = AnalyticsContext(user_id="base", anonymous_id="anon", attributes={"a": 1, "b": 1})
    override = AnalyticsContext(user_id="over", attributes={"b": 2, "c": 2})
    assert merge(base, override) == AnalyticsContext(
        user_id="over", anonymous_id="anon", attributes={"a": 1, "b": 2, "c": 2}
    )


def test_merge_does_not_mutate_inputs() -> None:
    base_attrs = {"a": 1}
    merge(AnalyticsContext(attributes=base_attrs), AnalyticsContext(attributes={"a": 2}))
    assert base_attrs == {"a": 1}


def test_four_level_precedence() -> None:
    p = CaptureProvider()
    event_spec.set_global_context(
        AnalyticsContext(user_id="global", anonymous_id="global", attributes={"lvl": 1, "g": 1})
    )
    client = Client([p], context=AnalyticsContext(attributes={"lvl": 3, "c": 3}))
    with transaction(AnalyticsContext(user_id="tx", attributes={"lvl": 2, "t": 2})):
        client.track(Event("E"))
        client.track(
            Event("E"),
            options=TrackOptions(context=AnalyticsContext(user_id="call", attributes={"lvl": 4})),
        )
    first, second = p.tracks
    assert (first.user_id, first.anonymous_id) == ("tx", "global")
    assert first.context.extra == {"lvl": 3, "g": 1, "t": 2, "c": 3}
    assert second.user_id == "call"
    assert second.context.extra["lvl"] == 4


def test_with_transaction_beats_ambient_transaction() -> None:
    p = CaptureProvider()
    bound = Client([p]).with_transaction(AnalyticsContext(user_id="bound"))
    with transaction(AnalyticsContext(user_id="ambient", anonymous_id="a")):
        bound.track(Event("E"))
    assert (p.tracks[0].user_id, p.tracks[0].anonymous_id) == ("bound", "a")


def test_client_context_beats_transaction() -> None:
    p = CaptureProvider()
    client = Client([p], context=AnalyticsContext(user_id="client"))
    with transaction(AnalyticsContext(user_id="tx")):
        client.track(Event("E"))
    assert p.tracks[0].user_id == "client"


def test_transaction_is_restored_on_exit() -> None:
    p = CaptureProvider()
    client = Client([p])
    with transaction(AnalyticsContext(user_id="outer")):
        with transaction(AnalyticsContext(user_id="inner")):
            client.track(Event("E"))
        client.track(Event("E"))
    client.track(Event("E"))
    assert [m.user_id for m in p.tracks] == ["inner", "outer", ""]
    assert event_spec.current_transaction() is None


def test_transaction_does_not_leak_across_threads() -> None:
    p = CaptureProvider()
    client = Client([p])
    with transaction(AnalyticsContext(user_id="main")):
        worker = threading.Thread(target=lambda: client.track(Event("E")))
        worker.start()
        worker.join()
    assert p.tracks[0].user_id == ""


def test_transaction_is_isolated_per_asyncio_task() -> None:
    p = CaptureProvider()
    client = Client([p])

    async def request(user: str) -> None:
        with transaction(AnalyticsContext(user_id=user)):
            await asyncio.sleep(0)  # interleave the two tasks inside their transactions
            client.track(Event(user))

    async def main() -> None:
        await asyncio.gather(request("u1"), request("u2"))

    asyncio.run(main())
    assert sorted((m.event_name, m.user_id) for m in p.tracks) == [("u1", "u1"), ("u2", "u2")]


def test_set_context_replaces_client_level() -> None:
    p = CaptureProvider()
    client = Client([p], context=AnalyticsContext(user_id="old"))
    client.set_context(AnalyticsContext(user_id="new"))
    client.track(Event("E"))
    assert p.tracks[0].user_id == "new"
