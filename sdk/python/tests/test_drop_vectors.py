"""Runs hooks/testdata/drop_vectors.json, the drop cases every SDK runs."""

from __future__ import annotations

import json
from collections.abc import Iterator
from contextlib import AbstractContextManager, contextmanager
from pathlib import Path
from typing import Any

import pytest

from event_spec import (
    BaseHook,
    Client,
    Event,
    EventDroppedError,
    EventEnvelope,
    HookContext,
    HookHints,
)
from tests.conftest import CaptureProvider

VECTORS = json.loads(
    (Path(__file__).resolve().parents[3] / "hooks" / "testdata" / "drop_vectors.json").read_text()
)


class Action(BaseHook):
    def __init__(self, action: str, calls: list[str]) -> None:
        self._action = action
        self._calls = calls

    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        self._calls.append(self._action)
        kind, _, arg = self._action.partition(":")
        if kind == "drop":
            raise EventDroppedError(arg)
        if kind == "fail":
            raise ValueError(arg)
        return None


class LeaveRecorder(BaseHook):
    """Keeps the exception the call left its call scope with."""

    def __init__(self) -> None:
        self.left_with: BaseException | None = None

    def call_scope(self, hc: HookContext) -> AbstractContextManager[object] | None:
        return self._scope()

    @contextmanager
    def _scope(self) -> Iterator[None]:
        try:
            yield
        except BaseException as err:
            self.left_with = err
            raise


@pytest.mark.parametrize("vector", VECTORS, ids=[v["name"] for v in VECTORS])
def test_drop_vector(vector: dict[str, Any]) -> None:
    expect = vector["expect"]
    calls: list[str] = []
    recorder = LeaveRecorder()
    provider = CaptureProvider()
    client = Client(
        providers=[provider], hooks=[recorder, *(Action(a, calls) for a in vector["hooks"])]
    )

    raised = False
    try:
        if vector["operation"] == "track":
            result = client.track_detailed(Event("Order Completed"))
            assert result.dropped == expect["dropped"]
            assert result.drop_reason == expect["reason"]
        else:
            client.identify("user-1")
    except ValueError:
        raised = True

    assert raised == expect["error"]
    left = recorder.left_with
    assert isinstance(left, EventDroppedError) == expect["dropped"]
    if isinstance(left, EventDroppedError):
        assert left.reason == expect["reason"]
    assert len(calls) == expect["before_calls"]
    assert len(provider.tracks) + len(provider.identifies) == expect["provider_calls"]
