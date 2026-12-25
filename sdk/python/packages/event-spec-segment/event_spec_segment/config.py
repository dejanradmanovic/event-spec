"""Configuration for the Segment provider."""

from __future__ import annotations

from dataclasses import dataclass, field

from event_spec import ProviderConfig, SecretType

US_HOST = "https://api.segment.io"
"""Segment's US API host."""
EU_HOST = "https://events.eu1.segmentapis.com"
"""Segment's EU API host."""
MAX_MESSAGE_BYTES = 32 * 1024
"""The largest message Segment takes, encoded as JSON, in bytes. A larger call is rejected when
it is made."""
MAX_REQUEST_BYTES = 500_000
"""The largest request body the provider sends, in bytes. Segment takes batches of up to
500 KB; a batch that would exceed this is split."""


@dataclass(frozen=True, repr=False)
class SegmentConfig:
    """Settings for :class:`~event_spec_segment.SegmentProvider`.

    ``api_key`` is read according to ``secret_type``: the value itself by default, or the name
    of an environment variable, or a file path. ``repr()`` redacts it and the proxy URL.
    """

    api_key: str
    """The source's write key."""
    host: str = US_HOST
    """The Segment API host for the workspace's region: :data:`US_HOST` or :data:`EU_HOST`. A
    path in it is kept, so a reverse proxy at ``https://example.com/segment`` works too."""
    secret_type: SecretType = SecretType.INLINE
    provider_config: ProviderConfig = field(default_factory=ProviderConfig)
    """Batching, retry, rate limit (30 requests per second by default), proxy and timeout
    settings."""

    def __repr__(self) -> str:
        parts = [f"host={'<redacted>' if '@' in self.host else repr(self.host)}"]
        parts.append("api_key=<redacted>")
        if self.secret_type is not SecretType.INLINE:
            parts.append(f"secret_type={self.secret_type.value!r}")
        if self.provider_config.proxy_url:
            parts.append("proxy_url=<redacted>")
            parts.append(f"proxy_mode={self.provider_config.proxy_mode.value!r}")
        return "SegmentConfig(" + ", ".join(parts) + ")"
