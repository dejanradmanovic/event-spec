"""The generic HTTP provider."""

from __future__ import annotations

import re
from collections.abc import Sequence
from dataclasses import dataclass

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
    TrackMessage,
    Transport,
    TransportError,
    resolve_secret,
)

from .config import OPERATIONS, GenericHttpConfig, GrantType
from .errors import ConfigError, GenericHttpError
from .mapper import EncodeError, Message, encode_event, operation
from .tokens import OAuth2Source, TokenCache
from .urls import move_credentials, parse_absolute, redact_url, resolve_endpoint

NAME = "generic-http"
VERSION = "0.1.0"

_METADATA = ProviderMetadata(
    name=NAME,
    version=VERSION,
    capabilities=ProviderCapabilities(track=True, identify=True, group=True, page=True, alias=True),
)

_HEADER_NAME = re.compile(r"^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$")


@dataclass(frozen=True)
class _Endpoint:
    url: str
    basic_auth: str
    label: str


@dataclass(frozen=True)
class _Queued:
    operation: str
    body: bytes


class GenericHttpProvider:
    """Sends analytics calls as JSON to configurable HTTP endpoints.

    Supports track, identify, group, page and alias. Every call is queued and returns
    without waiting for the network; a background thread sends the queue in batches, one
    request per operation, or one request per event with ``single_event``. ``flush()`` sends
    what is queued and waits for it. Redirects are not followed: a 3xx fails the request.

    Raises :class:`~event_spec_generic_http.ConfigError` when the configuration is invalid.
    """

    def __init__(self, config: GenericHttpConfig) -> None:
        pc = config.provider_config
        self._transport = Transport(pc, follow_redirects=False)

        base = parse_absolute("base_url", config.base_url)
        self._endpoints: dict[str, _Endpoint] = {}
        for op in OPERATIONS:
            field = f"endpoints.{op}"
            value = getattr(config.endpoints, op) or f"/{op}"
            resolved = resolve_endpoint(field, base, value).geturl()
            self._endpoints[op] = self._endpoint(resolved, op)

        self._method = config.method.upper()
        if self._method not in ("POST", "PUT"):
            raise ConfigError(f"generic-http: method: want POST or PUT, got {config.method!r}")

        sources = sum(
            1 for s in (config.api_key, config.auth, config.token_source) if s not in ("", None)
        )
        if sources > 1:
            raise ConfigError("generic-http: set only one of api_key, auth and token_source")
        for name, value in config.headers.items():
            if not _HEADER_NAME.match(name):
                raise ConfigError(f"generic-http: headers: {name!r} is not a valid header name")
            if any(c in value for c in "\r\n\0"):
                raise ConfigError(f"generic-http: headers.{name}: the value contains a line break")
            if name.lower() == "content-type":
                raise ConfigError(
                    "generic-http: headers: Content-Type is always application/json and "
                    "can't be set"
                )
            if name.lower() == "authorization" and sources:
                raise ConfigError(
                    "generic-http: headers: Authorization can't be set together with api_key, "
                    "auth or token_source"
                )
        self._headers = {**config.headers, "Content-Type": "application/json"}

        self._api_key = resolve_secret(config.api_key, config.secret_type) if config.api_key else ""
        self._tokens: TokenCache | None = None
        if config.token_source is not None:
            self._tokens = TokenCache(config.token_source)
        elif config.auth is not None:
            a = config.auth
            token_url = parse_absolute("auth.token_url", a.token_url).geturl()
            if not a.client_id:
                raise ConfigError("generic-http: auth.client_id is required")
            if a.grant_type is GrantType.REFRESH_TOKEN and not a.refresh_token:
                raise ConfigError(
                    "generic-http: auth.refresh_token is required for the refresh_token grant"
                )
            target = self._endpoint(token_url, "token")
            source = OAuth2Source(
                a,
                client_secret=resolve_secret(a.client_secret, config.secret_type)
                if a.client_secret
                else "",
                refresh_token=resolve_secret(a.refresh_token, config.secret_type)
                if a.refresh_token
                else "",
                url=target.url,
                url_basic_auth=target.basic_auth,
                transport=self._transport,
            )
            self._tokens = TokenCache(source.token)

        self._single_event = config.single_event
        # Token requests aren't limited: the limit is for the endpoints.
        self._rate_limiter = RateLimiter(pc.rate_limit)
        self._repr = repr(config).replace("GenericHttpConfig(", "GenericHttpProvider(", 1)
        self._queue: EventQueue[_Queued] = EventQueue(
            self._send,
            batch_size=pc.batch_size,
            flush_interval=pc.flush_interval,
            max_size=pc.max_queue_size,
            overflow=pc.overflow_policy,
        )

    def _endpoint(self, url: str, op: str) -> _Endpoint:
        rewritten, basic = move_credentials(self._transport.rewrite_url(url))
        return _Endpoint(rewritten, basic, f"{op} to {redact_url(url)}")

    def __repr__(self) -> str:
        return self._repr

    def metadata(self) -> ProviderMetadata:
        return _METADATA

    def hooks(self) -> Sequence[Hook]:
        return ()

    def track(self, msg: TrackMessage) -> None:
        self._enqueue(msg)

    def identify(self, msg: IdentifyMessage) -> None:
        self._enqueue(msg)

    def group(self, msg: GroupMessage) -> None:
        self._enqueue(msg)

    def page(self, msg: PageMessage) -> None:
        self._enqueue(msg)

    def alias(self, msg: AliasMessage) -> None:
        self._enqueue(msg)

    def flush(self) -> None:
        self._queue.flush()

    def shutdown(self) -> None:
        self._queue.shutdown()

    def _enqueue(self, msg: Message) -> None:
        # Encoded now, so a value JSON can't hold is reported for this call instead of
        # failing a whole batch later, and later changes to the message can't reach it.
        try:
            body = encode_event(msg)
        except EncodeError as err:
            raise GenericHttpError(str(err)) from None
        self._queue.enqueue(_Queued(operation(msg), body))

    def _send(self, batch: list[_Queued]) -> None:
        """Sends a batch one operation at a time: in one request per operation, or one by
        one in single-event mode. Every request is attempted; one failure is raised as it
        is, several as one :class:`GenericHttpError` holding each."""
        errors: list[GenericHttpError] = []
        for op in OPERATIONS:
            events = [q.body for q in batch if q.operation == op]
            if not events:
                continue
            bodies = events if self._single_event else [b'{"batch":[' + b",".join(events) + b"]}"]
            for body in bodies:
                try:
                    self._request(op, body)
                except GenericHttpError as err:
                    errors.append(err)
        if len(errors) == 1:
            raise errors[0]
        if errors:
            raise GenericHttpError(
                f"generic-http: {len(errors)} requests failed: "
                + "; ".join(str(e) for e in errors),
                errors=tuple(errors),
            )

    def _request(self, op: str, body: bytes) -> None:
        """Makes one request to ``op``'s endpoint. With a token, a 401 refreshes it and
        resends once."""
        endpoint = self._endpoints[op]
        for attempt in range(2):
            token = ""
            if self._tokens is not None:
                try:
                    token = self._tokens.get()
                except GenericHttpError:
                    raise
                except Exception as err:
                    # A token source's own error: its text is the app's, so it is kept.
                    raise GenericHttpError(f"generic-http: {op}: access token: {err}") from err
            headers = dict(self._headers)
            if token:
                headers["Authorization"] = f"Bearer {token}"
            elif self._api_key:
                headers["Authorization"] = self._api_key
            elif endpoint.basic_auth and not any(k.lower() == "authorization" for k in headers):
                headers["Authorization"] = endpoint.basic_auth

            self._rate_limiter.wait()
            try:
                resp = self._transport.send(self._method, endpoint.url, body, headers)
            except TransportError as err:
                # The transport's message quotes the URL, which may hold secrets.
                what = f"HTTP {err.status}" if err.status else "request failed"
                raise GenericHttpError(
                    f"generic-http: {endpoint.label}: {what}", status=err.status
                ) from None

            if resp.status == 401 and self._tokens is not None and token:
                self._tokens.invalidate(token)
                if attempt == 0:
                    continue
            if 200 <= resp.status < 300:
                return
            redirect = ": redirects are not followed" if 300 <= resp.status < 400 else ""
            raise GenericHttpError(
                f"generic-http: {endpoint.label}: HTTP {resp.status}{redirect}",
                status=resp.status,
            )
