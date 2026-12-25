"""The Segment provider."""

from __future__ import annotations

import base64
import urllib.parse
from collections.abc import Callable, Sequence
from dataclasses import replace
from datetime import UTC, datetime

from event_spec import (
    AliasMessage,
    EventQueue,
    GroupMessage,
    Hook,
    IdentifyMessage,
    PageMessage,
    ProviderCapabilities,
    ProviderMetadata,
    RateLimiter,
    RetryConfig,
    TrackMessage,
    Transport,
    TransportError,
    resolve_secret,
)

from .config import MAX_MESSAGE_BYTES, MAX_REQUEST_BYTES, US_HOST, SegmentConfig
from .errors import ConfigError, SegmentError
from .mapper import EncodeError, Message, encode, message, op, problem, timestamp

NAME = "segment"
VERSION = "0.1.0"

_METADATA = ProviderMetadata(
    name=NAME,
    version=VERSION,
    capabilities=ProviderCapabilities(track=True, identify=True, group=True, page=True, alias=True),
)

_RETRYABLE = (408, 410, 429, 460, 500, 502, 503, 504)
"""The statuses Segment's own libraries send again: the server errors other than 501 and 505,
rate limiting (429), and 408, 410 and 460, which Segment uses for transient failures."""

_OVERHEAD = len('{"batch":[],"sentAt":""}') + len("2006-01-02T15:04:05.000Z")
"""The bytes of a request body around its messages."""

_REASONS = {
    400: ": Segment rejected the batch as malformed or too large",
    401: ": Segment rejected the write key; check api_key and that host is the workspace's region",
    403: ": Segment rejected the write key; check api_key and that host is the workspace's region",
    413: ": the request is too large; lower batch_size",
}


class SegmentProvider:
    """Sends analytics calls to Segment.

    Supports track, identify, group, page and alias. Every call is queued and returns without
    waiting for the network; a background thread sends the queue to ``/v1/batch`` in the order
    the calls were made, in requests of up to ``batch_size`` messages and
    :data:`~event_spec_segment.MAX_REQUEST_BYTES`. ``flush()`` sends what is queued and waits
    for it. A call larger than :data:`~event_spec_segment.MAX_MESSAGE_BYTES` is rejected when
    it is made. Redirects are not followed: a 3xx fails the request, so the write key never
    goes to another address.

    Raises :class:`~event_spec_segment.ConfigError` when the configuration is invalid, and
    :class:`~event_spec.SecretError` when the write key can't be read. ``now`` is the clock
    for each request's ``sentAt``.
    """

    def __init__(self, config: SegmentConfig, *, now: Callable[[], datetime] | None = None) -> None:
        if not config.api_key:
            raise ConfigError("segment: api_key is required: the Segment source's write key")
        raw = config.host.strip() or US_HOST
        try:
            parts = urllib.parse.urlsplit(raw)
            valid = parts.scheme in ("http", "https") and bool(parts.hostname)
        except ValueError:
            valid = False
        if not valid:
            raise ConfigError(f"segment: host: want an http or https URL such as {US_HOST}")
        # Not quoted: the URL holds credentials.
        if parts.username is not None or parts.password is not None:
            raise ConfigError(
                "segment: host: credentials don't go in the host; set api_key to the write key"
            )
        if parts.query:
            raise ConfigError("segment: host: want a URL without a query")
        self._host = raw.rstrip("/")

        pc = config.provider_config
        if tuple(pc.retry.retryable_statuses) == tuple(RetryConfig().retryable_statuses):
            pc = replace(pc, retry=replace(pc.retry, retryable_statuses=_RETRYABLE))
        try:
            self._transport = Transport(pc, follow_redirects=False)
        except ValueError:
            raise ConfigError("segment: proxy_url: want an http or https URL") from None
        key = resolve_secret(config.api_key, config.secret_type)
        self._auth = "Basic " + base64.b64encode(f"{key}:".encode()).decode()
        self._url = self._transport.rewrite_url(f"{self._host}/v1/batch")
        self._now = now or (lambda: datetime.now(UTC))
        self._rate_limiter = RateLimiter(pc.rate_limit)
        self._repr = repr(config).replace("SegmentConfig(", "SegmentProvider(", 1)
        self._queue: EventQueue[bytes] = EventQueue(
            self._send,
            batch_size=pc.batch_size if pc.batch_size > 0 else 100,
            flush_interval=pc.flush_interval,
            max_size=pc.max_queue_size,
            overflow=pc.overflow_policy,
        )

    def __repr__(self) -> str:
        return self._repr

    def metadata(self) -> ProviderMetadata:
        return _METADATA

    def hooks(self) -> Sequence[Hook]:
        return ()

    def track(self, msg: TrackMessage) -> None:
        """Queues a Segment track message."""
        self._enqueue(msg)

    def identify(self, msg: IdentifyMessage) -> None:
        """Queues a Segment identify message."""
        self._enqueue(msg)

    def group(self, msg: GroupMessage) -> None:
        """Queues a Segment group message."""
        self._enqueue(msg)

    def page(self, msg: PageMessage) -> None:
        """Queues a Segment page message."""
        self._enqueue(msg)

    def alias(self, msg: AliasMessage) -> None:
        """Queues a Segment alias message, which links ``previous_id`` to ``user_id``."""
        self._enqueue(msg)

    def flush(self) -> None:
        self._queue.flush()

    def shutdown(self) -> None:
        self._queue.shutdown()

    def _enqueue(self, msg: Message) -> None:
        # Checked and encoded now, so a call Segment would reject, or a value JSON can't hold,
        # is reported for this call instead of failing a whole batch later.
        why = problem(msg)
        if why:
            raise SegmentError(f"segment: {why}")
        try:
            body = encode(message(msg))
        except EncodeError as err:
            raise SegmentError(str(err)) from None
        if len(body) > MAX_MESSAGE_BYTES:
            raise SegmentError(
                f"segment: the {op(msg)} call is {len(body)} bytes as JSON; "
                f"Segment takes at most {MAX_MESSAGE_BYTES}"
            )
        self._queue.enqueue(body)

    def _send(self, batch: list[bytes]) -> None:
        """Sends the messages in order, in requests whose body stays within
        ``MAX_REQUEST_BYTES``; the queue hands over at most ``batch_size`` at a time. Every
        request is attempted; one failure is raised as it is, several as one
        :class:`SegmentError` holding each."""
        errors: list[SegmentError] = []
        chunk: list[bytes] = []
        size = _OVERHEAD

        def post() -> None:
            try:
                self._post(chunk)
            except SegmentError as err:
                errors.append(err)

        for msg in batch:
            # The comma before every message but the first.
            add = len(msg) + 1 if chunk else len(msg)
            if chunk and size + add > MAX_REQUEST_BYTES:
                post()
                chunk = []
                size = _OVERHEAD
                add = len(msg)
            chunk.append(msg)
            size += add
        if chunk:
            post()
        if len(errors) == 1:
            raise errors[0]
        if errors:
            raise SegmentError(
                f"segment: {len(errors)} requests failed: " + "; ".join(str(e) for e in errors),
                errors=tuple(errors),
            )

    def _post(self, messages: list[bytes]) -> None:
        label = f"batch to {self._host}"
        body = (
            b'{"batch":['
            + b",".join(messages)
            + b'],"sentAt":"'
            + timestamp(self._now()).encode()
            + b'"}'
        )
        headers = {"Content-Type": "application/json", "Authorization": self._auth}
        self._rate_limiter.wait()
        try:
            resp = self._transport.send("POST", self._url, body, headers)
        except TransportError as err:
            # The transport's message quotes the URL, which may be the proxy's, with secrets.
            if err.status:
                raise _status_error(label, err.status) from None
            raise SegmentError(f"segment: {label}: request failed") from None
        if not 200 <= resp.status < 300:
            raise _status_error(label, resp.status)


def _status_error(label: str, status: int) -> SegmentError:
    reason = ": redirects are not followed" if 300 <= status < 400 else _REASONS.get(status, "")
    return SegmentError(f"segment: {label}: HTTP {status}{reason}", status=status)
