"""Segment provider for the event-spec Python runtime: track, identify, group, page and alias
calls to Segment's HTTP Tracking API, in the US or EU region.

::

    from event_spec import Client
    from event_spec_segment import EU_HOST, SegmentConfig, SegmentProvider

    segment = SegmentProvider(SegmentConfig(api_key="YOUR_WRITE_KEY", host=EU_HOST))
    client = Client(providers=[segment])
"""

from __future__ import annotations

from .config import EU_HOST, MAX_MESSAGE_BYTES, MAX_REQUEST_BYTES, US_HOST, SegmentConfig
from .errors import ConfigError, SegmentError
from .provider import SegmentProvider

__all__ = [
    "EU_HOST",
    "MAX_MESSAGE_BYTES",
    "MAX_REQUEST_BYTES",
    "US_HOST",
    "ConfigError",
    "SegmentConfig",
    "SegmentError",
    "SegmentProvider",
]
