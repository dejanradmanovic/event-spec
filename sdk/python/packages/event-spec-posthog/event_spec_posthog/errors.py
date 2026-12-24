"""Errors the PostHog provider raises. None of them holds the API key or the proxy URL."""

from __future__ import annotations

from event_spec import EventSpecError


class PostHogError(EventSpecError):
    """A call or a request failed. ``status`` is the last HTTP status, if there was one;
    ``errors`` holds each failure when several happened in one flush."""

    def __init__(
        self,
        message: str,
        status: int | None = None,
        errors: tuple[PostHogError, ...] = (),
    ) -> None:
        super().__init__(message)
        self.status = status
        self.errors = errors


class ConfigError(PostHogError, ValueError):
    """The configuration is invalid; the message names the setting."""
