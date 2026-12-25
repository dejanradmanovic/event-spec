"""The built-in sampling hook.

``user_id_hash`` sampling makes the same keep/drop decision as the Go, TypeScript, Kotlin
and Swift runtimes for the same user id and rate, so a user sampled in on the frontend is
sampled in on the backend too.
"""

from __future__ import annotations

import random
from collections.abc import Callable
from dataclasses import dataclass
from enum import StrEnum

from .errors import EventDroppedError
from .hooks import BaseHook, EventEnvelope, HookContext, HookHints


class SamplingStrategy(StrEnum):
    USER_ID_HASH = "user_id_hash"
    RANDOM = "random"
    NONE = "none"


@dataclass(frozen=True)
class SamplingPolicy:
    strategy: SamplingStrategy
    rate: float
    """Fraction of events to keep, from 0 (none) to 1 (all)."""


SamplingLookup = Callable[[str], SamplingPolicy | None]
"""Returns an event's sampling policy, or ``None`` to keep every occurrence."""


class SampledError(EventDroppedError):
    """Raised by :class:`SamplingHook` for a sampled-out event. The client treats it as a
    drop, not a failure."""

    def __init__(self, event_name: str) -> None:
        self.event_name = event_name
        super().__init__("sampling policy", f"event {event_name!r} dropped by sampling policy")


class SamplingHook(BaseHook):
    """Applies each event's declared sampling policy in the ``before`` stage."""

    def __init__(self, lookup: SamplingLookup) -> None:
        self._lookup = lookup

    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        policy = self._lookup(hc.event_name)
        if policy is None:
            return None
        if policy.strategy is SamplingStrategy.USER_ID_HASH:
            keep = hash_keep(hc.context.user_id, policy.rate)
        elif policy.strategy is SamplingStrategy.RANDOM:
            keep = random.random() < policy.rate
        else:
            return None
        if not keep:
            raise SampledError(hc.event_name)
        return None


_FNV_OFFSET_BASIS = 0x811C9DC5
_FNV_PRIME = 0x01000193


def fnv1a32(s: str) -> int:
    """FNV-1a 32-bit over the UTF-8 bytes of ``s``; the same value as Go's ``hash/fnv``
    ``New32a``. Python ints don't overflow, so every step masks to 32 bits."""
    h = _FNV_OFFSET_BASIS
    for byte in s.encode("utf-8"):
        h ^= byte
        h = (h * _FNV_PRIME) & 0xFFFFFFFF
    return h


def hash_keep(user_id: str, rate: float) -> bool:
    """True when ``user_id`` hashes into the kept fraction ``[0, rate)``."""
    return fnv1a32(user_id) / 2**32 < rate
