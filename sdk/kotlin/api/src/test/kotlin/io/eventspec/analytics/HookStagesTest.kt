package io.eventspec.analytics

import java.util.Collections
import kotlin.coroutines.AbstractCoroutineContextElement
import kotlin.coroutines.CoroutineContext
import kotlin.coroutines.coroutineContext
import kotlin.test.*
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withContext

// The optional withCall, withProvider and complete stages, which tracing hooks use to run a call
// in their own coroutine context.
class HookStagesTest {
  @BeforeTest
  fun setUp() {
    setGlobalContext(AnalyticsContext())
    setGlobalProvider()
  }

  // A coroutine context element naming the scopes a call runs in.
  private class Scope(val names: List<String>) : AbstractCoroutineContextElement(Key) {
    companion object Key : CoroutineContext.Key<Scope>
  }

  private suspend fun scopes(): List<String> = coroutineContext[Scope]?.names ?: emptyList()

  // Adds its name to the Scope of the call and of each provider, and logs every stage.
  private class Scoped(private val name: String, private val log: MutableList<String>) :
      UnimplementedHook() {
    override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
      log += "$name before ${scopesOf()}"
      return null
    }

    override suspend fun <T> withCall(hc: HookContext, block: suspend () -> T): T =
        withContext(Scope(scopesOf() + name)) { block() }

    override suspend fun <T> withProvider(hc: HookContext, block: suspend () -> T): T =
        withContext(Scope(scopesOf() + "$name/${hc.provider}")) { block() }

    override suspend fun after(hc: HookContext, result: HookResult, hints: HookHints) {
      log += "$name after ${hc.provider} ${scopesOf()}"
    }

    override fun error(hc: HookContext, err: Throwable, hints: HookHints) {
      log += "$name error ${hc.provider}"
    }

    override fun complete(hc: HookContext, error: Throwable?) {
      log += "$name complete ${error?.message}"
    }

    private suspend fun scopesOf(): List<String> = coroutineContext[Scope]?.names ?: emptyList()
  }

  private class Cancel : UnimplementedHook() {
    override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? =
        throw IllegalStateException("cancelled")
  }

  // Records the scopes each call runs in.
  private inner class ScopeProvider(name: String) : CaptureProvider(name) {
    val seen = mutableListOf<List<String>>()

    override suspend fun track(msg: TrackMessage) {
      seen += scopes()
    }
  }

  @Test
  fun `the rest of the call runs inside each hook's withCall, providers inside withProvider`() =
      runTest {
        val log = Collections.synchronizedList(mutableListOf<String>())
        val p = ScopeProvider("p")
        val client =
            Client(
                ClientOptions(
                    providers = listOf(p),
                    hooks = listOf(Scoped("a", log), Scoped("b", log)),
                ),
            )
        client.track(Event("Clicked"))

        assertEquals(listOf(listOf("a", "b", "a/p", "b/p")), p.seen)
        assertEquals(
            listOf(
                "a before []",
                "b before [a]",
                "b after p [a, b, a/p, b/p]",
                "a after p [a, b, a/p, b/p]",
                "b complete null",
                "a complete null",
            ),
            log,
        )
      }

  @Test
  fun `each provider runs in its own withProvider`() = runTest {
    val log = Collections.synchronizedList(mutableListOf<String>())
    val one = ScopeProvider("one")
    val two = ScopeProvider("two")
    val client =
        Client(ClientOptions(providers = listOf(one, two), hooks = listOf(Scoped("a", log))))
    client.track(Event("Clicked"))
    assertEquals(listOf(listOf("a", "a/one")), one.seen)
    assertEquals(listOf(listOf("a", "a/two")), two.seen)
  }

  @Test
  fun `complete runs after a provider failure`() = runTest {
    val log = Collections.synchronizedList(mutableListOf<String>())
    val client =
        Client(
            ClientOptions(providers = listOf(FailingProvider()), hooks = listOf(Scoped("a", log))),
        )
    client.track(Event("Clicked"))
    assertEquals(listOf("a before []", "a error failing", "a complete null"), log)
  }

  @Test
  fun `a cancelled call completes the hooks that ran, with the error`() = runTest {
    val log = Collections.synchronizedList(mutableListOf<String>())
    val p = CaptureProvider()
    val client =
        Client(
            ClientOptions(
                providers = listOf(p),
                hooks = listOf(Scoped("a", log), Cancel(), Scoped("b", log)),
            ),
        )
    assertFailsWith<IllegalStateException> { client.track(Event("Clicked")) }
    assertEquals(listOf("a before []", "a complete cancelled"), log)
    assertTrue(p.tracked.isEmpty())
  }

  @Test
  fun `complete runs with no providers, and a throwing complete stops no other`() = runTest {
    val log = Collections.synchronizedList(mutableListOf<String>())
    val throwing =
        object : UnimplementedHook() {
          override fun complete(hc: HookContext, error: Throwable?) {
            throw IllegalStateException("complete failed")
          }
        }
    val client = Client(ClientOptions(hooks = listOf(Scoped("a", log), throwing)))
    client.identify("user-1")
    assertEquals(listOf("a before []", "a complete null"), log)
  }
}
