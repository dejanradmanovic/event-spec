"""The no-op provider."""

from __future__ import annotations

from collections.abc import Sequence

from .hooks import Hook
from .provider import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    PageMessage,
    ProviderCapabilities,
    ProviderMetadata,
    TrackMessage,
)

_METADATA = ProviderMetadata(
    name="noop",
    version="0.1.0",
    capabilities=ProviderCapabilities(track=True, identify=True, group=True, page=True, alias=True),
)


class NoopProvider:
    """A provider that accepts every call and discards it.

    Use it as a safe default when analytics is disabled, in local development, or in tests
    that only exercise hooks.
    """

    def metadata(self) -> ProviderMetadata:
        return _METADATA

    def hooks(self) -> Sequence[Hook]:
        return ()

    def track(self, msg: TrackMessage) -> None:
        return None

    def identify(self, msg: IdentifyMessage) -> None:
        return None

    def group(self, msg: GroupMessage) -> None:
        return None

    def page(self, msg: PageMessage) -> None:
        return None

    def alias(self, msg: AliasMessage) -> None:
        return None

    def flush(self) -> None:
        return None

    def shutdown(self) -> None:
        return None
