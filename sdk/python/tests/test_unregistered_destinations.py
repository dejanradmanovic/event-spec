"""A call's destination that no provider is registered under is warned about once."""

from __future__ import annotations

import logging

import pytest

from event_spec import Client, Event, TrackOptions, TransactionContext
from tests.conftest import CaptureProvider


def test_warns_once_per_name_also_across_transactions(caplog: pytest.LogCaptureFixture) -> None:
    p = CaptureProvider("amplitude")
    client = Client([p])
    with caplog.at_level(logging.WARNING, logger="event_spec"):
        client.track(Event("A"), TrackOptions(destinations=["amplitude", "amp"]))
        client.track(Event("A"), TrackOptions(destinations=["amp"]))
        client.with_transaction(TransactionContext()).track(
            Event("B"), TrackOptions(destinations=["amp"])
        )
    messages = [r.getMessage() for r in caplog.records]
    assert len(messages) == 1
    assert '"amp"' in messages[0]
    assert '"A"' in messages[0]
    assert len(p.tracks) == 1


def test_no_warning_when_every_name_matches_or_there_is_no_list(
    caplog: pytest.LogCaptureFixture,
) -> None:
    client = Client([CaptureProvider("amplitude")])
    with caplog.at_level(logging.WARNING, logger="event_spec"):
        client.track(Event("A"), TrackOptions(destinations=["amplitude"]))
        client.track(Event("A"))
    assert caplog.records == []
