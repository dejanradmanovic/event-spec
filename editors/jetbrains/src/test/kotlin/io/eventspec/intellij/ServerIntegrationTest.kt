package io.eventspec.intellij

import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.vfs.LocalFileSystem
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.testFramework.HeavyPlatformTestCase
import com.redhat.devtools.lsp4ij.LanguageServerManager
import java.io.File
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.future.await
import kotlinx.coroutines.runBlocking
import org.junit.Assume

/**
 * Runs the plugin against the real language server: `EVENT_SPEC`, the path of an event-spec
 * executable, or `event-spec` on PATH. Skipped when there is neither.
 */
class ServerIntegrationTest : HeavyPlatformTestCase() {
  private lateinit var root: VirtualFile

  override fun runInDispatchThread() = false

  override fun setUp() {
    super.setUp()
    val server = System.getenv("EVENT_SPEC")?.takeIf { it.isNotBlank() }
    EventSpecSettings.instance.serverPath = server.orEmpty()
    Assume.assumeTrue("no event-spec to run: set EVENT_SPEC", findServer() != null)
    val dir = File(project.basePath!!)
    File("src/test/testData/workspace").copyRecursively(dir, overwrite = true)
    root = LocalFileSystem.getInstance().refreshAndFindFileByIoFile(dir)!!
    root.refresh(false, true)
  }

  override fun tearDown() {
    try {
      LanguageServerManager.getInstance(project)
          .stop(SERVER_ID, LanguageServerManager.StopOptions().setWillDisable(false))
      EventSpecSettings.instance.serverPath = ""
    } finally {
      super.tearDown()
    }
  }

  private val service
    get() = EventSpecProject.getInstance(project)

  private fun file(path: String) = root.findFileByRelativePath(path)!!

  fun testListsTheWorkspace() = runBlocking {
    assertEquals(root, service.rootNow())
    val catalog = service.refreshCatalog()
    assertEquals("local", catalog.registry?.mode)
    assertEquals(listOf("shop/order_placed"), catalog.events.orEmpty().map { it.id })
    assertEquals(listOf("web"), catalog.sources.orEmpty().map { it.name })
    assertEquals(listOf("amplitude"), catalog.destinations.orEmpty().map { it.provider })
    // The URIs the server gives are the IDE's files.
    assertEquals(file("sources/web.yaml"), fileAt(catalog.sources!!.single().uri))

    val nodes = eventNodes(catalog).single().children.single()
    assertEquals("order_placed", nodes.label)
  }

  fun testScaffoldsAndTellsTheCatalogChanged() = runBlocking {
    service.refreshCatalog()
    val changed = CountDownLatch(1)
    project.messageBus
        .connect(testRootDisposable)
        .subscribe(CatalogListener.TOPIC, CatalogListener { changed.countDown() })
    val made =
        service.scaffold(ServerCommand.NEW_SOURCE, mapOf("name" to "ios", "language" to "swift"))
    assertEquals("ios.yaml", made.name)
    assertTrue(changed.await(10, TimeUnit.SECONDS))
    assertTrue(service.refreshCatalog().sources.orEmpty().any { it.name == "ios" })

    val choices = service.choices()
    assertTrue("amplitude" in choices.providers.orEmpty())
    assertTrue(service.hasCapability("form"))
  }

  fun testEditsAFileInAForm() = runBlocking {
    val amp = file("destinations/amp.yaml")
    val (server, _) = service.server()
    val form = server.form(UriParams(fileUri(amp))).await()
    assertEquals("destination", form.kind)
    val provider = form.fields.orEmpty().single { it.key == "provider" }
    assertEquals("amplitude", provider.value)
    val config = form.fields.orEmpty().single { it.key == "config" }
    assertTrue(config.fields.orEmpty().single { it.key == "api_key" }.secret)

    // The renderer makes a control for every field.
    ApplicationManager.getApplication().invokeAndWait {
      val panel = FormRenderer({}, {}, {}).render(form)
      val keys =
          com.intellij.util.ui.UIUtil.uiTraverser(panel)
              .filter(javax.swing.JComponent::class.java)
              .mapNotNull { it.getClientProperty(FormRenderer.KEY) as? String }
              .toSet()
      assertTrue(keys.toString(), FormRenderer.keyOf(listOf("provider")) in keys)
      assertTrue(keys.toString(), FormRenderer.keyOf(listOf("config", "api_key")) in keys)
    }

    val edit =
        server
            .formEdit(
                FormEditParams(
                    fileUri(amp),
                    listOf(FormChange(listOf("config", "batch_size"), 100)),
                ),
            )
            .await()
    ApplicationManager.getApplication().invokeAndWait {
      val document = FileDocumentManager.getInstance().getDocument(amp)!!
      assertTrue(applyEdit(project, amp, document, edit))
      val text = document.text
      assertTrue(text, text.contains("batch_size: 100"))
      // Only the value changed: the comments stay.
      assertTrue(text, text.contains("# Amplitude, for production."))
      assertTrue(text, text.contains("# set in CI"))
    }
  }
}
