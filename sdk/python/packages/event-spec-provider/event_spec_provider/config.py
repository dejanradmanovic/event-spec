"""event-spec server provider settings."""

from __future__ import annotations

from dataclasses import dataclass, field

from event_spec import ProviderConfig, SecretType


@dataclass(frozen=True)
class EventSpecConfig:
    """Settings for :class:`~event_spec_provider.EventSpecProvider`.

    ``api_key`` is read according to ``secret_type``: the key itself by default, or the name
    of an environment variable, or a file path. It is left out of ``repr()``.
    """

    base_url: str
    """The event-spec server's root URL, such as ``https://events.example.com``."""
    api_key: str = field(repr=False)
    """Sent as a bearer token in the ``Authorization`` header."""
    source: str
    """The name of the calling application, such as ``web-app``, sent with every call."""
    secret_type: SecretType = SecretType.INLINE
    provider_config: ProviderConfig = field(default_factory=ProviderConfig)
    """Batching, queue, retry, rate limit, proxy and timeout settings. A request never holds
    more than 500 events, whatever the batch size."""
