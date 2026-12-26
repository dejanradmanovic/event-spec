"""Amplitude provider for the event-spec Python runtime.

::

    from event_spec import Client
    from event_spec_amplitude import AmplitudeConfig, AmplitudeProvider

    client = Client(providers=[AmplitudeProvider(AmplitudeConfig(api_key="..."))])
"""

from __future__ import annotations

from .config import DEFAULT_ENDPOINT, AmplitudeConfig
from .provider import AmplitudeError, AmplitudeProvider, ConfigError

__all__ = [
    "DEFAULT_ENDPOINT",
    "AmplitudeConfig",
    "AmplitudeError",
    "AmplitudeProvider",
    "ConfigError",
]
