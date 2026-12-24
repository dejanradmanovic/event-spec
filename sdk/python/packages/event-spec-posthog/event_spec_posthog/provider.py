"""The PostHog provider."""

from __future__ import annotations

import json
import time
import urllib.parse
import uuid
from collections.abc import Callable, Mapping, Sequence
from dataclasses import replace
from datetime import UTC, datetime

from event_spec import (
    AliasMessage,
    EventQueue,
    GroupMessage,
    Hook,
    HTTPResponse,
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

from .config import DEFAULT_GROUP_TYPE, US_HOST, PostHogApi, PostHogConfig
from .errors import ConfigError, PostHogError
from .mapper import EncodeError, Event, Message, event, problem, string, timestamp

NAME = "posthog"
VERSION = "0.1.0"
_SDK_INFO = f"event-spec-python/{VERSION}"

_CAPTURE_V1_RETRYABLE = (404, 408, 429, 500, 502, 503, 504)
"""PostHog's capture v1 statuses worth another attempt."""

_METADATA = ProviderMetadata(
    name=NAME,
    version=VERSION,
    capabilities=ProviderCapabilities(track=True, identify=True, group=True, page=True, alias=True),
)

_REASONS = {
    401: ": PostHog rejected the project API key",
    402: ": the PostHog project is over its billing quota",
    413: ": the request is too large; lower batch_size",
}


class PostHogProvider:
    """Sends analytics calls to PostHog.

    Supports track, identify, group, page and alias. Every call is queued and returns without
    waiting for the network; a background thread sends the queue in batches of up to
    ``batch_size`` events, in the order the calls were made. ``flush()`` sends what is queued
    and waits for it. Redirects are not followed: a 3xx fails the request.

    Raises :class:`~event_spec_posthog.ConfigError` when the configuration is invalid, and
    :class:`~event_spec.SecretError` when the API key can't be read.
    """

    def __init__(self, config: PostHogConfig, *, now: Callable[[], datetime] | None = None) -> None:
        if not config.api_key:
            raise ConfigError("posthog: api_key is required: the PostHog project API key")
        raw = config.host.strip() or US_HOST
        try:
            parts = urllib.parse.urlsplit(raw)
            valid = parts.scheme in ("http", "https") and bool(parts.hostname)
        except ValueError:
            valid = False
        if not valid:
            raise ConfigError(f"posthog: host: want an http or https URL such as {US_HOST}")
        # Not quoted: the URL holds credentials.
        if parts.username is not None or parts.password is not None:
            raise ConfigError(
                "posthog: host: credentials don't go in the host; set api_key to the project "
                "API key"
            )
        if parts.query:
            raise ConfigError("posthog: host: want a URL without a query")
        self._host = raw.rstrip("/")
        self._api = PostHogApi(config.api)
        path = "/batch/" if self._api is PostHogApi.BATCH else "/i/v1/analytics/events"

        pc = config.provider_config
        if self._api is PostHogApi.CAPTURE_V1 and tuple(pc.retry.retryable_statuses) == tuple(
            RetryConfig().retryable_statuses
        ):
            # The default set is the legacy API's; capture v1 also retries 404 and 408.
            pc = replace(pc, retry=replace(pc.retry, retryable_statuses=_CAPTURE_V1_RETRYABLE))
        try:
            self._transport = Transport(pc, follow_redirects=False)
        except ValueError:
            raise ConfigError("posthog: proxy_url: want an http or https URL") from None
        self._url = self._transport.rewrite_url(self._host + path)
        self._retry = pc.retry
        self._api_key = resolve_secret(config.api_key, config.secret_type)
        self._group_type = config.group_type.strip() or DEFAULT_GROUP_TYPE
        self._batch_size = pc.batch_size if pc.batch_size > 0 else 100
        self._now = now or (lambda: datetime.now(UTC))
        self._rate_limiter = RateLimiter(pc.rate_limit)
        self._repr = repr(config).replace("PostHogConfig(", "PostHogProvider(", 1)
        self._queue: EventQueue[Event] = EventQueue(
            self._send,
            batch_size=self._batch_size,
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
        """Queues a PostHog event of the same name."""
        self._enqueue(msg)

    def identify(self, msg: IdentifyMessage) -> None:
        """Queues a ``$identify`` event that sets the person's properties."""
        self._enqueue(msg)

    def group(self, msg: GroupMessage) -> None:
        """Queues a ``$groupidentify`` event for the configured group type."""
        self._enqueue(msg)

    def page(self, msg: PageMessage) -> None:
        """Queues a ``$pageview`` event."""
        self._enqueue(msg)

    def alias(self, msg: AliasMessage) -> None:
        """Queues a ``$create_alias`` event, which attaches ``previous_id`` to ``user_id``."""
        self._enqueue(msg)

    def flush(self) -> None:
        self._queue.flush()

    def shutdown(self) -> None:
        self._queue.shutdown()

    def _enqueue(self, msg: Message) -> None:
        # Checked and encoded now, so a call PostHog would drop, or a value JSON can't hold,
        # is reported for this call instead of failing a whole batch later.
        why = problem(msg)
        if why:
            raise PostHogError(f"posthog: {why}")
        try:
            e = event(msg, self._group_type)
        except EncodeError as err:
            raise PostHogError(str(err)) from None
        self._queue.enqueue(e)

    def _send(self, batch: list[Event]) -> None:
        """Sends the events in order, in requests of up to ``batch_size``. Every request is
        attempted; one failure is raised as it is, several as one :class:`PostHogError`
        holding each."""
        errors: list[PostHogError] = []
        for start in range(0, len(batch), self._batch_size):
            chunk = batch[start : start + self._batch_size]
            try:
                if self._api is PostHogApi.BATCH:
                    self._send_legacy(chunk)
                else:
                    self._send_capture_v1(chunk)
            except PostHogError as err:
                errors.append(err)
        _raise(errors)

    def _send_legacy(self, events: list[Event]) -> None:
        body = (
            b'{"api_key":'
            + string(self._api_key).encode()
            + b',"batch":['
            + b",".join(e.body for e in events)
            + b"]}"
        )
        resp = self._post(body, {})
        if not 200 <= resp.status < 300:
            raise self._status_error(resp.status)

    def _send_capture_v1(self, events: list[Event]) -> None:
        """Sends to capture v1, then sends again the events PostHog asks to be retried, with
        the same request ID, and reports the ones it drops."""
        headers = {
            "Authorization": f"Bearer {self._api_key}",
            "PostHog-Sdk-Info": _SDK_INFO,
            "PostHog-Request-Id": str(uuid.uuid4()),
        }
        attempts = 0

        def attempt_headers() -> Mapping[str, str]:
            nonlocal attempts
            attempts += 1
            return {
                "PostHog-Attempt": str(attempts),
                "PostHog-Request-Timestamp": timestamp(self._now()),
            }

        errors: list[PostHogError] = []
        pending = events
        backoff = min(self._retry.initial_backoff, self._retry.max_backoff)
        round_ = 0
        while True:
            body = (
                b'{"created_at":"'
                + timestamp(self._now()).encode()
                + b'","batch":['
                + b",".join(e.body for e in pending)
                + b"]}"
            )
            try:
                resp = self._post(body, headers, attempt_headers)
                if not 200 <= resp.status < 300:
                    raise self._status_error(resp.status)
                retry, dropped = self._results(resp.body, pending)
            except PostHogError as err:
                _raise([*errors, err])
                raise
            if dropped is not None:
                errors.append(dropped)
            if not retry:
                _raise(errors)
                return
            if round_ >= self._retry.max_retries:
                _raise(
                    [
                        *errors,
                        PostHogError(
                            f"posthog: {len(retry)} events were still not stored after "
                            f"{round_ + 1} attempts"
                        ),
                    ]
                )
            time.sleep(backoff)
            backoff = min(backoff * 2, self._retry.max_backoff)
            pending = retry
            round_ += 1

    def _results(self, body: bytes, events: list[Event]) -> tuple[list[Event], PostHogError | None]:
        """Reads capture v1's per-event results: the events to send again, and the ones
        dropped. An event without a result was stored."""
        try:
            results = json.loads(body).get("results")
        except (ValueError, AttributeError):
            results = None
        if not isinstance(results, dict):
            raise PostHogError(
                f"posthog: capture to {self._host}: the response has no per-event results; "
                "check that host is a PostHog ingestion host"
            )
        retry: list[Event] = []
        dropped = 0
        reasons: set[str] = set()
        for e in events:
            r = results.get(e.uuid)
            if not isinstance(r, dict):
                continue
            if r.get("result") == "retry":
                retry.append(e)
            elif r.get("result") == "drop":
                dropped += 1
                details = r.get("details")
                if isinstance(details, str) and details:
                    reasons.add(details)
        if not dropped:
            return retry, None
        why = ": " + ", ".join(sorted(reasons)) if reasons else ""
        return retry, PostHogError(
            f"posthog: PostHog dropped {dropped} of {len(events)} events{why}"
        )

    def _post(
        self,
        body: bytes,
        headers: Mapping[str, str],
        attempt_headers: Callable[[], Mapping[str, str]] | None = None,
    ) -> HTTPResponse:
        self._rate_limiter.wait()
        try:
            return self._transport.send(
                "POST",
                self._url,
                body,
                {**headers, "Content-Type": "application/json", "User-Agent": _SDK_INFO},
                attempt_headers=attempt_headers,
            )
        except TransportError as err:
            # The transport's message quotes the URL, which may be the proxy's, with secrets.
            if err.status:
                raise self._status_error(err.status) from None
            raise PostHogError(f"posthog: capture to {self._host}: request failed") from None

    def _status_error(self, status: int) -> PostHogError:
        reason = ": redirects are not followed" if 300 <= status < 400 else _REASONS.get(status, "")
        return PostHogError(
            f"posthog: capture to {self._host}: HTTP {status}{reason}", status=status
        )


def _raise(errors: list[PostHogError]) -> None:
    if len(errors) == 1:
        raise errors[0]
    if errors:
        raise PostHogError(
            f"posthog: {len(errors)} failures: " + "; ".join(str(e) for e in errors),
            errors=tuple(errors),
        )
