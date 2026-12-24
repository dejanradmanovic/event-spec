"""Configuration for the PostHog provider."""

from __future__ import annotations

from dataclasses import dataclass, field
from enum import StrEnum

from event_spec import ProviderConfig, SecretType

US_HOST = "https://us.i.posthog.com"
"""PostHog Cloud's US ingestion host."""
EU_HOST = "https://eu.i.posthog.com"
"""PostHog Cloud's EU ingestion host."""
DEFAULT_GROUP_TYPE = "company"
"""The group type group calls identify by default."""


class PostHogApi(StrEnum):
    """A PostHog ingestion API."""

    CAPTURE_V1 = "capture_v1"
    """``/i/v1/analytics/events``, with the project API key in the ``Authorization`` header.
    PostHog reports a result for every event: an event it asks to be retried is sent again,
    and a dropped one is reported."""
    BATCH = "batch"
    """The legacy ``/batch/`` endpoint, with the key in the body, for an older self-hosted
    PostHog."""


@dataclass(frozen=True, repr=False)
class PostHogConfig:
    """Settings for :class:`~event_spec_posthog.PostHogProvider`.

    ``api_key`` is read according to ``secret_type``: the value itself by default, or the name
    of an environment variable, or a file path. ``repr()`` redacts it and the proxy URL.
    """

    api_key: str
    """The project API key, which starts with ``phc_``."""
    host: str = US_HOST
    """The ingestion host: :data:`US_HOST`, :data:`EU_HOST` or a self-hosted PostHog's URL. A
    path in it is kept, so a reverse proxy at ``https://example.com/ingest`` works too."""
    api: PostHogApi = PostHogApi.CAPTURE_V1
    group_type: str = DEFAULT_GROUP_TYPE
    """The PostHog group type a group call identifies, such as ``company`` or ``team``. The
    group call carries only the group's ID, so it is set here."""
    secret_type: SecretType = SecretType.INLINE
    provider_config: ProviderConfig = field(default_factory=ProviderConfig)
    """Batching, retry, rate limit (30 requests per second by default), proxy and timeout
    settings."""

    def __repr__(self) -> str:
        parts = [
            f"host={'<redacted>' if '@' in self.host else repr(self.host)}",
            f"api={self.api.value!r}",
            f"group_type={self.group_type!r}",
            "api_key=<redacted>",
        ]
        if self.secret_type is not SecretType.INLINE:
            parts.append(f"secret_type={self.secret_type.value!r}")
        if self.provider_config.proxy_url:
            parts.append("proxy_url=<redacted>")
            parts.append(f"proxy_mode={self.provider_config.proxy_mode.value!r}")
        return "PostHogConfig(" + ", ".join(parts) + ")"
