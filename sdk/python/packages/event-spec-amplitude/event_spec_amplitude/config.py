"""Amplitude provider settings."""

from __future__ import annotations

from dataclasses import dataclass, field

from event_spec import ProviderConfig, SecretType

DEFAULT_ENDPOINT = "https://api2.amplitude.com/batch"


@dataclass(frozen=True)
class AmplitudeConfig:
    """Settings for :class:`~event_spec_amplitude.AmplitudeProvider`.

    ``api_key`` is read according to ``secret_type``: the key itself by default, or the name
    of an environment variable, or a file path. It is left out of ``repr()``.
    """

    api_key: str = field(repr=False)
    secret_type: SecretType = SecretType.INLINE
    endpoint: str = DEFAULT_ENDPOINT
    """Amplitude's batch API URL. Use ``https://api.eu.amplitude.com/batch`` for EU data
    residency."""
    provider_config: ProviderConfig = field(default_factory=ProviderConfig)
    """Batching, retry, rate limit, proxy and timeout settings."""
