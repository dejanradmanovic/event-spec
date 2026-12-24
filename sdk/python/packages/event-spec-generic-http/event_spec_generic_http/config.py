"""Generic HTTP provider settings."""

from __future__ import annotations

from collections.abc import Callable, Mapping
from dataclasses import dataclass, field
from datetime import datetime
from enum import StrEnum

from event_spec import ProviderConfig, SecretType

from .urls import redact_url

OPERATIONS = ("track", "identify", "group", "page", "alias")
"""The operations, in the order a flush sends them. Each goes to ``/<operation>`` by
default."""


@dataclass(frozen=True)
class Endpoints:
    """Where each operation is sent. Each is a path, joined to the base URL with the base
    URL's own path kept, or an absolute ``http`` or ``https`` URL used as is. An unset one
    keeps its default, such as ``/track``."""

    track: str = ""
    identify: str = ""
    group: str = ""
    page: str = ""
    alias: str = ""

    def __repr__(self) -> str:
        parts = [
            f"{op}={redact_url(getattr(self, op), relative=True)!r}"
            for op in OPERATIONS
            if getattr(self, op)
        ]
        return "Endpoints(" + ", ".join(parts) + ")"


@dataclass(frozen=True)
class Token:
    """An access token and when it expires. Without ``expires_at`` it is used until an
    endpoint rejects it."""

    access_token: str = field(repr=False)
    expires_at: datetime | None = None


class GrantType(StrEnum):
    """The OAuth 2.0 grants the provider can use without a user."""

    CLIENT_CREDENTIALS = "client_credentials"
    REFRESH_TOKEN = "refresh_token"


class ClientAuth(StrEnum):
    """How the client authenticates to the token endpoint."""

    BASIC = "basic"
    """HTTP Basic credentials (client_secret_basic, the RFC 6749 default)."""
    POST = "post"
    """Form fields (client_secret_post)."""


@dataclass(frozen=True)
class OAuth2:
    """Access tokens fetched from an OAuth 2.0 token endpoint (RFC 6749).

    ``client_secret`` and ``refresh_token`` are read like the API key, according to the
    config's ``secret_type``.
    """

    token_url: str
    client_id: str
    grant_type: GrantType = GrantType.CLIENT_CREDENTIALS
    client_secret: str = field(default="", repr=False)
    """Optional: without one, ``client_id`` is sent as a form field."""
    refresh_token: str = field(default="", repr=False)
    """Required for :attr:`GrantType.REFRESH_TOKEN`."""
    scopes: tuple[str, ...] = ()
    params: Mapping[str, str] = field(default_factory=dict, repr=False)
    """Extra form fields for the token request, such as ``audience``."""
    client_auth: ClientAuth = ClientAuth.BASIC
    on_refresh_token: Callable[[str], None] | None = field(default=None, repr=False)
    """Receives each new refresh token the token endpoint returns, so the app can store it."""

    def __repr__(self) -> str:
        parts = [
            f"token_url={redact_url(self.token_url)!r}",
            f"client_id={self.client_id!r}",
            f"grant_type={self.grant_type.value!r}",
        ]
        if self.client_secret:
            parts.append("client_secret=<redacted>")
        if self.refresh_token:
            parts.append("refresh_token=<redacted>")
        if self.scopes:
            parts.append(f"scopes={self.scopes!r}")
        if self.params:
            parts.append(f"params={sorted(self.params)!r} (values redacted)")
        parts.append(f"client_auth={self.client_auth.value!r}")
        return "OAuth2(" + ", ".join(parts) + ")"


@dataclass(frozen=True)
class GenericHttpConfig:
    """Settings for :class:`~event_spec_generic_http.GenericHttpProvider`.

    ``api_key``, ``auth.client_secret`` and ``auth.refresh_token`` are read according to
    ``secret_type``: the value itself by default, or the name of an environment variable, or
    a file path. ``repr()`` redacts every secret, header values and the credentials and query
    values of URLs included.
    """

    base_url: str
    """The absolute ``http`` or ``https`` URL the endpoints are resolved against."""
    endpoints: Endpoints = field(default_factory=Endpoints)
    method: str = "POST"
    """``POST`` or ``PUT``, for every endpoint."""
    headers: Mapping[str, str] = field(default_factory=dict)
    """Extra request headers. ``Content-Type`` is always ``application/json``, and
    ``Authorization`` comes from ``api_key``, ``auth`` or ``token_source`` when one is set."""
    single_event: bool = False
    """Send each event in its own request, as a bare JSON object, instead of a batch."""
    api_key: str = ""
    """The ``Authorization`` header's whole value, sent as is: include a scheme such as
    ``Bearer `` if the receiver expects one."""
    auth: OAuth2 | None = None
    token_source: Callable[[], Token] | None = None
    """Your own access tokens, for any other refresh mechanism. Called from the thread that
    sends, so it may block."""
    secret_type: SecretType = SecretType.INLINE
    provider_config: ProviderConfig = field(default_factory=ProviderConfig)
    """Batching, retry, rate limit (30 requests per second by default), proxy and timeout
    settings."""

    def __repr__(self) -> str:
        parts = [f"base_url={redact_url(self.base_url)!r}"]
        if any(getattr(self.endpoints, op) for op in OPERATIONS):
            parts.append(f"endpoints={self.endpoints!r}")
        parts.append(f"method={self.method!r}")
        if self.headers:
            parts.append(f"headers={sorted(self.headers)!r} (values redacted)")
        if self.single_event:
            parts.append("single_event=True")
        if self.api_key:
            parts.append("api_key=<redacted>")
        if self.auth is not None:
            parts.append(f"auth={self.auth!r}")
        if self.token_source is not None:
            parts.append("token_source=<set>")
        if self.secret_type is not SecretType.INLINE:
            parts.append(f"secret_type={self.secret_type.value!r}")
        return "GenericHttpConfig(" + ", ".join(parts) + ")"
