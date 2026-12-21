"""The event-spec server provider for the event-spec Python runtime.

::

    from event_spec import Client
    from event_spec_provider import EventSpecConfig, EventSpecProvider

    provider = EventSpecProvider(
        EventSpecConfig(base_url="https://events.example.com", api_key="...", source="api")
    )
    client = Client(providers=[provider])
"""

from __future__ import annotations

from .config import EventSpecConfig
from .provider import EventSpecProvider, EventSpecServerError, ProviderShutdownError

__all__ = ["EventSpecConfig", "EventSpecProvider", "EventSpecServerError", "ProviderShutdownError"]
