"""The event-spec server provider."""

from __future__ import annotations

import threading
from collections.abc import Sequence

from event_spec import (
    AliasMessage,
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
    resolve_secret,
)

from .config import EventSpecConfig
from .requests import (
    Payload,
    alias_body,
    encode,
    flush_body,
    group_body,
    identify_body,
    page_body,
    track_body,
)

NAME = "event-spec"
VERSION = "1.0.0"

_METADATA = ProviderMetadata(
    name=NAME,
    version=VERSION,
    capabilities=ProviderCapabilities(track=True, identify=True, group=True, page=True, alias=True),
)


class ProviderShutdownError(EventSpecError):
    """Raised by every call after :meth:`EventSpecProvider.shutdown`, including a second
    ``shutdown``."""

    def __init__(self) -> None:
        super().__init__("event-spec provider: already shut down")


class EventSpecServerError(EventSpecError):
    """Raised when the server answers with a status outside 2xx that isn't retried."""

    def __init__(self, status: int, path: str) -> None:
        super().__init__(f"event-spec provider: unexpected status {status} from {path}")
        self.status = status
        self.path = path


class EventSpecProvider:
    """Forwards every call to an event-spec server, which runs validation, sampling and
    delivery to the configured analytics providers.

    Each call is one request to the server's ``/v1/track``, ``/v1/identify``,
    ``/v1/group``, ``/v1/page`` or ``/v1/alias`` endpoint and returns when the server has
    accepted it, so a failure is reported on the call that caused it. ``flush`` asks the
    server to send what it has queued.
    """

    def __init__(self, config: EventSpecConfig) -> None:
        self._source = config.source
        self._auth = "Bearer " + resolve_secret(config.api_key, config.secret_type)
        self._base_url = config.base_url.rstrip("/")
        self._transport = Transport(config.provider_config)
        self._rate_limiter = RateLimiter(config.provider_config.rate_limit)
        self._closed = False
        self._lock = threading.Lock()

    def __repr__(self) -> str:
        return f"EventSpecProvider(base_url={self._base_url!r}, source={self._source!r})"

    def metadata(self) -> ProviderMetadata:
        return _METADATA

    def hooks(self) -> Sequence[Hook]:
        """None: validation and sampling run on the server."""
        return ()

    def track(self, msg: TrackMessage) -> None:
        self._post("/v1/track", track_body(self._source, msg))

    def identify(self, msg: IdentifyMessage) -> None:
        self._post("/v1/identify", identify_body(self._source, msg))

    def group(self, msg: GroupMessage) -> None:
        self._post("/v1/group", group_body(self._source, msg))

    def page(self, msg: PageMessage) -> None:
        self._post("/v1/page", page_body(self._source, msg))

    def alias(self, msg: AliasMessage) -> None:
        self._post("/v1/alias", alias_body(self._source, msg))

    def flush(self) -> None:
        """Asks the server to send everything it has queued, and waits for its answer."""
        self._post("/v1/flush", flush_body(self._source))

    def shutdown(self) -> None:
        """Flushes the server's queue, then closes the provider. Every later call raises
        :class:`ProviderShutdownError`."""
        with self._lock:
            if self._closed:
                raise ProviderShutdownError
            self._closed = True
        self._send("/v1/flush", flush_body(self._source))

    def _post(self, path: str, payload: Payload) -> None:
        with self._lock:
            if self._closed:
                raise ProviderShutdownError
        self._send(path, payload)

    def _send(self, path: str, payload: Payload) -> None:
        body = encode(payload)
        self._rate_limiter.wait()
        status = self._transport.request(
            "POST",
            self._transport.rewrite_url(self._base_url + path),
            body,
            {
                "Content-Type": "application/json",
                "Accept": "application/json",
                "Authorization": self._auth,
            },
        )
        if not 200 <= status < 300:
            raise EventSpecServerError(status, path)
