"""The Mixpanel provider."""

from __future__ import annotations

import base64
import json
import urllib.parse
from collections.abc import Callable, Sequence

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
    TrackMessage,
    Transport,
    TransportError,
    UnsupportedOperationError,
    resolve_secret,
)

from .config import DEFAULT_GROUP_KEY, US_HOST, MixpanelApi, MixpanelConfig
from .errors import ConfigError, MixpanelError
from .mapper import Call, EncodeError, Message, call, encode_list, problem

NAME = "mixpanel"
VERSION = "0.1.0"

MAX_BATCH_SIZE = 2000
"""The most events or profile updates Mixpanel takes in one request."""

_METADATA = ProviderMetadata(
    name=NAME,
    version=VERSION,
    capabilities=ProviderCapabilities(
        track=True, identify=True, group=True, page=False, alias=False
    ),
)

_REASONS = {
    401: ": Mixpanel rejected the credentials; check the project token or service account",
    403: (
        ": Mixpanel refused the request; check that host is the project's region "
        "and that the service account can reach the project"
    ),
    413: ": the request is too large; lower batch_size",
}


class MixpanelProvider:
    """Sends analytics calls to Mixpanel.

    Supports track, identify and group. ``page`` and ``alias`` raise
    :class:`~event_spec.UnsupportedOperationError`: Mixpanel has no page concept, and links an
    anonymous user to an identified one through the ``$device_id`` and ``$user_id`` that every
    event carries. Every call is queued and returns without waiting for the network; a
    background thread sends the queue in batches of up to ``batch_size``, at most 2000, one
    request per Mixpanel API, in the order the calls were made. ``flush()`` sends what is
    queued and waits for it. Redirects are not followed: a 3xx fails the request.

    With the track API every request is a form post with the token in its body, as Mixpanel's
    client SDKs send; with the import API every request is JSON, and events are authenticated.

    Raises :class:`~event_spec_mixpanel.ConfigError` when the configuration is invalid, and
    :class:`~event_spec.SecretError` when the token or the secret can't be read.
    """

    def __init__(self, config: MixpanelConfig) -> None:
        if not config.api_key:
            raise ConfigError("mixpanel: api_key is required: the Mixpanel project token")
        raw = config.host.strip() or US_HOST
        try:
            parts = urllib.parse.urlsplit(raw)
            valid = parts.scheme in ("http", "https") and bool(parts.hostname)
        except ValueError:
            valid = False
        if not valid:
            raise ConfigError(f"mixpanel: host: want an http or https URL such as {US_HOST}")
        # Not quoted: the URL holds credentials.
        if parts.username is not None or parts.password is not None:
            raise ConfigError(
                "mixpanel: host: credentials don't go in the host; set api_key or the "
                "service account"
            )
        if parts.query:
            raise ConfigError("mixpanel: host: want a URL without a query")
        self._host = raw.rstrip("/")

        account = config.service_account
        if config.api is None:
            api = MixpanelApi.IMPORT if account is not None else MixpanelApi.TRACK
        else:
            api = MixpanelApi(config.api)
        # An app would carry the secret, and /track doesn't take it.
        if api is MixpanelApi.TRACK and account is not None:
            raise ConfigError(
                "mixpanel: service account: it authenticates /import; set api to MixpanelApi.IMPORT"
            )
        if account is not None:
            for value, what in (
                (account.username, "username"),
                (account.secret, "secret"),
                (account.project_id, "project ID"),
            ):
                if not value:
                    raise ConfigError(f"mixpanel: service account: the {what} is required")
        self._api = api

        pc = config.provider_config
        try:
            self._transport = Transport(pc, follow_redirects=False)
        except ValueError:
            raise ConfigError("mixpanel: proxy_url: want an http or https URL") from None
        self._token = resolve_secret(config.api_key, config.secret_type)
        # /track and the profile APIs take ip=1 to place the update at the request's address:
        # in an app, the user's.
        query = "?ip=1&verbose=1"
        events = f"{self._host}/track{query}"
        self._events_auth: str | None = None
        if api is MixpanelApi.IMPORT:
            query = "?verbose=1"
            events = f"{self._host}/import?strict=1"
            self._events_auth = _basic_auth(self._token, "")
        if account is not None:
            events += "&project_id=" + urllib.parse.quote_plus(account.project_id)
            secret = resolve_secret(account.secret, config.secret_type)
            self._events_auth = _basic_auth(account.username, secret)
        self._events_url = self._transport.rewrite_url(events)
        self._engage_url = self._transport.rewrite_url(f"{self._host}/engage{query}")
        self._groups_url = self._transport.rewrite_url(f"{self._host}/groups{query}")

        self._group_key = config.group_key.strip() or DEFAULT_GROUP_KEY
        size = pc.batch_size if pc.batch_size > 0 else 100
        self._batch_size = min(size, MAX_BATCH_SIZE)
        self._rate_limiter = RateLimiter(pc.rate_limit)
        self._repr = repr(config).replace("MixpanelConfig(", "MixpanelProvider(", 1)
        self._queue: EventQueue[Call] = EventQueue(
            self._send,
            batch_size=size,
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
        """Queues a Mixpanel event of the same name."""
        self._enqueue(msg)

    def identify(self, msg: IdentifyMessage) -> None:
        """Queues an update that sets the traits on the user's profile."""
        self._enqueue(msg)

    def group(self, msg: GroupMessage) -> None:
        """Queues an update that sets the traits on the group's profile and, with a user ID,
        one that adds the group to the user's profile."""
        self._enqueue(msg)

    def page(self, msg: PageMessage) -> None:
        """Raises :class:`~event_spec.UnsupportedOperationError`: Mixpanel has no page
        concept."""
        raise UnsupportedOperationError("page", NAME)

    def alias(self, msg: AliasMessage) -> None:
        """Raises :class:`~event_spec.UnsupportedOperationError`: Mixpanel links an anonymous
        user to an identified one through the ``$device_id`` and ``$user_id`` that every event
        carries."""
        raise UnsupportedOperationError("alias", NAME)

    def flush(self) -> None:
        self._queue.flush()

    def shutdown(self) -> None:
        self._queue.shutdown()

    def _enqueue(self, msg: Message) -> None:
        # Checked and encoded now, so a call Mixpanel would reject, or a value JSON can't
        # hold, is reported for this call instead of failing a whole batch later.
        why = problem(msg)
        if why:
            raise MixpanelError(f"mixpanel: {why}")
        try:
            c = call(msg, self._token, self._group_key, self._api)
        except EncodeError as err:
            raise MixpanelError(str(err)) from None
        self._queue.enqueue(c)

    def _send(self, batch: list[Call]) -> None:
        """Sends the calls: events to /track or /import, user profile updates to /engage and
        group profile updates to /groups, each in requests of up to ``batch_size`` and in call
        order. Every request is attempted; one failure is raised as it is, several as one
        :class:`MixpanelError` holding each."""
        errors: list[MixpanelError] = []

        def each(items: list[bytes], send: Callable[[list[bytes]], None]) -> None:
            for start in range(0, len(items), self._batch_size):
                try:
                    send(items[start : start + self._batch_size])
                except MixpanelError as err:
                    errors.append(err)

        events = [c.event for c in batch if c.event is not None]
        if self._api is MixpanelApi.TRACK:
            each(events, lambda chunk: self._send_verbose("events", self._events_url, chunk))
        else:
            each(events, self._send_import)
        profiles = [c.profile for c in batch if c.profile is not None]
        each(profiles, lambda chunk: self._send_verbose("user profiles", self._engage_url, chunk))
        groups = [c.group for c in batch if c.group is not None]
        each(groups, lambda chunk: self._send_verbose("group profiles", self._groups_url, chunk))
        if len(errors) == 1:
            raise errors[0]
        if errors:
            raise MixpanelError(
                f"mixpanel: {len(errors)} requests failed: " + "; ".join(str(e) for e in errors),
                errors=tuple(errors),
            )

    def _send_import(self, events: list[bytes]) -> None:
        """Sends events to /import. With strict validation Mixpanel stores the valid events
        of a batch and reports the others, which are not sent again: they would fail the same
        way."""
        label = f"import to {self._host}"
        resp = self._post(label, self._events_url, self._events_auth, events)
        if 200 <= resp.status < 300:
            return
        if resp.status == 400:
            try:
                failed = json.loads(resp.body).get("failed_records")
            except (ValueError, AttributeError):
                failed = None
            if isinstance(failed, list) and failed:
                reasons: set[str] = set()
                for record in failed:
                    if not isinstance(record, dict):
                        continue
                    field = record.get("field")
                    message = record.get("message")
                    field = field if isinstance(field, str) else ""
                    message = message if isinstance(message, str) else ""
                    reasons.add(f"{field}: {message}" if field else message)
                raise MixpanelError(
                    f"mixpanel: Mixpanel rejected {len(failed)} of {len(events)} events: "
                    + "; ".join(sorted(reasons)),
                    status=400,
                )
        raise _status_error(label, resp.status)

    def _send_verbose(self, what: str, url: str, updates: list[bytes]) -> None:
        """Sends /track events, or user or group profile updates. Mixpanel answers 200 either
        way, and says in the body whether it took them."""
        label = f"{what} to {self._host}"
        resp = self._post(label, url, None, updates)
        if not 200 <= resp.status < 300:
            raise _status_error(label, resp.status)
        try:
            body = json.loads(resp.body)
        except ValueError:
            body = None
        if not isinstance(body, dict):
            raise MixpanelError(
                f"mixpanel: {label}: unexpected response; check that host is a Mixpanel API host"
            )
        status = body.get("status")
        if status is True or status != 1:
            noun = "events" if what == "events" else "updates"
            error = body.get("error")
            raise MixpanelError(
                f"mixpanel: {label}: Mixpanel rejected the {noun}: "
                f"{error if isinstance(error, str) else ''}"
            )

    def _post(self, label: str, url: str, auth: str | None, items: list[bytes]) -> HTTPResponse:
        payload = encode_list(items)
        if self._api is MixpanelApi.TRACK:
            # A form with the JSON in its data field, as Mixpanel's client SDKs send.
            body = b"data=" + urllib.parse.quote_plus(payload).encode()
            headers = {"Content-Type": "application/x-www-form-urlencoded"}
        else:
            body = payload
            headers = {"Content-Type": "application/json"}
        if auth is not None:
            headers["Authorization"] = auth
        self._rate_limiter.wait()
        try:
            return self._transport.send("POST", url, body, headers)
        except TransportError as err:
            # The transport's message quotes the URL, which may be the proxy's, with secrets.
            if err.status:
                raise _status_error(label, err.status) from None
            raise MixpanelError(f"mixpanel: {label}: request failed") from None


def _status_error(label: str, status: int) -> MixpanelError:
    reason = ": redirects are not followed" if 300 <= status < 400 else _REASONS.get(status, "")
    return MixpanelError(f"mixpanel: {label}: HTTP {status}{reason}", status=status)


def _basic_auth(user: str, password: str) -> str:
    return "Basic " + base64.b64encode(f"{user}:{password}".encode()).decode()
