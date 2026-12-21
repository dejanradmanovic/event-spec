"""Analytics context and the 4-level merge chain.

Precedence, lowest to highest: global → transaction → client → invocation.

The transaction level is ambient per-request state. It is kept in a ``contextvars``
variable, so it is correct across threads *and* asyncio tasks: each thread starts with no
transaction, and each task works on a copy of the context it was created in.
"""

from __future__ import annotations

import contextvars
from collections.abc import Iterator, Mapping
from contextlib import contextmanager
from dataclasses import dataclass, field


@dataclass(frozen=True)
class AnalyticsContext:
    """Identity and attributes attached to every event.

    ``attributes`` keys such as ``ip_address``, ``user_agent``, ``locale``, ``timezone``,
    ``library``, ``app``, ``device``, ``os``, ``network`` and ``screen`` are promoted to the
    typed fields of the provider ``MessageContext``; every other key is passed through in its
    ``extra``.
    """

    user_id: str = ""
    anonymous_id: str = ""
    attributes: Mapping[str, object] = field(default_factory=dict)


# A transaction is the same shape as any other level; the separate name documents intent.
TransactionContext = AnalyticsContext


def merge(base: AnalyticsContext, override: AnalyticsContext) -> AnalyticsContext:
    """Combines two contexts. Non-empty override fields win; attributes merge key by key."""
    return AnalyticsContext(
        user_id=override.user_id or base.user_id,
        anonymous_id=override.anonymous_id or base.anonymous_id,
        attributes={**base.attributes, **override.attributes},
    )


_current_transaction: contextvars.ContextVar[AnalyticsContext | None] = contextvars.ContextVar(
    "event_spec_transaction", default=None
)


@contextmanager
def transaction(tx: AnalyticsContext) -> Iterator[AnalyticsContext]:
    """Binds ``tx`` as the transaction context for the duration of the ``with`` block.

    Every client sees it at level 2 of the merge chain. Use it from request middleware::

        with event_spec.transaction(AnalyticsContext(user_id=request.user.id)):
            return handler(request)

    The binding is restored on exit and does not leak into other threads or tasks.
    """
    token = _current_transaction.set(tx)
    try:
        yield tx
    finally:
        _current_transaction.reset(token)


def current_transaction() -> AnalyticsContext | None:
    """Returns the transaction context bound by :func:`transaction`, if any."""
    return _current_transaction.get()
