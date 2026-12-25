"""The GA4 provider."""

from __future__ import annotations

import json
import threading
import urllib.parse
from collections import OrderedDict
from collections.abc import Mapping, Sequence
from dataclasses import dataclass, replace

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
    UnsupportedOperationError,
    resolve_secret,
)

from .config import (
    MAX_EVENTS_PER_REQUEST,
    MAX_REMEMBERED_USERS,
    MAX_REQUEST_BYTES,
    MAX_USER_PROPERTIES,
    MAX_VALUE_LENGTH,
    MAX_VALUE_LENGTH_360,
    GA4Config,
    Region,
)
from .errors import ConfigError, GA4Error
from .mapper import Head, map_call, user_properties

NAME = "ga4"
VERSION = "0.1.0"

_HOSTS = {Region.GLOBAL: "www.google-analytics.com", Region.EU: "region1.google-analytics.com"}
_COLLECT_PATH = "/mp/collect"
_DEBUG_PATH = "/debug/mp/collect"

_RETRYABLE = (429, 500, 502, 503, 504)
"""The statuses sent again: rate limiting (429) and the server errors other than 501 and 505."""


@dataclass(frozen=True)
class _Event:
    head: Head
    event: str
    user: str


@dataclass(frozen=True)
class _Identify:
    user: str
    traits: Mapping[str, object]


class GA4Provider:
    """Sends analytics calls to a Google Analytics 4 data stream through the Measurement
    Protocol.

    track calls are sent as events and page calls as ``page_view`` events. identify keeps the
    user's traits and sends them as ``user_properties`` with that user's later events; group
    and alias raise :class:`~event_spec.UnsupportedOperationError`. Every call is checked when
    it is made, so one GA4 would drop raises :class:`~event_spec_ga4.GA4Error` then, and is
    queued without waiting for the network; a background thread sends the queue grouped by
    user, in requests of up to ``batch_size`` events (at most 25) under 130 kB. ``flush()``
    sends what is queued and waits for it. Redirects are not followed: a 3xx fails the
    request, so the API secret never goes to another address.

    Raises :class:`~event_spec_ga4.ConfigError` when the configuration is invalid, and
    :class:`~event_spec.SecretError` when the API secret can't be read.
    """

    def __init__(self, config: GA4Config) -> None:
        secret = resolve_secret(config.api_key, config.secret_type) if config.api_key else ""
        if not secret:
            raise ConfigError(
                "ga4: api_key is required: the data stream's Measurement Protocol API secret"
            )
        measurement_id = config.measurement_id.strip()
        firebase_app_id = config.firebase_app_id.strip()
        if measurement_id and firebase_app_id:
            raise ConfigError(
                "ga4: set measurement_id for a web data stream or firebase_app_id for an app"
                " data stream, not both"
            )
        if not measurement_id and not firebase_app_id:
            raise ConfigError(
                "ga4: measurement_id (a web data stream) or firebase_app_id (an app data"
                " stream) is required"
            )
        try:
            region = Region(str(config.region).strip().lower() or Region.GLOBAL)
        except ValueError:
            raise ConfigError(f"ga4: region {config.region!r}: want 'global' or 'eu'") from None
        self._query = {"api_secret": secret}
        if measurement_id:
            self._query["measurement_id"] = measurement_id
        else:
            self._query["firebase_app_id"] = firebase_app_id
        self._host = _HOSTS[region]
        self._web = bool(measurement_id)
        self._debug = config.debug
        self._identify = not config.disable_identify_user_properties
        self._max_value = MAX_VALUE_LENGTH_360 if config.analytics_360 else MAX_VALUE_LENGTH
        self._users = Users(MAX_REMEMBERED_USERS)

        pc = config.provider_config
        if tuple(pc.retry.retryable_statuses) == tuple(RetryConfig().retryable_statuses):
            pc = replace(pc, retry=replace(pc.retry, retryable_statuses=_RETRYABLE))
        try:
            self._transport = Transport(pc, follow_redirects=False)
        except ValueError:
            raise ConfigError("ga4: proxy_url: want an http or https URL") from None
        path = _DEBUG_PATH if config.debug else _COLLECT_PATH
        self._url = _with_query(
            self._transport.rewrite_url(f"https://{self._host}{path}"), self._query
        )
        self._batch_size = (
            pc.batch_size if 0 < pc.batch_size <= MAX_EVENTS_PER_REQUEST else MAX_EVENTS_PER_REQUEST
        )
        self._rate_limiter = RateLimiter(pc.rate_limit)
        self._repr = repr(config).replace("GA4Config(", "GA4Provider(", 1)
        self._queue: EventQueue[_Event | _Identify] = EventQueue(
            self._send,
            batch_size=pc.batch_size if pc.batch_size > 0 else 100,
            flush_interval=pc.flush_interval,
            max_size=pc.max_queue_size,
            overflow=pc.overflow_policy,
        )

    def __repr__(self) -> str:
        return self._repr

    def metadata(self) -> ProviderMetadata:
        return ProviderMetadata(
            name=NAME,
            version=VERSION,
            capabilities=ProviderCapabilities(
                track=True, identify=self._identify, group=False, page=True, alias=False
            ),
        )

    def hooks(self) -> Sequence[Hook]:
        return ()

    def track(self, msg: TrackMessage) -> None:
        """Queues the call as a GA4 event."""
        self._enqueue(msg)

    def page(self, msg: PageMessage) -> None:
        """Queues the call as a ``page_view`` event. Its name is the ``page_title``, and the
        ``url``, ``referrer`` and ``title`` properties are sent as ``page_location``,
        ``page_referrer`` and ``page_title``."""
        self._enqueue(msg)

    def identify(self, msg: IdentifyMessage) -> None:
        """Keeps the user's traits, to send as ``user_properties`` with the user's later
        events, which are matched by user ID, or by anonymous ID when the call has none. The
        traits are checked now; nothing is sent until the user's next event."""
        if not self._identify:
            raise UnsupportedOperationError("identify", NAME)
        key = user_key(msg.user_id, msg.anonymous_id)
        if not key:
            raise GA4Error("ga4: the identify call has neither a user ID nor an anonymous ID")
        traits = user_properties(msg.traits)
        if len(traits) > MAX_USER_PROPERTIES:
            raise GA4Error(
                f"ga4: the identify call has {len(traits)} user properties; GA4 takes at most"
                f" {MAX_USER_PROPERTIES}"
            )
        # Queued, so the traits reach the events that follow the call, and not those before it.
        self._queue.enqueue(_Identify(key, traits))

    def group(self, msg: GroupMessage) -> None:
        """Raises: GA4 has no group call."""
        raise UnsupportedOperationError("group", NAME)

    def alias(self, msg: AliasMessage) -> None:
        """Raises: GA4 has no alias call."""
        raise UnsupportedOperationError("alias", NAME)

    def flush(self) -> None:
        self._queue.flush()

    def shutdown(self) -> None:
        self._queue.shutdown()

    def _enqueue(self, msg: TrackMessage | PageMessage) -> None:
        head, event = map_call(msg, self._web, self._max_value)
        size = len(head.body([event]).encode())
        if size > MAX_REQUEST_BYTES:
            op = "page" if isinstance(msg, PageMessage) else "track"
            raise GA4Error(
                f"ga4: the {op} call is {size} bytes as JSON; a GA4 request must be under 130 kB"
            )
        self._queue.enqueue(_Event(head, event, user_key(msg.user_id, msg.anonymous_id)))

    def _send(self, batch: list[_Event | _Identify]) -> None:
        """Identify calls update their user's user properties in call order, so an event gets
        the traits identified before it. Events are grouped by request head (the IDs, IP and
        user properties), each group in call order, and each group is sent in requests of up
        to ``batch_size`` events within ``MAX_REQUEST_BYTES``. Every request is attempted;
        one failure is raised as it is, several as one :class:`GA4Error` holding each."""
        groups: dict[str, tuple[Head, list[str]]] = {}
        for item in batch:
            if isinstance(item, _Identify):
                self._users.merge(item.user, item.traits)
                continue
            head = replace(item.head, user_properties=self._users.get(item.user) or {})
            key = head.body([])
            groups.setdefault(key, (head, []))[1].append(item.event)

        errors: list[GA4Error] = []

        def post(head: Head, events: list[str]) -> None:
            try:
                self._post(head, events)
            except GA4Error as err:
                errors.append(err)

        for key, (head, events) in groups.items():
            overhead = len(key.encode())
            chunk: list[str] = []
            size = overhead
            for event in events:
                n = len(event.encode())
                add = n + 1 if chunk else n
                if chunk and (len(chunk) == self._batch_size or size + add > MAX_REQUEST_BYTES):
                    post(head, chunk)
                    chunk, size, add = [], overhead, n
                chunk.append(event)
                size += add
            if chunk:
                post(head, chunk)
        if len(errors) == 1:
            raise errors[0]
        if errors:
            raise GA4Error(
                f"ga4: {len(errors)} requests failed: " + "; ".join(str(e) for e in errors),
                errors=tuple(errors),
            )

    def _post(self, head: Head, events: list[str]) -> None:
        label = (
            f"{len(events)} events to {self._host}"
            if len(events) > 1
            else f"1 event to {self._host}"
        )
        body = head.body(events).encode()
        self._rate_limiter.wait()
        try:
            resp = self._transport.send(
                "POST", self._url, body, {"Content-Type": "application/json"}
            )
        except TransportError as err:
            # The transport's message quotes the URL, which holds the API secret.
            if err.status:
                raise _status_error(label, err.status) from None
            raise GA4Error(f"ga4: {label}: request failed") from None
        if not 200 <= resp.status < 300:
            raise _status_error(label, resp.status)
        if self._debug:
            _check_validation(label, resp.body)


def _status_error(label: str, status: int) -> GA4Error:
    reason = ": redirects are not followed" if 300 <= status < 400 else ""
    return GA4Error(f"ga4: {label}: HTTP {status}{reason}", status=status)


def _check_validation(label: str, body: bytes) -> None:
    """Raises for the validation server's messages, if any."""
    try:
        parsed = json.loads(body)
        messages = parsed.get("validationMessages") or []
    except (ValueError, AttributeError):
        raise GA4Error(f"ga4: {label}: the validation server's response is not JSON") from None
    reports = []
    for m in messages:
        s = f"{m.get('validationCode', '')}: {m.get('description', '')}"
        if m.get("fieldPath"):
            s = f"{m['fieldPath']}: {s}"
        reports.append(s)
    if reports:
        raise GA4Error(f"ga4: {label}: the validation server reports " + "; ".join(reports))


def _with_query(url: str, params: Mapping[str, str]) -> str:
    """``url`` with ``params`` added to its query, replacing a parameter of the same name, and
    the query sorted by name, as Go writes it."""
    parts = urllib.parse.urlsplit(url)
    pairs = [
        (k, v)
        for k, v in urllib.parse.parse_qsl(parts.query, keep_blank_values=True)
        if k not in params
    ]
    pairs.extend(params.items())
    pairs.sort(key=lambda kv: kv[0])
    query = urllib.parse.urlencode(pairs)
    return urllib.parse.urlunsplit(parts._replace(query=query))


def user_key(user_id: str, anonymous_id: str) -> str:
    """The key a user's traits are kept under: the user ID, or the anonymous ID without one."""
    if user_id:
        return "u:" + user_id
    if anonymous_id:
        return "a:" + anonymous_id
    return ""


class Users:
    """The identify traits of the users seen most recently, at most ``limit`` of them."""

    def __init__(self, limit: int) -> None:
        self._limit = limit
        self._props: OrderedDict[str, dict[str, object]] = OrderedDict()
        self._lock = threading.Lock()

    def merge(self, key: str, traits: Mapping[str, object]) -> None:
        """Adds traits to the user's, a trait replacing one of the same name."""
        if not key or not traits:
            return
        with self._lock:
            self._props[key] = {**self._props.get(key, {}), **traits}
            self._props.move_to_end(key)
            while len(self._props) > self._limit:
                self._props.popitem(last=False)

    def get(self, key: str) -> dict[str, object] | None:
        """The user's traits, which the caller must not change."""
        if not key:
            return None
        with self._lock:
            props = self._props.get(key)
            if props is not None:
                self._props.move_to_end(key)
            return props

    def __len__(self) -> int:
        with self._lock:
            return len(self._props)
