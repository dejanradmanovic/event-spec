"""The event-spec server provider."""

from __future__ import annotations

import threading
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
    QueueClosedError,
    RateLimiter,
    TrackMessage,
    Transport,
    resolve_secret,
)

from .config import EventSpecConfig
from .requests import (
    Payload,
    alias_event,
    batch_body,
    encode,
    flush_body,
    group_event,
    identify_event,
    page_event,
    track_event,
)

NAME = "event-spec"
VERSION = "1.0.0"

# These keep a request below what servers accept: event-spec Cloud takes 500 events and 1 MiB.
MAX_REQUEST_EVENTS = 500
MAX_REQUEST_BYTES = 900_000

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

    Calls are queued and sent in batches from a background thread, so they return before
    their event is sent. A value JSON can't represent is still reported on the call. A failed
    background send is logged, and ``flush`` and ``shutdown`` raise the first failure of
    what they send. What is queued when the interpreter exits normally is sent then.
    """

    def __init__(self, config: EventSpecConfig) -> None:
        self._source = config.source
        self._auth = "Bearer " + resolve_secret(config.api_key, config.secret_type)
        self._base_url = config.base_url.rstrip("/")
        self._transport = Transport(config.provider_config)
        self._rate_limiter = RateLimiter(config.provider_config.rate_limit)
        self._closed = False
        self._lock = threading.Lock()
        pc = config.provider_config
        self._queue: EventQueue[bytes] = EventQueue(
            self._send_batch,
            batch_size=min(pc.batch_size, MAX_REQUEST_EVENTS),
            flush_interval=pc.flush_interval,
            max_size=pc.max_queue_size,
            overflow=pc.overflow_policy,
        )

    def __repr__(self) -> str:
        return f"EventSpecProvider(base_url={self._base_url!r}, source={self._source!r})"

    def metadata(self) -> ProviderMetadata:
        return _METADATA

    def hooks(self) -> Sequence[Hook]:
        """None: validation and sampling run on the server."""
        return ()

    def track(self, msg: TrackMessage) -> None:
        self._enqueue(track_event(msg))

    def identify(self, msg: IdentifyMessage) -> None:
        self._enqueue(identify_event(msg))

    def group(self, msg: GroupMessage) -> None:
        self._enqueue(group_event(msg))

    def page(self, msg: PageMessage) -> None:
        self._enqueue(page_event(msg))

    def alias(self, msg: AliasMessage) -> None:
        self._enqueue(alias_event(msg))

    def flush(self) -> None:
        """Sends every queued call, then asks the server to send on what it holds itself, and
        waits for its answer."""
        self._check_open()
        try:
            self._queue.flush()
        except QueueClosedError:
            raise ProviderShutdownError from None
        self._post("/v1/flush", flush_body(self._source))

    def shutdown(self) -> None:
        """Does what ``flush`` does, then closes the provider. Every later call raises
        :class:`ProviderShutdownError`."""
        with self._lock:
            if self._closed:
                raise ProviderShutdownError
            self._closed = True
        self._queue.shutdown()
        self._post("/v1/flush", flush_body(self._source))

    def _check_open(self) -> None:
        with self._lock:
            if self._closed:
                raise ProviderShutdownError

    def _enqueue(self, event: Payload) -> None:
        self._check_open()
        try:
            self._queue.enqueue(encode(event))
        except QueueClosedError:
            raise ProviderShutdownError from None

    def _send_batch(self, events: list[bytes]) -> None:
        """Sends queued calls in as many requests as their size needs."""
        requests: list[list[bytes]] = []
        size = MAX_REQUEST_BYTES
        for event in events:
            if size + len(event) > MAX_REQUEST_BYTES:
                requests.append([])
                size = 0
            requests[-1].append(event)
            size += len(event) + 1  # the comma
        self._send_each(requests)

    def _send_each(self, requests: list[list[bytes]]) -> None:
        """One request that fails doesn't stop the ones after it; the first error is raised
        at the end."""
        first_error: Exception | None = None
        for events in requests:
            try:
                self._send_events(events)
            except Exception as err:
                first_error = first_error or err
        if first_error is not None:
            raise first_error

    def _send_events(self, events: list[bytes]) -> None:
        """Sends one request.

        A server can refuse a whole request because of one event in it, so a refused request
        is sent again as two halves, down to the event at fault. The events keep their message
        IDs, so one that did arrive the first time isn't counted twice.
        """
        try:
            self._post("/v1/batch", batch_body(self._source, events))
        except EventSpecServerError as err:
            if err.status not in (400, 413) or len(events) < 2:
                raise
            half = len(events) // 2
            self._send_each([events[:half], events[half:]])

    def _post(self, path: str, body: bytes) -> None:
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
