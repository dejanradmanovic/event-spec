package io.eventspec.analytics.android

import android.app.Activity
import android.app.Application
import android.content.Context
import android.content.SharedPreferences
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.os.Bundle
import io.eventspec.analytics.EventStore
import io.eventspec.analytics.Hook
import io.eventspec.analytics.StoredEventSender
import java.io.File
import java.net.URLEncoder
import java.util.concurrent.ConcurrentHashMap
import kotlinx.coroutines.CoroutineExceptionHandler
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch

/**
 * Gives events in an Android app an anonymous ID and a session ID, and keeps the events that can't
 * be sent.
 *
 * Nothing is stored, and no ID is made, before [enable]. In the EU, storing an ID on someone's
 * device usually needs their consent.
 *
 * Make one when the app starts, in `Application.onCreate`:
 * ```
 * val device = AndroidDevice(this)
 * val provider = EventSpecProvider(EventSpecConfig(baseUrl, apiKey, source, eventStore = device.eventStore()))
 * val client = Client(ClientOptions(providers = listOf(provider), hooks = listOf(device.hook)))
 *
 * device.enable() // when the person agrees, and on each later start while they do
 * ```
 *
 * To send events as soon as the network is back, the app needs the permission
 * `ACCESS_NETWORK_STATE`. Without it they are tried again after a while.
 *
 * @param sessionTimeoutMs how long without an event until the next one starts a new session
 * @param maxStoredEvents how many unsent events are kept at most; the oldest are dropped
 * @param maxStoredAgeMs how long an unsent event is kept
 */
class AndroidDevice(
    context: Context,
    sessionTimeoutMs: Long = 30 * 60_000L,
    private val maxStoredEvents: Int = 1000,
    private val maxStoredAgeMs: Long = 7 * 24 * 60 * 60_000L,
) {
  private val context = context.applicationContext ?: context
  private val identity =
      Identity(Preferences(this.context), sessionTimeoutMs, System::currentTimeMillis)
  private val stores = ConcurrentHashMap<String, FileEventStore>()
  // Whatever goes wrong here isn't worth ending the app for.
  private val scope =
      CoroutineScope(
          SupervisorJob() + Dispatchers.Default + CoroutineExceptionHandler { _, _ -> },
      )

  /**
   * Adds the IDs to the context of every event, as `anonymousId` and as the attribute `session_id`.
   * One that the app sets itself is kept. Put it before other hooks, such as the validation hook,
   * for them to see the IDs.
   */
  val hook: Hook = identity

  /** The anonymous ID, which is made on first use, or null if storing isn't enabled. */
  val anonymousId: String?
    get() = identity.anonymousId()

  /** The current session's ID, or null if there is none or storing isn't enabled. */
  val sessionId: String?
    get() = identity.sessionId()

  init {
    (this.context as? Application)?.registerActivityLifecycleCallbacks(
        Visibility(onHidden = ::leave, onShown = ::resume),
    )
    watchNetwork()
  }

  /**
   * Keeps the events that a provider can't send. Pass it to the `EventSpecConfig`. If you have more
   * than one provider, give each a store with a name of its own.
   *
   * Before [enable], events are only kept in memory.
   */
  fun eventStore(name: String = "default"): EventStore =
      stores.getOrPut(name) {
        FileEventStore(file(name), maxStoredEvents, maxStoredAgeMs, System::currentTimeMillis) {
          scope.launch { start(listOf(it)) }
        }
      }

  /**
   * Allows storing. Events get their IDs from now on, and the ones left from an earlier run are
   * sent. Call it on each start of the app, as it isn't remembered.
   */
  fun enable() {
    if (identity.enable()) scope.launch { start(senders()) }
  }

  /**
   * Deletes everything that is stored, and stops storing. Events that wait to be sent are deleted
   * as well: to send them, call the client's `flush()` first.
   */
  fun disable() {
    val was = identity.disable()
    for (store in stores.values) store.forbid()
    // Also of stores that this run of the app doesn't use.
    directory()?.listFiles()?.forEach { it.delete() }
    // An app can call this on each start of someone who said no, so events that wait without ever
    // having had an ID are kept.
    if (was) scope.launch { for (sender in senders()) sender.discard() }
  }

  /**
   * Forgets the anonymous ID and the session, so that the next event gets new ones. Call it when
   * someone signs out. Events that wait to be sent keep the IDs they have.
   */
  fun reset() = identity.reset()

  private fun senders(): List<StoredEventSender> = stores.values.flatMap { it.senders }

  private suspend fun start(senders: List<StoredEventSender>) {
    if (!identity.isEnabled()) return
    for (store in stores.values) store.allow(identity::isEnabled)
    for (sender in senders) sender.resume()
  }

  private fun resume() {
    scope.launch { for (sender in senders()) launch { sender.resume() } }
  }

  // leave stores what waits before it tries to send it: Android can end the app at any moment.
  private fun leave() {
    scope.launch {
      for (sender in senders()) launch {
        sender.save()
        sender.resume()
      }
    }
  }

  // Not in a backup: another phone would send the same events again.
  private fun directory(): File? = runCatching {
    File(context.noBackupFilesDir, "event-spec")
  }
      .getOrNull()

  // An app can have more than one process. Each has a file of its own.
  private fun file(name: String): File {
    val process = runCatching {
      File("/proc/self/cmdline").readText().substringBefore('\u0000')
    }
        .getOrDefault("")
    val owner = if (process == context.packageName) "" else process
    return File(directory(), URLEncoder.encode("$name@$owner", "UTF-8") + ".json")
  }

  private fun watchNetwork() {
    try {
      val manager = context.getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
      val internet =
          NetworkRequest.Builder().addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
      manager.registerNetworkCallback(
          internet.build(),
          object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) = resume()
          },
      )
    } catch (_: Exception) {
      // The app doesn't have the permission.
    }
  }
}

private class Preferences(private val context: Context) : Values {
  private val preferences: SharedPreferences by lazy {
    context.getSharedPreferences("event-spec", Context.MODE_PRIVATE)
  }

  override fun get(key: String): String? = preferences.getString(key, null)

  override fun set(key: String, value: String?) {
    preferences.edit().putString(key, value).apply() // A null removes it.
  }
}

// Visibility tells when the last of the app's activities is hidden, and when the first is shown.
private class Visibility(private val onHidden: () -> Unit, private val onShown: () -> Unit) :
    Application.ActivityLifecycleCallbacks {
  private var shown = 0
  private var turning = false

  override fun onActivityStarted(activity: Activity) {
    if (shown++ == 0 && !turning) onShown()
    turning = false
  }

  override fun onActivityStopped(activity: Activity) {
    // It isn't 0 already, unless the activity was there before this was.
    if (shown > 0) shown--
    if (shown > 0) return
    // The phone was turned, for example: the activity comes back right away.
    turning = activity.isChangingConfigurations
    if (!turning) onHidden()
  }

  override fun onActivityCreated(activity: Activity, state: Bundle?) {}

  override fun onActivityResumed(activity: Activity) {}

  override fun onActivityPaused(activity: Activity) {}

  override fun onActivitySaveInstanceState(activity: Activity, state: Bundle?) {}

  override fun onActivityDestroyed(activity: Activity) {}
}
