"""Generic HTTP provider for the event-spec Python runtime: analytics calls as JSON to
endpoints you configure.

::

    from event_spec import Client
    from event_spec_generic_http import GenericHttpConfig, GenericHttpProvider

    collector = GenericHttpProvider(GenericHttpConfig(base_url="https://collector.internal/api"))
    client = Client(providers=[collector])
"""

from __future__ import annotations

from .config import (
    ClientAuth,
    Endpoints,
    GenericHttpConfig,
    GrantType,
    OAuth2,
    Token,
)
from .errors import ConfigError, GenericHttpError
from .provider import GenericHttpProvider

__all__ = [
    "ClientAuth",
    "ConfigError",
    "Endpoints",
    "GenericHttpConfig",
    "GenericHttpError",
    "GenericHttpProvider",
    "GrantType",
    "OAuth2",
    "Token",
]
