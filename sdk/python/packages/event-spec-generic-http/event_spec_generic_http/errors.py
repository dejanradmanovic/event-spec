"""Errors the generic HTTP provider raises. None of them holds a secret: URLs are redacted,
and a token endpoint's error is reported by its RFC 6749 code and description only."""

from __future__ import annotations

from event_spec import EventSpecError


class GenericHttpError(EventSpecError):
    """A request or token fetch failed. ``status`` is the last HTTP status, if there was
    one; ``errors`` holds each failure when several requests of one flush failed."""

    def __init__(
        self,
        message: str,
        status: int | None = None,
        errors: tuple[GenericHttpError, ...] = (),
    ) -> None:
        super().__init__(message)
        self.status = status
        self.errors = errors


class ConfigError(GenericHttpError, ValueError):
    """The configuration is invalid; the message names the setting."""
