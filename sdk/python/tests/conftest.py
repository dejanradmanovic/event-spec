from __future__ import annotations

from collections.abc import Iterator, Sequence
from dataclasses import dataclass, field

import pytest

from event_spec import (
    AliasMessage,
    GroupMessage,
    Hook,
    IdentifyMessage,
    PageMessage,
    ProviderCapabilities,
    ProviderMetadata,
    TrackMessage,
)
from event_spec.client import _global_state


@dataclass
class CaptureProvider:
    """Records every message it receives."""

    name: str = "capture"
    fail_with: Exception | None = None
    provider_hooks: list[Hook] = field(default_factory=list)
    tracks: list[TrackMessage] = field(default_factory=list)
    identifies: list[IdentifyMessage] = field(default_factory=list)
    groups: list[GroupMessage] = field(default_factory=list)
    pages: list[PageMessage] = field(default_factory=list)
    aliases: list[AliasMessage] = field(default_factory=list)
    flushes: int = 0
    shutdowns: int = 0

    def metadata(self) -> ProviderMetadata:
        return ProviderMetadata(
            self.name, "0.0.0", ProviderCapabilities(True, True, True, True, True)
        )

    def hooks(self) -> Sequence[Hook]:
        return self.provider_hooks

    def _maybe_fail(self) -> None:
        if self.fail_with is not None:
            raise self.fail_with

    def track(self, msg: TrackMessage) -> None:
        self._maybe_fail()
        self.tracks.append(msg)

    def identify(self, msg: IdentifyMessage) -> None:
        self._maybe_fail()
        self.identifies.append(msg)

    def group(self, msg: GroupMessage) -> None:
        self._maybe_fail()
        self.groups.append(msg)

    def page(self, msg: PageMessage) -> None:
        self._maybe_fail()
        self.pages.append(msg)

    def alias(self, msg: AliasMessage) -> None:
        self._maybe_fail()
        self.aliases.append(msg)

    def flush(self) -> None:
        self.flushes += 1
        self._maybe_fail()

    def shutdown(self) -> None:
        self.shutdowns += 1
        self._maybe_fail()


@pytest.fixture(autouse=True)
def _reset_global_state() -> Iterator[None]:
    _global_state.reset()
    yield
    _global_state.reset()
