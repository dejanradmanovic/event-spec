package io.eventspec.analytics

import java.util.concurrent.atomic.AtomicInteger
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking

class QueueTest {
  @Test
  fun aFailedTimedFlushDoesNotStopTheTimer() = runBlocking {
    val calls = AtomicInteger()
    val sent = mutableListOf<Int>()
    val queue =
        EventQueue<Int>(
            onFlush = { batch ->
              if (calls.incrementAndGet() == 1) throw IllegalStateException("down")
              synchronized(sent) { sent += batch }
            },
            opts = QueueOptions(flushIntervalMs = 50),
            scope = CoroutineScope(Dispatchers.Default),
        )
    queue.enqueue(1)
    delay(200)
    queue.enqueue(2)
    delay(200)
    assertEquals(listOf(2), synchronized(sent) { sent.toList() })
    queue.shutdown()
  }

  @Test
  fun anExplicitFlushStillThrows() = runBlocking {
    val queue =
        EventQueue<Int>(
            onFlush = { throw IllegalStateException("down") },
            opts = QueueOptions(flushIntervalMs = 0),
        )
    queue.enqueue(1)
    assertFailsWith<IllegalStateException> { queue.flush() }
  }
}
