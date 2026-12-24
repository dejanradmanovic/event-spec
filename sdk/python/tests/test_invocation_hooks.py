"""TrackOptions.hooks: hooks for one call, which generated code uses for client validation."""

from __future__ import annotations

import logging

import pytest

from event_spec import (
    BaseHook,
    Client,
    Event,
    EventEnvelope,
    EventSchema,
    HookContext,
    HookHints,
    HookResult,
    PropertySchema,
    PropertyType,
    TrackOptions,
    ValidationError,
    ValidationHook,
    ValidationMode,
)
from tests.conftest import CaptureProvider


class Log(BaseHook):
    def __init__(self, name: str, log: list[str]) -> None:
        self.name = name
        self.log = log

    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        self.log.append(f"{self.name}:before")
        return None

    def after(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
        self.log.append(f"{self.name}:after")


def test_invocation_hooks_run_between_client_and_provider_hooks_for_that_call_only() -> None:
    log: list[str] = []
    p = CaptureProvider(provider_hooks=[Log("provider", log)])
    client = Client([p], hooks=[Log("client", log)])

    client.track(Event("E"), TrackOptions(hooks=(Log("call", log),)))
    assert log == [
        "client:before",
        "call:before",
        "provider:before",
        "provider:after",
        "call:after",
        "client:after",
    ]

    log.clear()
    client.track(Event("E"))
    assert log == ["client:before", "provider:before", "provider:after", "client:after"]


def test_validation_hook_for_the_call_drops_strict_and_sends_warn(
    caplog: pytest.LogCaptureFixture,
) -> None:
    qty = {"qty": PropertySchema(PropertyType.INTEGER, required=True)}
    schemas = {
        "Strict": EventSchema("Strict", qty),
        "Warn": EventSchema("Warn", qty, mode=ValidationMode.WARN),
    }
    options = TrackOptions(hooks=(ValidationHook(schemas.get),))
    p = CaptureProvider()
    client = Client([p])

    with pytest.raises(ValidationError):
        client.track(Event("Strict", {"qty": "two"}), options)
    with caplog.at_level(logging.WARNING, logger="event_spec.validation"):
        client.track(Event("Warn", {"qty": "two"}), options)
    client.track(Event("Strict", {"qty": 2}), options)

    assert [m.event_name for m in p.tracks] == ["Warn", "Strict"]
    assert len(caplog.records) == 1
