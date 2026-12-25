"""Errors the Mixpanel provider raises. None of them holds the token, the service account's
secret or the proxy URL."""

from __future__ import annotations

from event_spec import EventSpecError


class MixpanelError(EventSpecError):
    """A call or a request failed. ``status`` is the last HTTP status, if there was one;
    ``errors`` holds each failure when several requests failed in one flush."""

    def __init__(
        self,
        message: str,
        status: int | None = None,
        errors: tuple[MixpanelError, ...] = (),
    ) -> None:
        super().__init__(message)
        self.status = status
        self.errors = errors


class ConfigError(MixpanelError, ValueError):
    """The configuration is invalid; the message names the setting."""
