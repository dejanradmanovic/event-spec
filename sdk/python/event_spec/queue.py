"""An in-memory event buffer for providers: batching, periodic flush and overflow handling.

A provider enqueues each message and sends batches from ``flush_fn``, which runs on the
queue's background thread (or on the caller's thread for an explicit :meth:`flush`). Calls
to ``flush_fn`` never overlap, so batches go out in order.

**At interpreter exit** every queue that hasn't been shut down is shut down from an
``atexit`` handler, which sends what is still buffered. That covers a normal exit, including
the end of a short-lived script. It does not cover ``os._exit()``, a fatal signal, or a
process killed with SIGKILL; call ``client.shutdown()`` (or ``flush()``) yourself where that
matters.
"""

from __future__ import annotations

import atexit
import logging
import threading
import time
import weakref
from collections import deque
from collections.abc import Callable
from enum import StrEnum
from typing import Any, Generic, TypeVar

from .errors import EventSpecError

T = TypeVar("T")

logger = logging.getLogger("event_spec.queue")

DEFAULT_BATCH_SIZE = 100
DEFAULT_FLUSH_INTERVAL = 10.0
DEFAULT_MAX_SIZE = 10_000


class OverflowPolicy(StrEnum):
    """What :meth:`EventQueue.enqueue` does when the buffer is full."""

    DROP_OLDEST = "drop_oldest"
    """Evict the oldest buffered message to make room. The default."""
    DROP_NEWEST = "drop_newest"
    """Discard the new message; ``enqueue`` returns ``False``."""
    BLOCK = "block"
    """Wait for room (up to ``timeout``), applying backpressure to the caller."""


class QueueClosedError(EventSpecError):
    """Raised by ``enqueue`` and ``flush`` after ``shutdown``."""


class QueueFullError(EventSpecError):
    """Raised by ``enqueue`` under :attr:`OverflowPolicy.BLOCK` when ``timeout`` expires."""


class EventQueue(Generic[T]):
    """A thread-safe buffer that hands batches of at most ``batch_size`` items to
    ``flush_fn``: when ``batch_size`` items are waiting, every ``flush_interval`` seconds,
    on :meth:`flush`, and on :meth:`shutdown`."""

    def __init__(
        self,
        flush_fn: Callable[[list[T]], None],
        *,
        batch_size: int = DEFAULT_BATCH_SIZE,
        flush_interval: float = DEFAULT_FLUSH_INTERVAL,
        max_size: int = DEFAULT_MAX_SIZE,
        overflow: OverflowPolicy = OverflowPolicy.DROP_OLDEST,
    ) -> None:
        if batch_size <= 0 or max_size <= 0 or flush_interval <= 0:
            raise ValueError("batch_size, max_size and flush_interval must be positive")
        self._flush_fn = flush_fn
        self._batch_size = batch_size
        self._interval = flush_interval
        self._max_size = max_size
        self._overflow = overflow

        self._buf: deque[T] = deque()
        self._cond = threading.Condition()
        self._send_lock = threading.Lock()  # serialises flush_fn calls
        self._closed = False
        self._dropped = 0

        self._worker = threading.Thread(target=self._run, name="event-spec-queue", daemon=True)
        self._worker.start()
        _live_queues.add(self)

    def __len__(self) -> int:
        with self._cond:
            return len(self._buf)

    @property
    def dropped(self) -> int:
        """How many messages the overflow policy has discarded so far."""
        with self._cond:
            return self._dropped

    def enqueue(self, item: T, timeout: float | None = None) -> bool:
        """Buffers ``item``. Returns ``False`` if the overflow policy discarded it.

        ``timeout`` applies only to :attr:`OverflowPolicy.BLOCK`: ``None`` waits as long as it
        takes, otherwise :class:`QueueFullError` is raised when it expires.
        """
        with self._cond:
            if self._closed:
                raise QueueClosedError("event queue is shut down")
            if len(self._buf) >= self._max_size:
                if self._overflow is OverflowPolicy.DROP_NEWEST:
                    self._dropped += 1
                    return False
                if self._overflow is OverflowPolicy.DROP_OLDEST:
                    self._buf.popleft()
                    self._dropped += 1
                else:
                    has_room = self._cond.wait_for(
                        lambda: self._closed or len(self._buf) < self._max_size, timeout
                    )
                    if self._closed:
                        raise QueueClosedError("event queue is shut down")
                    if not has_room:
                        raise QueueFullError(f"event queue still full after {timeout}s")
            self._buf.append(item)
            if len(self._buf) >= self._batch_size:
                self._cond.notify_all()
            return True

    def flush(self) -> None:
        """Sends everything buffered now, on the calling thread, and waits for it.

        Raises the first exception ``flush_fn`` raised, after attempting every batch.
        """
        with self._cond:
            if self._closed:
                raise QueueClosedError("event queue is shut down")
        self._send_all()

    def shutdown(self, timeout: float | None = 5.0) -> None:
        """Stops the background thread and sends what is left. Safe to call more than once;
        only the first call sends anything."""
        with self._cond:
            if self._closed:
                return
            self._closed = True
            self._cond.notify_all()
        self._worker.join(timeout)
        _live_queues.discard(self)
        self._send_all()

    def _take_all(self) -> list[T]:
        with self._cond:
            items = list(self._buf)
            self._buf.clear()
            self._cond.notify_all()  # wakes enqueue callers blocked on a full buffer
            return items

    def _send_all(self) -> None:
        with self._send_lock:
            items = self._take_all()
            first_error: Exception | None = None
            for start in range(0, len(items), self._batch_size):
                try:
                    self._flush_fn(items[start : start + self._batch_size])
                except Exception as err:
                    first_error = first_error or err
            if first_error is not None:
                raise first_error

    def _run(self) -> None:
        deadline = time.monotonic() + self._interval
        while True:
            with self._cond:
                while not self._closed and len(self._buf) < self._batch_size:
                    remaining = deadline - time.monotonic()
                    if remaining <= 0:
                        break
                    self._cond.wait(remaining)
                if self._closed:
                    return
            try:
                self._send_all()
            except Exception:
                logger.exception("event-spec: background flush failed; the batch was dropped")
            deadline = time.monotonic() + self._interval


_live_queues: weakref.WeakSet[EventQueue[Any]] = weakref.WeakSet()


@atexit.register
def _shutdown_live_queues() -> None:
    for q in list(_live_queues):
        try:
            q.shutdown()
        except Exception:
            logger.exception("event-spec: flushing a queue at exit failed")
