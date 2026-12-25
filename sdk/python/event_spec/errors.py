"""Exceptions raised by the event-spec runtime. All of them derive from EventSpecError."""

from __future__ import annotations


class EventSpecError(Exception):
    """Base class for every exception the event-spec runtime raises."""


class UnsupportedOperationError(EventSpecError):
    """Raised by a provider for an operation its vendor has no equivalent for.

    Providers raise this rather than silently doing nothing, so the caller learns the event
    was not delivered. It shows up as a failed result for that provider.
    """

    def __init__(self, operation: str, provider: str = "") -> None:
        self.operation = operation
        self.provider = provider
        where = f" by provider {provider!r}" if provider else ""
        super().__init__(f"unsupported provider operation: {operation}{where}")


class EventDroppedError(EventSpecError):
    """Raised by a ``before`` hook to drop an event on purpose (sampling, consent, bot traffic,
    test accounts).

    The client does not treat this as a failure: ``track`` returns normally and
    ``track_detailed`` returns a result with ``dropped=True`` and ``drop_reason`` set to
    :attr:`reason`. Raise any other exception from ``before`` to cancel the event with an error
    instead.

    :param reason: why the event was dropped, such as ``"no consent"``.
    :param message: the exception's message. Defaults to ``reason``.
    """

    def __init__(self, reason: str = "", message: str | None = None) -> None:
        self.reason = reason
        super().__init__(reason if message is None else message)
