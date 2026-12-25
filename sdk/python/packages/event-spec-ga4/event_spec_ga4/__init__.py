"""Google Analytics 4 provider for the event-spec Python runtime: track and page calls to a
GA4 web or app data stream through the Measurement Protocol, with identify traits sent as
user properties on the user's later events.

::

    from event_spec import Client, SecretType
    from event_spec_ga4 import GA4Config, GA4Provider

    ga4 = GA4Provider(
        GA4Config(
            api_key="GA4_API_SECRET",
            secret_type=SecretType.ENV_VAR,
            measurement_id="G-XXXXXXXXXX",
        )
    )
    client = Client(providers=[ga4])
"""

from __future__ import annotations

from .config import (
    MAX_EVENTS_PER_REQUEST,
    MAX_PARAMS,
    MAX_REMEMBERED_USERS,
    MAX_REQUEST_BYTES,
    MAX_USER_PROPERTIES,
    MAX_VALUE_LENGTH,
    MAX_VALUE_LENGTH_360,
    GA4Config,
    Region,
)
from .errors import ConfigError, GA4Error
from .provider import GA4Provider

__all__ = [
    "MAX_EVENTS_PER_REQUEST",
    "MAX_PARAMS",
    "MAX_REMEMBERED_USERS",
    "MAX_REQUEST_BYTES",
    "MAX_USER_PROPERTIES",
    "MAX_VALUE_LENGTH",
    "MAX_VALUE_LENGTH_360",
    "ConfigError",
    "GA4Config",
    "GA4Error",
    "GA4Provider",
    "Region",
]
