from __future__ import annotations

import threading
import time

import pytest

from event_spec import EventQueue, OverflowPolicy, QueueClosedError, QueueFullError
from event_spec.queue import _shutdown_live_queues

SLOW = 60.0  # an interval long enough that the timer never fires during a test


class Sink:
    def __init__(self) -> None:
        self.batches: list[list[int]] = []
        self.cond = threading.Condition()

    def __call__(self, batch: list[int]) -> None:
        with self.cond:
            self.batches.append(batch)
            self.cond.notify_all()

    def wait_for(self, n: int, timeout: float = 2.0) -> None:
        with self.cond:
            assert self.cond.wait_for(lambda: len(self.batches) >= n, timeout)

    @property
    def items(self) -> list[int]:
        return [i for b in self.batches for i in b]


def test_flush_sends_in_batches_and_in_order() -> None:
    sink = Sink()
    q = EventQueue(sink, batch_size=10, flush_interval=SLOW)
    q._send_lock.acquire()  # hold off the batch-size trigger so flush() sees all 25
    for i in range(25):
        q.enqueue(i)
    q._send_lock.release()
    q.flush()
    sink.wait_for(1)
    q.shutdown()
    assert sink.items == list(range(25))
    assert all(len(b) <= 10 for b in sink.batches)


def test_reaching_batch_size_triggers_background_flush() -> None:
    sink = Sink()
    q = EventQueue(sink, batch_size=3, flush_interval=SLOW)
    for i in range(3):
        q.enqueue(i)
    sink.wait_for(1)
    assert sink.batches == [[0, 1, 2]]
    q.shutdown()


def test_interval_triggers_background_flush() -> None:
    sink = Sink()
    q = EventQueue(sink, batch_size=100, flush_interval=0.05)
    q.enqueue(1)
    sink.wait_for(1)
    assert sink.items == [1]
    q.shutdown()


def test_drop_oldest() -> None:
    sink = Sink()
    q = EventQueue(sink, batch_size=100, max_size=3, flush_interval=SLOW)
    for i in range(5):
        assert q.enqueue(i)
    assert q.dropped == 2
    q.shutdown()
    assert sink.items == [2, 3, 4]


def test_drop_newest() -> None:
    sink = Sink()
    q = EventQueue(
        sink, batch_size=100, max_size=3, flush_interval=SLOW, overflow=OverflowPolicy.DROP_NEWEST
    )
    results = [q.enqueue(i) for i in range(5)]
    assert results == [True, True, True, False, False]
    q.shutdown()
    assert sink.items == [0, 1, 2]


def test_block_times_out_then_unblocks_on_flush() -> None:
    sink = Sink()
    q = EventQueue(
        sink, batch_size=100, max_size=2, flush_interval=SLOW, overflow=OverflowPolicy.BLOCK
    )
    q.enqueue(0)
    q.enqueue(1)
    with pytest.raises(QueueFullError):
        q.enqueue(2, timeout=0.01)

    done = threading.Event()

    def blocked() -> None:
        q.enqueue(3)
        done.set()

    t = threading.Thread(target=blocked)
    t.start()
    time.sleep(0.05)
    assert not done.is_set()
    q.flush()
    assert done.wait(2.0)
    t.join()
    q.shutdown()
    assert sink.items == [0, 1, 3]


def test_shutdown_wakes_blocked_enqueue() -> None:
    q = EventQueue(Sink(), max_size=1, flush_interval=SLOW, overflow=OverflowPolicy.BLOCK)
    q.enqueue(0)
    errors: list[Exception] = []

    def blocked() -> None:
        try:
            q.enqueue(1)
        except Exception as err:
            errors.append(err)

    t = threading.Thread(target=blocked)
    t.start()
    time.sleep(0.05)
    q.shutdown()
    t.join(2.0)
    assert len(errors) == 1
    assert isinstance(errors[0], QueueClosedError)


def test_shutdown_flushes_and_closes() -> None:
    sink = Sink()
    q = EventQueue(sink, flush_interval=SLOW)
    q.enqueue(1)
    q.shutdown()
    q.shutdown()
    assert sink.batches == [[1]]
    with pytest.raises(QueueClosedError):
        q.enqueue(2)
    with pytest.raises(QueueClosedError):
        q.flush()


def test_flush_raises_flush_fn_error_and_keeps_going() -> None:
    sent: list[list[int]] = []

    def flaky(batch: list[int]) -> None:
        sent.append(batch)
        if len(sent) == 1:
            raise ConnectionError("boom")

    q = EventQueue(flaky, batch_size=2, flush_interval=SLOW)
    q._send_lock.acquire()
    for i in range(4):
        q.enqueue(i)
    q._send_lock.release()
    with pytest.raises(ConnectionError):
        q.flush()
    q.shutdown()
    assert sent == [[0, 1], [2, 3]]


def test_exit_handler_flushes_live_queues() -> None:
    sink = Sink()
    q = EventQueue(sink, flush_interval=SLOW)
    q.enqueue(7)
    _shutdown_live_queues()
    assert sink.items == [7]
    with pytest.raises(QueueClosedError):
        q.enqueue(8)


@pytest.mark.parametrize("kwargs", [{"batch_size": 0}, {"max_size": -1}, {"flush_interval": 0}])
def test_rejects_non_positive_settings(kwargs: dict[str, float]) -> None:
    with pytest.raises(ValueError, match="must be positive"):
        EventQueue(Sink(), **kwargs)  # type: ignore[arg-type]
