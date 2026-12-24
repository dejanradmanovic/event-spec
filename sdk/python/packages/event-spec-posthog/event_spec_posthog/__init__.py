"""PostHog provider for the event-spec Python runtime: analytics calls to PostHog's capture
API, on PostHog Cloud or self-hosted.

::

    from event_spec import Client
    from event_spec_posthog import EU_HOST, PostHogConfig, PostHogProvider

    posthog = PostHogProvider(PostHogConfig(api_key="phc_YOUR_PROJECT_API_KEY", host=EU_HOST))
    client = Client(providers=[posthog])
"""

from __future__ import annotations

from .config import DEFAULT_GROUP_TYPE, EU_HOST, US_HOST, PostHogApi, PostHogConfig
from .errors import ConfigError, PostHogError
from .provider import PostHogProvider

__all__ = [
    "DEFAULT_GROUP_TYPE",
    "EU_HOST",
    "US_HOST",
    "ConfigError",
    "PostHogApi",
    "PostHogConfig",
    "PostHogError",
    "PostHogProvider",
]
