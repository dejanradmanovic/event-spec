"""TrackOptions.destinations: a call goes only to the providers it names."""

from __future__ import annotations

from event_spec import Client, Event, TrackOptions, TransactionContext
from tests.conftest import CaptureProvider


def test_sends_only_to_providers_whose_destination_name_is_listed() -> None:
    amp = CaptureProvider("amplitude")
    eu = CaptureProvider("amplitude")
    seg = CaptureProvider("segment")
    client = Client([amp, seg], named_providers={"amplitude-eu": eu})

    def counts() -> list[int]:
        return [len(amp.tracks), len(eu.tracks), len(seg.tracks)]

    # Matched by type name, and by the name given at registration.
    client.track(Event("A"), TrackOptions(destinations=["amplitude", "amplitude-eu"]))
    assert counts() == [1, 1, 0]

    # A provider registered under a name isn't matched by its type name.
    client.track(Event("B"), TrackOptions(destinations=["segment"]))
    assert counts() == [1, 1, 1]

    # No destinations, or an empty list: every provider.
    client.track(Event("C"))
    client.track(Event("D"), TrackOptions(destinations=[]))
    assert counts() == [3, 3, 3]


def test_no_match_sends_nothing_and_identify_is_narrowed_too() -> None:
    amp = CaptureProvider("amplitude")
    seg = CaptureProvider("segment")
    client = Client([amp])
    client.add_named_provider("segment-eu", seg)

    result = client.track_detailed(Event("A"), TrackOptions(destinations=["warehouse"]))
    assert list(result.success) == []
    assert amp.tracks == []
    assert seg.tracks == []

    client.with_transaction(TransactionContext()).identify(
        "u1", None, TrackOptions(destinations=["segment-eu"])
    )
    assert amp.identifies == []
    assert len(seg.identifies) == 1
