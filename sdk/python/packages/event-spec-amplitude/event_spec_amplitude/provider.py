"""The Amplitude provider."""

from __future__ import annotations

from collections.abc import Sequence

from event_spec import (
    AliasMessage,
    EventQueue,
    EventSpecError,
    GroupMessage,
    Hook,
    IdentifyMessage,
    PageMessage,
    ProviderCapabilities,
    ProviderMetadata,
    RateLimiter,
    TrackMessage,
    Transport,
    UnsupportedOperationError,
    resolve_secret,
)

from .config import AmplitudeConfig
from .mapper import (
    AmplitudeEvent,
    Message,
    encode_batch,
    map_alias,
    map_group,
    map_identify,
    map_track,
)

NAME = "amplitude"
VERSION = "0.1.0"

_METADATA = ProviderMetadata(
    name=NAME,
    version=VERSION,
    capabilities=ProviderCapabilities(track=True, identify=True, group=True, alias=True),
)

_HEADERS = {"Content-Type": "application/json", "Accept": "application/json"}


class AmplitudeError(EventSpecError):
    """Raised when Amplitude answers a batch with a status other than 200."""

    def __init__(self, status: int) -> None:
        super().__init__(f"amplitude: unexpected status {status}")
        self.status = status


class ConfigError(EventSpecError, ValueError):
    """The configuration is invalid; the message names the setting."""


class AmplitudeProvider:
    """Sends events to Amplitude's batch HTTP API.

    Supports track, identify, group and alias. ``page`` raises
    :class:`~event_spec.UnsupportedOperationError`: Amplitude has no page concept.

    Every call is queued and returns without waiting for the network. A background thread
    sends the queue in batches, in the order the calls were made, so an ``identify`` reaches
    Amplitude before the events tracked after it. ``flush()`` sends what is queued and waits
    for it.
    """

    def __init__(self, config: AmplitudeConfig) -> None:
        pc = config.provider_config
        self._api_key = resolve_secret(config.api_key, config.secret_type)
        if not self._api_key:
            raise ConfigError("amplitude: api_key is required: the Amplitude API key")
        self._transport = Transport(pc)
        self._url = self._transport.rewrite_url(config.endpoint)
        self._rate_limiter = RateLimiter(pc.rate_limit)
        self._queue: EventQueue[Message] = EventQueue(
            self._send,
            batch_size=pc.batch_size,
            flush_interval=pc.flush_interval,
            max_size=pc.max_queue_size,
            overflow=pc.overflow_policy,
        )

    def __repr__(self) -> str:
        return f"AmplitudeProvider(url={self._url!r})"

    def metadata(self) -> ProviderMetadata:
        return _METADATA

    def hooks(self) -> Sequence[Hook]:
        return ()

    def track(self, msg: TrackMessage) -> None:
        self._queue.enqueue(msg)

    def identify(self, msg: IdentifyMessage) -> None:
        self._queue.enqueue(msg)

    def group(self, msg: GroupMessage) -> None:
        self._queue.enqueue(msg)

    def page(self, msg: PageMessage) -> None:
        raise UnsupportedOperationError("page", NAME)

    def alias(self, msg: AliasMessage) -> None:
        self._queue.enqueue(msg)

    def flush(self) -> None:
        self._queue.flush()

    def shutdown(self) -> None:
        self._queue.shutdown()

    def _send(self, batch: list[Message]) -> None:
        events = [_map(msg) for msg in batch]
        if not events:
            return
        body = encode_batch(self._api_key, events)
        self._rate_limiter.wait()
        status = self._transport.request("POST", self._url, body, _HEADERS)
        if status != 200:
            raise AmplitudeError(status)


def _map(msg: Message) -> AmplitudeEvent:
    if isinstance(msg, TrackMessage):
        return map_track(msg)
    if isinstance(msg, IdentifyMessage):
        return map_identify(msg)
    if isinstance(msg, GroupMessage):
        return map_group(msg)
    if isinstance(msg, AliasMessage):
        return map_alias(msg)
    raise UnsupportedOperationError(type(msg).__name__, NAME)
