"""RudderStack provider for the event-spec Python runtime: track, identify, group, page and
alias calls to the HTTP API of a RudderStack data plane, Cloud or self-hosted.

::

    from event_spec import Client
    from event_spec_rudderstack import RudderStackConfig, RudderStackProvider

    rudderstack = RudderStackProvider(
        RudderStackConfig(
            api_key="YOUR_WRITE_KEY",
            data_plane_url="https://yourcompany.dataplane.rudderstack.com",
        )
    )
    client = Client(providers=[rudderstack])
"""

from __future__ import annotations

from .config import DEFAULT_CHANNEL, MAX_MESSAGE_BYTES, MAX_REQUEST_BYTES, RudderStackConfig
from .errors import ConfigError, RudderStackError
from .provider import RudderStackProvider

__all__ = [
    "DEFAULT_CHANNEL",
    "MAX_MESSAGE_BYTES",
    "MAX_REQUEST_BYTES",
    "ConfigError",
    "RudderStackConfig",
    "RudderStackError",
    "RudderStackProvider",
]
