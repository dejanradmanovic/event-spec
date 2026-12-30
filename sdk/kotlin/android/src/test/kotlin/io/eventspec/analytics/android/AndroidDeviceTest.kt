package io.eventspec.analytics.android

import android.app.Activity
import android.app.Application
import android.content.Context
import android.net.ConnectivityManager
import com.sun.net.httpserver.HttpServer
import io.eventspec.analytics.*
import io.eventspec.analytics.eventspec.EventSpecConfig
import io.eventspec.analytics.eventspec.EventSpecProvider
import java.io.File
import java.net.InetSocketAddress
import java.util.Collections
import kotlin.test.*
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.*
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

// These run on the code of Android 8 itself, with its SharedPreferences, files and activities.
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [26], manifest = Config.NONE)
class AndroidDeviceTest {
  private lateinit var server: HttpServer
  private val app: Application
    get() = RuntimeEnvironment.getApplication()

  private val arrived = Collections.synchronizedList(mutableListOf<JsonObject>())
  @Volatile private var network = true

  private val names
    get() = arrived.toList().map { it["event_name"]!!.jsonPrimitive.content }

  private val directory
    get() = File(app.noBackupFilesDir, "event-spec")

  private val preferences
    get() = app.getSharedPreferences("event-spec", Context.MODE_PRIVATE)

  @BeforeTest
  fun start() {
    server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
    server.createContext("/") { ex ->
      val body = Json.parseToJsonElement(ex.requestBody.readBytes().decodeToString()).jsonObject
      if (network) body["events"]?.jsonArray?.forEach { arrived += it.jsonObject }
      ex.sendResponseHeaders(if (network) 202 else 503, -1)
      ex.close()
    }
    server.start()
  }

  @AfterTest
  fun stop() {
    server.stop(0)
  }

  // A second one stands for the app after a restart.
  private inner class App(
      sessionTimeoutMs: Long = 60_000,
      val device: AndroidDevice = AndroidDevice(app, sessionTimeoutMs),
  ) {
    val client =
        Client(
            ClientOptions(
                providers =
                    listOf(
                        EventSpecProvider(
                            EventSpecConfig(
                                baseUrl = "http://127.0.0.1:${server.address.port}",
                                apiKey = "k",
                                source = "s",
                                providerConfig =
                                    ProviderConfig(
                                        flushIntervalMs = 60_000,
                                        retryConfig = RetryConfig(maxRetries = 0),
                                    ),
                                eventStore = device.eventStore(),
                            ),
                        ),
                    ),
                hooks = listOf(device.hook),
            ),
        )

    suspend fun track(name: String) = client.track(Event(name))

    suspend fun flush() {
      runCatching { client.flush() }
    }
  }

  private suspend fun eventually(what: String, condition: () -> Boolean) {
    runCatching { withTimeout(5_000) { while (!condition()) delay(5) } }
        .onFailure { fail("$what; arrived: $names") }
  }

  private fun context(i: Int) = arrived[i]["context"]!!.jsonObject

  private fun session(i: Int) =
      context(i)["attributes"]!!.jsonObject["session_id"]!!.jsonPrimitive.content

  @Test
  fun `nothing is stored and there are no IDs before enable`() = runBlocking {
    val activity = Robolectric.buildActivity(Activity::class.java).setup()
    val run = App()
    run.track("A")
    run.device.reset()
    network = false
    run.flush()
    network = true
    activity.stop()
    eventually("the event is sent from memory") { names == listOf("A") }
    assertNull(run.device.anonymousId)
    assertNull(run.device.sessionId)
    assertFalse("context" in arrived[0] && context(0).isNotEmpty())
    assertTrue(preferences.all.isEmpty())
    assertFalse(directory.exists())
  }

  @Test
  fun `the anonymous ID stays over a restart, until reset`() = runBlocking {
    val first = App()
    first.device.enable()
    val id = assertNotNull(first.device.anonymousId)
    val second = App()
    second.device.enable()
    assertEquals(id, second.device.anonymousId)
    second.device.reset()
    second.track("A")
    second.flush()
    assertNotEquals(id, second.device.anonymousId)
    assertEquals(
        second.device.anonymousId,
        context(0)["anonymous_id"]!!.jsonPrimitive.content,
    )
  }

  @Test
  fun `the app's own IDs win`() = runBlocking {
    val run = App()
    run.device.enable()
    run.client.setContext(
        AnalyticsContext(anonymousId = "mine", attributes = mapOf("session_id" to "s")),
    )
    run.track("A")
    run.flush()
    assertEquals("mine", context(0)["anonymous_id"]!!.jsonPrimitive.content)
    assertEquals("s", session(0))
  }

  @Test
  fun `events made without a network arrive once after a restart, with their time`() = runBlocking {
    network = false
    val first = App()
    first.device.enable()
    first.track("A")
    first.flush()
    val before = java.time.Instant.now()
    eventually("the event is in the file") { directory.listFiles()?.size == 1 }
    delay(20)

    network = true
    val second = App()
    second.track("B")
    assertTrue(names.isEmpty())
    second.device.enable()
    eventually("the event arrives") { names == listOf("A") }
    val time = java.time.Instant.parse(arrived[0]["timestamp"]!!.jsonPrimitive.content)
    assertTrue(time <= before)
    eventually("the file is gone") { directory.listFiles()!!.isEmpty() }
    second.flush()
    assertEquals(listOf("A", "B"), names)
  }

  @Test
  fun `the queue is sent when the app goes to the background, but not when the phone turns`() =
      runBlocking {
        val run = App()
        run.device.enable()
        val activity = Robolectric.buildActivity(Activity::class.java).setup()
        run.track("A")
        activity.recreate()
        delay(200)
        assertTrue(names.isEmpty())
        activity.pause().stop()
        eventually("the event arrives") { names == listOf("A") }
      }

  @Test
  fun `the queue is stored in the background when there is no network`() = runBlocking {
    val run = App()
    run.device.enable()
    val activity = Robolectric.buildActivity(Activity::class.java).setup()
    network = false
    run.track("A")
    activity.pause().stop()
    eventually("the event is in the file") { directory.listFiles()?.size == 1 }
    network = true
    activity.restart()
    eventually("it arrives when the app is back") { names == listOf("A") }
  }

  @Test
  fun `the queue is sent when the network is back`() = runBlocking {
    val run = App()
    run.device.enable()
    network = false
    run.track("A")
    run.flush()
    network = true
    val manager = app.getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
    for (callback in shadowOf(manager).networkCallbacks) callback.onAvailable(manager.activeNetwork)
    eventually("the event arrives") { names == listOf("A") }
  }

  @Test
  fun `disable deletes everything, and events that wait`() = runBlocking {
    val run = App()
    run.device.enable()
    network = false
    run.track("A")
    run.flush()
    run.track("B")
    eventually("the event is in the file") { directory.listFiles()?.size == 1 }
    run.device.disable()
    assertTrue(directory.listFiles()!!.isEmpty())
    assertTrue(preferences.all.isEmpty())
    assertNull(run.device.anonymousId)
    delay(200) // The events in memory go right after.
    network = true
    run.track("C")
    run.flush()
    assertEquals(listOf("C"), names)
    assertTrue(preferences.all.isEmpty())
  }

  @Test
  fun `disable deletes what an earlier run stored`() = runBlocking {
    network = false
    val first = App()
    first.device.enable()
    first.track("A")
    first.flush()
    eventually("the event is in the file") { directory.listFiles()?.size == 1 }
    AndroidDevice(app).disable()
    assertTrue(directory.listFiles()!!.isEmpty())
    assertTrue(preferences.all.isEmpty())
  }

  @Test
  fun `storage that can't be written never breaks the app`() = runBlocking {
    directory.writeText("a file where the directory should be")
    network = false
    val run = App()
    run.device.enable()
    run.track("A")
    run.flush()
    network = true
    run.flush()
    assertEquals(listOf("A"), names)
    run.device.disable()
  }
}
