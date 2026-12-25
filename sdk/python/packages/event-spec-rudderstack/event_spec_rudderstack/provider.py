"""The RudderStack provider."""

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

from .config import DEFAULT_CHANNEL, MAX_MESSAGE_BYTES, MAX_REQUEST_BYTES, RudderStackConfig
from .errors import ConfigError, RudderStackError
from .mapper import Encoded, EncodeError, Message, message, op, problem, timestamp

NAME = "rudderstack"
VERSION = "0.1.0"

_METADATA = ProviderMetadata(
    name=NAME,
    version=VERSION,
    capabilities=ProviderCapabilities(track=True, identify=True, group=True, page=True, alias=True),
)

_RETRYABLE = (429, 500, 502, 503, 504)
"""The statuses sent again: rate limiting (429) and the server errors other than 501 and 505."""

_OVERHEAD = len('{"batch":[]}')
"""The bytes of a request body around its messages."""

_REASONS = {
    400: ": RudderStack rejected the batch as malformed",
    401: (
        ": RudderStack rejected the write key; check api_key and that it belongs to this data"
        " plane's workspace"
    ),
    404: ": the source is disabled, or the URL is not a RudderStack data plane",
    413: ": the request is too large; lower batch_size",
}


class RudderStackProvider:
    """Sends analytics calls to a RudderStack data plane.

    Supports track, identify, group, page and alias. Every call is queued and returns without
    waiting for the network; a background thread sends the queue to ``/v1/batch`` in the order
    the calls were made, in requests of up to ``batch_size`` messages and
    :data:`~event_spec_rudderstack.MAX_REQUEST_BYTES`. ``flush()`` sends what is queued and waits
    for it. A call larger than :data:`~event_spec_rudderstack.MAX_MESSAGE_BYTES` is rejected when
    it is made. Redirects are not followed: a 3xx fails the request, so the write key never
    goes to another address.

    Raises :class:`~event_spec_rudderstack.ConfigError` when the configuration is invalid, and
    :class:`~event_spec.SecretError` when the write key can't be read. ``now`` is the clock
    for each message's ``sentAt``.
    """

    def __init__(
        self, config: RudderStackConfig, *, now: Callable[[], datetime] | None = None
    ) -> None:
        if not config.api_key:
            raise ConfigError(
                "rudderstack: api_key is required: the RudderStack source's write key"
            )
        raw = config.data_plane_url.strip()
        if not raw:
            raise ConfigError(
                "rudderstack: data_plane_url is required: the workspace's data plane, from"
                " RudderStack's Connections page"
            )
        try:
            parts = urllib.parse.urlsplit(raw)
            valid = parts.scheme in ("http", "https") and bool(parts.hostname)
        except ValueError:
            valid = False
        if not valid:
            raise ConfigError("rudderstack: data_plane_url: want an http or https URL")
        # Not quoted: the URL holds credentials.
        if parts.username is not None or parts.password is not None:
            raise ConfigError(
                "rudderstack: data_plane_url: credentials don't go in the URL; set api_key to"
                " the write key"
            )
        if parts.query:
            raise ConfigError("rudderstack: data_plane_url: want a URL without a query")
        self._host = raw.rstrip("/")
        self._channel = config.channel.strip() or DEFAULT_CHANNEL

        pc = config.provider_config
        if tuple(pc.retry.retryable_statuses) == tuple(RetryConfig().retryable_statuses):
            pc = replace(pc, retry=replace(pc.retry, retryable_statuses=_RETRYABLE))
        try:
            self._transport = Transport(pc, follow_redirects=False)
        except ValueError:
            raise ConfigError("rudderstack: proxy_url: want an http or https URL") from None
        key = resolve_secret(config.api_key, config.secret_type)
        self._auth = "Basic " + base64.b64encode(f"{key}:".encode()).decode()
        self._url = self._transport.rewrite_url(f"{self._host}/v1/batch")
        self._now = now or (lambda: datetime.now(UTC))
        self._rate_limiter = RateLimiter(pc.rate_limit)
        self._repr = repr(config).replace("RudderStackConfig(", "RudderStackProvider(", 1)
        self._queue: EventQueue[Encoded] = EventQueue(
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
        """Queues a RudderStack track message."""
        self._enqueue(msg)

    def identify(self, msg: IdentifyMessage) -> None:
        """Queues a RudderStack identify message."""
        self._enqueue(msg)

    def group(self, msg: GroupMessage) -> None:
        """Queues a RudderStack group message."""
        self._enqueue(msg)

    def page(self, msg: PageMessage) -> None:
        """Queues a RudderStack page message."""
        self._enqueue(msg)

    def alias(self, msg: AliasMessage) -> None:
        """Queues a RudderStack alias message, which links ``previous_id`` to ``user_id``."""
        self._enqueue(msg)

    def flush(self) -> None:
        self._queue.flush()

    def shutdown(self) -> None:
        self._queue.shutdown()

    def _enqueue(self, msg: Message) -> None:
        # Checked and encoded now, so a call RudderStack would reject, or a value JSON can't
        # hold, is reported for this call instead of failing a whole batch later.
        why = problem(msg)
        if why:
            raise RudderStackError(f"rudderstack: {why}")
        try:
            encoded = message(msg, self._channel)
        except EncodeError as err:
            raise RudderStackError(str(err)) from None
        if encoded.size > MAX_MESSAGE_BYTES:
            raise RudderStackError(
                f"rudderstack: the {op(msg)} call is {encoded.size} bytes as JSON; "
                f"the most a message may be is {MAX_MESSAGE_BYTES}"
            )
        self._queue.enqueue(encoded)

    def _send(self, batch: list[Encoded]) -> None:
        """Sends the messages in order, in requests whose body stays within
        ``MAX_REQUEST_BYTES``; the queue hands over at most ``batch_size`` at a time. Every
        message of a flush carries the same ``sentAt``. Every request is attempted; one failure
        is raised as it is, several as one :class:`RudderStackError` holding each."""
        sent_at = timestamp(self._now())
        errors: list[RudderStackError] = []
        chunk: list[bytes] = []
        size = _OVERHEAD

        def post() -> None:
            try:
                self._post(chunk)
            except RudderStackError as err:
                errors.append(err)

        for msg in batch:
            # The comma before every message but the first.
            add = msg.size + 1 if chunk else msg.size
            if chunk and size + add > MAX_REQUEST_BYTES:
                post()
                chunk = []
                size = _OVERHEAD
                add = msg.size
            chunk.append(msg.with_sent_at(sent_at))
            size += add
        if chunk:
            post()
        if len(errors) == 1:
            raise errors[0]
        if errors:
            raise RudderStackError(
                f"rudderstack: {len(errors)} requests failed: " + "; ".join(str(e) for e in errors),
                errors=tuple(errors),
            )

    def _post(self, messages: list[bytes]) -> None:
        label = f"batch to {self._host}"
        body = b'{"batch":[' + b",".join(messages) + b"]}"
        headers = {"Content-Type": "application/json", "Authorization": self._auth}
        self._rate_limiter.wait()
        try:
            resp = self._transport.send("POST", self._url, body, headers)
        except TransportError as err:
            # The transport's message quotes the URL, which may be the proxy's, with secrets.
            if err.status:
                raise _status_error(label, err.status) from None
            raise RudderStackError(f"rudderstack: {label}: request failed") from None
        if not 200 <= resp.status < 300:
            raise _status_error(label, resp.status)


def _status_error(label: str, status: int) -> RudderStackError:
    reason = ": redirects are not followed" if 300 <= status < 400 else _REASONS.get(status, "")
    return RudderStackError(f"rudderstack: {label}: HTTP {status}{reason}", status=status)
