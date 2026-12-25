"""Configuration for the Mixpanel provider."""

from __future__ import annotations

from dataclasses import dataclass, field
from enum import StrEnum

from event_spec import ProviderConfig, SecretType

US_HOST = "https://api.mixpanel.com"
"""Mixpanel's US API host."""
EU_HOST = "https://api-eu.mixpanel.com"
"""Mixpanel's EU API host."""
IN_HOST = "https://api-in.mixpanel.com"
"""Mixpanel's India API host."""
DEFAULT_GROUP_KEY = "company"
"""The group key group calls identify by default."""


class MixpanelApi(StrEnum):
    """The Mixpanel API that track calls go to."""

    TRACK = "track"
    """``/track``, the API Mixpanel's own client SDKs use: the project token in each event and
    no ``Authorization`` header, as a form post. Mixpanel drops ``/track`` events more than 5
    days old."""
    IMPORT = "import"
    """``/import``, for servers: authenticated with the project token or a service account. It
    takes events of any age, and reports the ones it rejects."""


@dataclass(frozen=True, repr=False)
class MixpanelServiceAccount:
    """A Mixpanel service account with access to the project. ``secret`` is read as the
    config's ``secret_type`` says, as the token is. ``repr()`` redacts it."""

    username: str
    secret: str
    project_id: str
    """The Mixpanel project's ID, which ``/import`` needs with a service account."""

    def __repr__(self) -> str:
        return (
            f"MixpanelServiceAccount(username={self.username!r}, secret=<redacted>, "
            f"project_id={self.project_id!r})"
        )


@dataclass(frozen=True, repr=False)
class MixpanelConfig:
    """Settings for :class:`~event_spec_mixpanel.MixpanelProvider`.

    ``api_key`` and the service account's secret are read according to ``secret_type``: the
    value itself by default, or the name of an environment variable, or a file path. ``repr()``
    redacts them and the proxy URL.
    """

    api_key: str
    """The project token."""
    host: str = US_HOST
    """The API host for the project's data residency region: :data:`US_HOST`, :data:`EU_HOST`
    or :data:`IN_HOST`. A path in it is kept, so a reverse proxy at
    ``https://example.com/mixpanel`` works too."""
    api: MixpanelApi | None = None
    """Where track calls go. Defaults to :attr:`MixpanelApi.TRACK`, or to
    :attr:`MixpanelApi.IMPORT` with a service account."""
    service_account: MixpanelServiceAccount | None = None
    """A service account that authenticates ``/import`` instead of the project token. It needs
    the import API: never ship it in an app. The profile APIs always use the project token."""
    group_key: str = DEFAULT_GROUP_KEY
    """The Mixpanel group key a group call identifies, such as ``company``. The group call
    carries only the group's ID, so it is set here."""
    secret_type: SecretType = SecretType.INLINE
    provider_config: ProviderConfig = field(default_factory=ProviderConfig)
    """Batching, retry, rate limit (30 requests per second by default), proxy and timeout
    settings."""

    def __repr__(self) -> str:
        parts = [f"host={'<redacted>' if '@' in self.host else repr(self.host)}"]
        if self.api is not None:
            parts.append(f"api={MixpanelApi(self.api).value!r}")
        parts.append(f"group_key={self.group_key!r}")
        parts.append("api_key=<redacted>")
        if self.service_account is not None:
            parts.append(f"service_account={self.service_account!r}")
        if self.secret_type is not SecretType.INLINE:
            parts.append(f"secret_type={self.secret_type.value!r}")
        if self.provider_config.proxy_url:
            parts.append("proxy_url=<redacted>")
            parts.append(f"proxy_mode={self.provider_config.proxy_mode.value!r}")
        return "MixpanelConfig(" + ", ".join(parts) + ")"
