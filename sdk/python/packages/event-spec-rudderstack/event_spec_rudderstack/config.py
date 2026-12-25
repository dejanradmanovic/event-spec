"""Configuration for the RudderStack provider."""

from __future__ import annotations

from dataclasses import dataclass, field

from event_spec import ProviderConfig, SecretType

DEFAULT_CHANNEL = "server"
"""The channel every message carries by default: the value RudderStack's server SDKs send."""
MAX_MESSAGE_BYTES = 32 * 1024
"""The largest message the provider sends, encoded as JSON, in bytes: the limit RudderStack's
own SDKs keep to. A larger call is rejected when it is made."""
MAX_REQUEST_BYTES = 500 * 1024
"""The largest request body the provider sends, in bytes: the limit RudderStack's own SDKs
keep to. A batch that would exceed it is split."""


@dataclass(frozen=True, repr=False)
class RudderStackConfig:
    """Settings for :class:`~event_spec_rudderstack.RudderStackProvider`.

    ``api_key`` is read according to ``secret_type``: the value itself by default, or the name
    of an environment variable, or a file path. ``repr()`` redacts it and the proxy URL.
    """

    api_key: str
    """The source's write key."""
    data_plane_url: str
    """The URL of the workspace's data plane, which RudderStack shows on the Connections page,
    or of a self-hosted rudder-server. Required. A path in it is kept, so a reverse proxy at
    ``https://example.com/rudderstack`` works too."""
    channel: str = DEFAULT_CHANNEL
    """The channel every message carries, such as ``server``, ``web`` or ``mobile``."""
    secret_type: SecretType = SecretType.INLINE
    provider_config: ProviderConfig = field(default_factory=ProviderConfig)
    """Batching, retry, rate limit (30 requests per second by default), proxy and timeout
    settings."""

    def __repr__(self) -> str:
        url = self.data_plane_url
        parts = [f"data_plane_url={'<redacted>' if '@' in url else repr(url)}"]
        parts.append(f"channel={self.channel!r}")
        parts.append("api_key=<redacted>")
        if self.secret_type is not SecretType.INLINE:
            parts.append(f"secret_type={self.secret_type.value!r}")
        if self.provider_config.proxy_url:
            parts.append("proxy_url=<redacted>")
            parts.append(f"proxy_mode={self.provider_config.proxy_mode.value!r}")
        return "RudderStackConfig(" + ", ".join(parts) + ")"
