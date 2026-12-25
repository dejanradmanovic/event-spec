"""Mixpanel provider for the event-spec Python runtime: analytics calls to Mixpanel's track,
import and profile APIs, in the US, EU or India region.

::

    from event_spec import Client
    from event_spec_mixpanel import EU_HOST, MixpanelConfig, MixpanelProvider

    mixpanel = MixpanelProvider(MixpanelConfig(api_key="YOUR_PROJECT_TOKEN", host=EU_HOST))
    client = Client(providers=[mixpanel])
"""

from __future__ import annotations

from .config import (
    DEFAULT_GROUP_KEY,
    EU_HOST,
    IN_HOST,
    US_HOST,
    MixpanelApi,
    MixpanelConfig,
    MixpanelServiceAccount,
)
from .errors import ConfigError, MixpanelError
from .provider import MixpanelProvider

__all__ = [
    "DEFAULT_GROUP_KEY",
    "EU_HOST",
    "IN_HOST",
    "US_HOST",
    "ConfigError",
    "MixpanelApi",
    "MixpanelConfig",
    "MixpanelError",
    "MixpanelProvider",
    "MixpanelServiceAccount",
]
