"""Configuration for the GA4 provider."""

from __future__ import annotations

from dataclasses import dataclass, field
from enum import StrEnum

from event_spec import ProviderConfig, SecretType

# Measurement Protocol limits. A call that breaks one fails when it is made, since GA4 accepts
# such a request and drops the data without saying so.

MAX_EVENTS_PER_REQUEST = 25
"""The most events one request may carry."""
MAX_PARAMS = 25
"""The most parameters one event may carry."""
MAX_USER_PROPERTIES = 25
"""The most user properties one request may carry."""
MAX_REQUEST_BYTES = 130_000 - 1
"""The largest request body the provider sends, in bytes: GA4 takes bodies under 130 kB."""
MAX_VALUE_LENGTH = 100
"""The longest a parameter sent as JSON may be, in characters: GA4's parameter value limit for
a standard property."""
MAX_VALUE_LENGTH_360 = 500
"""The limit for a Google Analytics 360 property."""
MAX_REMEMBERED_USERS = 10_000
"""How many users' identify traits the provider keeps. When a new user would exceed it, the
user identified or seen longest ago is forgotten."""


class Region(StrEnum):
    """The Measurement Protocol host a provider sends to."""

    GLOBAL = "global"
    """www.google-analytics.com."""
    EU = "eu"
    """region1.google-analytics.com, so the data is collected in the EU."""


@dataclass(frozen=True, repr=False)
class GA4Config:
    """Settings for :class:`~event_spec_ga4.GA4Provider`.

    Exactly one of ``measurement_id`` and ``firebase_app_id`` is required: ``measurement_id``
    for a web data stream, ``firebase_app_id`` for an app data stream. ``api_key`` is read
    according to ``secret_type``: the value itself by default, or the name of an environment
    variable, or a file path. ``repr()`` redacts it and the proxy URL.
    """

    api_key: str
    """The data stream's Measurement Protocol API secret."""
    measurement_id: str = ""
    """A web data stream's measurement ID, such as ``G-XXXXXXXXXX``. Each event's anonymous ID
    is sent as its ``client_id``."""
    firebase_app_id: str = ""
    """An app data stream's Firebase app ID. Each event's anonymous ID is sent as its
    ``app_instance_id``: the ID the Firebase SDK gives the app installation."""
    region: Region = Region.GLOBAL
    debug: bool = False
    """Sends every request to the validation server, ``/debug/mp/collect``, which reports what
    GA4 would reject. A request it finds a problem in fails with GA4's messages. Events sent
    there don't appear in reports."""
    analytics_360: bool = False
    """For a Google Analytics 360 property: a parameter sent as JSON may then be up to
    :data:`MAX_VALUE_LENGTH_360` characters instead of :data:`MAX_VALUE_LENGTH`."""
    disable_identify_user_properties: bool = False
    """Makes identify raise :class:`~event_spec.UnsupportedOperationError`. By default identify
    keeps the user's traits and sends them as ``user_properties`` with that user's later
    events, since the Measurement Protocol has no call that only sets user properties."""
    secret_type: SecretType = SecretType.INLINE
    provider_config: ProviderConfig = field(default_factory=ProviderConfig)
    """Batching, retry, rate limit (30 requests per second by default), proxy and timeout
    settings."""

    def __repr__(self) -> str:
        parts = []
        if self.measurement_id:
            parts.append(f"measurement_id={self.measurement_id!r}")
        if self.firebase_app_id:
            parts.append(f"firebase_app_id={self.firebase_app_id!r}")
        parts.append(f"region={Region(self.region).value!r}")
        if self.debug:
            parts.append("debug=True")
        if self.analytics_360:
            parts.append("analytics_360=True")
        if self.disable_identify_user_properties:
            parts.append("disable_identify_user_properties=True")
        parts.append("api_key=<redacted>")
        if self.secret_type is not SecretType.INLINE:
            parts.append(f"secret_type={self.secret_type.value!r}")
        if self.provider_config.proxy_url:
            parts.append("proxy_url=<redacted>")
            parts.append(f"proxy_mode={self.provider_config.proxy_mode.value!r}")
        return "GA4Config(" + ", ".join(parts) + ")"
