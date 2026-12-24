"""Access tokens: caching and refresh, and the OAuth 2.0 token request."""

from __future__ import annotations

import base64
import json
import threading
from collections.abc import Callable
from datetime import UTC, datetime, timedelta

from event_spec import Transport, TransportError

from .config import ClientAuth, GrantType, OAuth2, Token
from .errors import GenericHttpError
from .urls import form_encode, form_escape, redact_url

MAX_REFRESH_MARGIN = timedelta(seconds=60)
"""How long before a token expires it is refreshed, unless a tenth of its lifetime is
shorter."""


def refresh_time(start: datetime, expires_at: datetime | None) -> datetime | None:
    """When a token obtained at ``start`` and expiring at ``expires_at`` is refreshed;
    ``None``: never."""
    if expires_at is None:
        return None
    lifetime = expires_at - start
    return expires_at - min(MAX_REFRESH_MARGIN, lifetime / 10)


def _utcnow() -> datetime:
    return datetime.now(UTC)


class TokenCache:
    """Holds one access token and refreshes it: before it expires, and when an endpoint
    rejects it. Only one fetch runs at a time; threads that need a token meanwhile wait for
    it."""

    def __init__(
        self, fetch: Callable[[], Token], *, now: Callable[[], datetime] = _utcnow
    ) -> None:
        self._fetch = fetch
        self._now = now
        self._lock = threading.Lock()
        self._token = ""
        self._refresh_at: datetime | None = None

    def _current(self) -> str:
        if self._token and (self._refresh_at is None or self._now() < self._refresh_at):
            return self._token
        return ""

    def get(self) -> str:
        token = self._current()
        if token:
            return token
        with self._lock:
            token = self._current()
            if token:
                return token
            start = self._now()
            fetched = self._fetch()
            if not fetched.access_token:
                raise GenericHttpError(
                    "generic-http: access token: the token source returned an empty token"
                )
            expires_at = fetched.expires_at
            if expires_at is not None and expires_at.tzinfo is None:
                expires_at = expires_at.replace(tzinfo=UTC)
            self._token = fetched.access_token
            self._refresh_at = refresh_time(start, expires_at)
            return self._token

    def invalidate(self, rejected: str) -> None:
        """Drops the token if it is still the one an endpoint rejected, so concurrent
        rejections of the same token cause one refresh."""
        with self._lock:
            if self._token == rejected:
                self._token = ""


class OAuth2Source:
    """Fetches tokens from an OAuth 2.0 token endpoint. ``url`` is the token URL after the
    proxy settings, with any credentials moved to ``url_basic_auth``."""

    def __init__(
        self,
        auth: OAuth2,
        *,
        client_secret: str,
        refresh_token: str,
        url: str,
        url_basic_auth: str,
        transport: Transport,
    ) -> None:
        self._auth = auth
        self._client_secret = client_secret
        self._refresh_token = refresh_token
        self._url = url
        self._url_basic_auth = url_basic_auth
        self._transport = transport
        self._label = f"token endpoint {redact_url(auth.token_url)}"

    def token(self) -> Token:
        a = self._auth
        form = {"grant_type": a.grant_type.value}
        if a.grant_type is GrantType.REFRESH_TOKEN and self._refresh_token:
            form["refresh_token"] = self._refresh_token
        if a.scopes:
            form["scope"] = " ".join(a.scopes)
        form.update(a.params)
        headers = {
            "Content-Type": "application/x-www-form-urlencoded",
            "Accept": "application/json",
        }
        if self._client_secret and a.client_auth is ClientAuth.BASIC:
            # RFC 6749 section 2.3.1: the credentials are form-encoded before Basic encoding.
            credentials = f"{form_escape(a.client_id)}:{form_escape(self._client_secret)}"
            headers["Authorization"] = "Basic " + base64.b64encode(credentials.encode()).decode()
        else:
            form["client_id"] = a.client_id
            if self._client_secret:
                form["client_secret"] = self._client_secret
            if self._url_basic_auth:
                headers["Authorization"] = self._url_basic_auth

        start = _utcnow()
        try:
            resp = self._transport.send("POST", self._url, form_encode(form).encode(), headers)
        except TransportError as err:
            # The transport's message quotes the URL, which may hold secrets.
            what = f"HTTP {err.status}" if err.status else "request failed"
            raise GenericHttpError(
                f"generic-http: access token: {self._label}: {what}", status=err.status
            ) from None
        if not 200 <= resp.status < 300:
            reason = _token_error(resp.status, resp.body)
            raise GenericHttpError(
                f"generic-http: access token: {self._label}: {reason}", status=resp.status
            )
        try:
            body = json.loads(resp.body)
        except ValueError:
            body = None
        if not isinstance(body, dict):
            raise GenericHttpError(
                f"generic-http: access token: {self._label}: the response is not a JSON "
                "token response"
            )
        access_token = _string(body.get("access_token"))
        if not access_token:
            raise GenericHttpError(
                f"generic-http: access token: {self._label}: the response has no access_token"
            )
        token_type = _string(body.get("token_type"))
        if token_type and token_type.lower() != "bearer":
            raise GenericHttpError(
                f"generic-http: access token: {self._label}: token_type {token_type!r} is not "
                "supported; want Bearer"
            )
        expires_at = None
        expires_in = body.get("expires_in")
        try:
            seconds = float(expires_in) if expires_in is not None else 0.0
        except (TypeError, ValueError):
            seconds = 0.0
        if seconds > 0:
            expires_at = start + timedelta(seconds=seconds)
        rotated = _string(body.get("refresh_token"))
        if rotated:
            changed = rotated != self._refresh_token
            self._refresh_token = rotated
            if changed and a.on_refresh_token is not None:
                a.on_refresh_token(rotated)
        return Token(access_token, expires_at)


def _string(value: object) -> str:
    return value if isinstance(value, str) else ""


def _token_error(status: int, body: bytes) -> str:
    """Describes a failed token response by its status and its RFC 6749 error code and
    description, which carry no secrets."""
    try:
        err = json.loads(body)
    except ValueError:
        err = None
    code = _string(err.get("error")) if isinstance(err, dict) else ""
    if not code:
        return f"HTTP {status}"
    description = _string(err.get("error_description")) if isinstance(err, dict) else ""
    return f"HTTP {status}: {code}" + (f" ({description})" if description else "")
