"""The provider protocol: the stable contract between the runtime and vendor adapters."""

from __future__ import annotations

from collections.abc import Mapping, Sequence
from dataclasses import dataclass, field
from datetime import datetime
from typing import Protocol, runtime_checkable

from .hooks import Hook


@dataclass(frozen=True)
class ProviderCapabilities:
    """Which operations a provider supports. An unsupported one raises
    :class:`~event_spec.errors.UnsupportedOperationError` instead of doing nothing."""

    track: bool = False
    identify: bool = False
    group: bool = False
    page: bool = False
    alias: bool = False


@dataclass(frozen=True)
class ProviderMetadata:
    name: str
    version: str
    capabilities: ProviderCapabilities = field(default_factory=ProviderCapabilities)


@dataclass(frozen=True)
class MessageContext:
    """Environment and device metadata attached to every message.

    Built from the merged context's attributes: known keys become the typed fields, anything
    else (or a known key with an unexpected value type) lands in ``extra``.
    """

    library: Mapping[str, object] | None = None
    app: Mapping[str, object] | None = None
    device: Mapping[str, object] | None = None
    os: Mapping[str, object] | None = None
    network: Mapping[str, object] | None = None
    screen: Mapping[str, object] | None = None
    locale: str = ""
    timezone: str = ""
    user_agent: str = ""
    ip_address: str = ""
    extra: Mapping[str, object] = field(default_factory=dict)


@dataclass(frozen=True)
class TrackMessage:
    message_id: str
    timestamp: datetime
    event_name: str
    properties: Mapping[str, object]
    user_id: str
    anonymous_id: str
    context: MessageContext


@dataclass(frozen=True)
class IdentifyMessage:
    message_id: str
    timestamp: datetime
    user_id: str
    anonymous_id: str
    traits: Mapping[str, object]
    context: MessageContext


@dataclass(frozen=True)
class GroupMessage:
    message_id: str
    timestamp: datetime
    user_id: str
    anonymous_id: str
    group_id: str
    traits: Mapping[str, object]
    context: MessageContext


@dataclass(frozen=True)
class PageMessage:
    message_id: str
    timestamp: datetime
    user_id: str
    anonymous_id: str
    name: str
    properties: Mapping[str, object]
    context: MessageContext


@dataclass(frozen=True)
class AliasMessage:
    message_id: str
    timestamp: datetime
    user_id: str
    previous_id: str
    context: MessageContext


@runtime_checkable
class Provider(Protocol):
    """An analytics destination.

    Methods are synchronous and should not block on the network: buffer with
    :class:`~event_spec.queue.EventQueue` and send from its background thread. Raise to
    report a failure; it is recorded for this provider without affecting the others.
    """

    def metadata(self) -> ProviderMetadata: ...

    def hooks(self) -> Sequence[Hook]:
        """Provider-level hooks, run after global and client hooks in ``before``."""
        ...

    def track(self, msg: TrackMessage) -> None: ...

    def identify(self, msg: IdentifyMessage) -> None: ...

    def group(self, msg: GroupMessage) -> None: ...

    def page(self, msg: PageMessage) -> None: ...

    def alias(self, msg: AliasMessage) -> None: ...

    def flush(self) -> None:
        """Sends everything buffered and waits for it."""
        ...

    def shutdown(self) -> None:
        """Flushes and releases resources. Later calls may raise."""
        ...
