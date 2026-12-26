// The project's Event Spec state: where its workspace is, the running language server, and the
// catalog, which it reloads when the server says it may have changed.
package io.eventspec.intellij

import com.google.gson.Gson
import com.google.gson.JsonElement
import com.intellij.ide.BrowserUtil
import com.intellij.notification.NotificationAction
import com.intellij.notification.NotificationGroupManager
import com.intellij.notification.NotificationType
import com.intellij.openapi.Disposable
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.components.Service
import com.intellij.openapi.components.service
import com.intellij.openapi.options.ShowSettingsUtil
import com.intellij.openapi.project.DumbService
import com.intellij.openapi.project.Project
import com.intellij.openapi.project.guessProjectDir
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.openapi.vfs.VirtualFileManager
import com.intellij.openapi.vfs.newvfs.BulkFileListener
import com.intellij.openapi.vfs.newvfs.events.VFileCreateEvent
import com.intellij.openapi.vfs.newvfs.events.VFileDeleteEvent
import com.intellij.openapi.vfs.newvfs.events.VFileEvent
import com.intellij.openapi.vfs.newvfs.events.VFileMoveEvent
import com.intellij.openapi.vfs.newvfs.events.VFilePropertyChangeEvent
import com.intellij.psi.search.FilenameIndex
import com.intellij.psi.search.GlobalSearchScope
import com.intellij.util.messages.Topic
import com.redhat.devtools.lsp4ij.LSPIJUtils
import com.redhat.devtools.lsp4ij.LanguageServerManager
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.async
import kotlinx.coroutines.future.await
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeout
import org.eclipse.lsp4j.DidChangeWatchedFilesParams
import org.eclipse.lsp4j.ExecuteCommandParams
import org.eclipse.lsp4j.FileChangeType
import org.eclipse.lsp4j.FileEvent

/** Told when the catalog may have changed: reload it. */
fun interface CatalogListener {
  fun catalogChanged()

  companion object {
    @Topic.ProjectLevel val TOPIC = Topic.create("Event Spec catalog", CatalogListener::class.java)
  }
}

/** Why there is no server: the user has to install event-spec, or point the setting at it. */
class ServerUnavailable(message: String) : Exception(message)

/** The file's URI as the server knows it. */
fun fileUri(file: VirtualFile): String = LSPIJUtils.toUriAsString(file)

@Service(Service.Level.PROJECT)
class EventSpecProject(private val project: Project, val scope: CoroutineScope) : Disposable {
  @Volatile private var root: VirtualFile? = null
  // Whether a search found no event-spec.yaml: a file event that makes one clears it.
  @Volatile private var searched = false
  private var loading: Deferred<Catalog>? = null
  @Volatile
  var catalog: Catalog? = null
    private set

  private var choices: Choices? = null
  private val gson = Gson()

  init {
    project.messageBus
        .connect(this)
        .subscribe(
            VirtualFileManager.VFS_CHANGES,
            object : BulkFileListener {
              override fun after(events: List<VFileEvent>) = filesChanged(events)
            },
        )
  }

  /**
   * The folder with the event-spec.yaml: the project's folder, or one below it, as in a monorepo.
   * Null when the project has none.
   */
  fun rootNow(): VirtualFile? {
    root
        ?.takeIf { it.isValid && it.findChild(WORKSPACE_FILE) != null }
        ?.let {
          return it
        }
    val found = findRoot()
    root = found
    // While the IDE indexes, a workspace below the project's folder can't be found yet.
    searched = found == null && !DumbService.isDumb(project)
    return found
  }

  private fun findRoot(): VirtualFile? {
    val base = project.guessProjectDir() ?: return null
    if (base.findChild(WORKSPACE_FILE) != null) return base
    // The index search below the project's folder runs once, until an event-spec.yaml is made.
    if (searched || DumbService.isDumb(project)) return null
    return ApplicationManager.getApplication().runReadAction<VirtualFile?> {
      FilenameIndex.getVirtualFilesByName(WORKSPACE_FILE, GlobalSearchScope.projectScope(project))
          .filter { it.parent != null }
          .minByOrNull { it.path.count { c -> c == '/' } }
          ?.parent
    }
  }

  /** The running server, started if it isn't. */
  suspend fun server(): Pair<EventSpecLanguageServer, Map<String, Boolean>> {
    if (rootNow() == null) {
      throw ServerUnavailable(
          "This project has no $WORKSPACE_FILE: make one with New ▸ Event Spec ▸ Workspace.",
      )
    }
    if (findServer() == null) {
      notifyMissing()
      throw ServerUnavailable(
          "Event Spec couldn't find its language server, “${serverCommand()} lsp”. " +
              "Install event-spec, or set its path in Settings ▸ Tools ▸ Event Spec.",
      )
    }
    val manager = LanguageServerManager.getInstance(project)
    val item =
        withTimeout(TimeUnit.SECONDS.toMillis(30)) {
          manager.getLanguageServer(SERVER_ID).await()
              ?: run {
                // Stopped, as from LSP4IJ's own Language Servers view: start it again.
                manager.start(SERVER_ID, startOptions())
                manager.getLanguageServer(SERVER_ID).await()
              }
        }
            ?: throw ServerUnavailable(
                "The Event Spec language server isn't running: restart it from Tools ▸ Event Spec.",
            )
    val server =
        item.initializedServer.await() as? EventSpecLanguageServer
            ?: throw ServerUnavailable("The Event Spec language server isn't running.")
    return server to capabilities(item.serverCapabilities?.experimental)
  }

  /** The server's experimental eventSpec capabilities: catalog, form, choices, versionStatus. */
  private fun capabilities(experimental: Any?): Map<String, Boolean> {
    val tree = (experimental as? JsonElement) ?: gson.toJsonTree(experimental ?: return emptyMap())
    val eventSpec =
        tree.takeIf { it.isJsonObject }?.asJsonObject?.get("eventSpec") ?: return emptyMap()
    if (!eventSpec.isJsonObject) return emptyMap()
    return eventSpec.asJsonObject.entrySet().associate { (k, v) ->
      k to (v.isJsonPrimitive && v.asJsonPrimitive.isBoolean && v.asBoolean)
    }
  }

  /** Reloads the catalog. Callers at once share one request. */
  suspend fun refreshCatalog(): Catalog {
    val load =
        synchronized(this) {
          loading?.takeIf { it.isActive } ?: scope.async { fetchCatalog() }.also { loading = it }
        }
    return load.await()
  }

  private suspend fun fetchCatalog(): Catalog {
    val (server, caps) = server()
    if (caps["catalog"] != true) {
      throw ServerUnavailable(
          "This event-spec doesn't list the workspace: update it to the plugin's version or later.",
      )
    }
    val c = server.catalog().await()
    catalog = c
    return c
  }

  suspend fun choices(): Choices {
    choices?.let {
      return it
    }
    val (server, _) = server()
    return server.choices().await().also { choices = it }
  }

  /** Runs one of the server's commands; its result as JSON. */
  suspend fun execute(command: String, vararg args: Any?): JsonElement? {
    val (server, _) = server()
    val result =
        server.workspaceService.executeCommand(ExecuteCommandParams(command, args.toList())).await()
    return when (result) {
      null -> null
      is JsonElement -> result
      else -> gson.toJsonTree(result)
    }
  }

  /** Runs a scaffolding command; the file it wrote. */
  suspend fun scaffold(command: String, args: Map<String, String>): VirtualFile {
    val result = gson.fromJson(execute(command, args), ScaffoldResult::class.java)
    val file =
        LSPIJUtils.findResourceFor(result.uri)
            ?: VirtualFileManager.getInstance()
                .refreshAndFindFileByNioPath(java.nio.file.Path.of(result.path))
            ?: throw IllegalStateException("Couldn't find ${result.path}.")
    catalogChanged()
    return file
  }

  suspend fun hasCapability(name: String): Boolean = server().second[name] == true

  private fun startOptions() =
      LanguageServerManager.StartOptions().setForceStart(true).setWillEnable(true)

  fun catalogChanged() {
    if (!project.isDisposed)
        project.messageBus.syncPublisher(CatalogListener.TOPIC).catalogChanged()
  }

  fun restart() {
    root = null
    searched = false
    choices = null
    val manager = LanguageServerManager.getInstance(project)
    // Stopped this way, as a user can, LSP4IJ would also disable the server: keep it enabled.
    manager.stop(SERVER_ID, LanguageServerManager.StopOptions().setWillDisable(false))
    if (rootNow() != null) manager.start(SERVER_ID, startOptions())
    catalogChanged()
  }

  /**
   * Tells the server about YAML files created, changed or deleted outside the editor, which it
   * answers with catalogChanged, and notices an event-spec.yaml made or removed.
   */
  private fun filesChanged(events: List<VFileEvent>) {
    val base = root ?: project.guessProjectDir() ?: return
    val changes = mutableListOf<FileEvent>()
    var workspace = false
    for (e in events) {
      val path = e.path
      if (!path.endsWith(".yaml") && !path.endsWith(".yml")) continue
      if (!path.startsWith(base.path)) continue
      if (path.substringAfterLast('/') == WORKSPACE_FILE && e !is VFilePropertyChangeEvent)
          workspace = true
      val type =
          when (e) {
            is VFileCreateEvent -> FileChangeType.Created
            is VFileDeleteEvent -> FileChangeType.Deleted
            is VFileMoveEvent,
            is VFilePropertyChangeEvent -> FileChangeType.Created
            else -> FileChangeType.Changed
          }
      changes += FileEvent(LSPIJUtils.toUri(java.io.File(path)).toString(), type)
    }
    if (workspace) {
      // At once, so the next look for the workspace finds it.
      root = null
      searched = false
      scope.launch { restart() }
      return
    }
    if (changes.isEmpty()) return
    val started = LanguageServerManager.getInstance(project).getStartedLanguageServers(SERVER_ID)
    for (item in started) item.server.workspaceService.didChangeWatchedFiles(
        DidChangeWatchedFilesParams(changes),
    )
  }

  private var warned = false

  private fun notifyMissing() {
    if (warned) return
    warned = true
    NotificationGroupManager.getInstance()
        .getNotificationGroup("Event Spec")
        .createNotification(
            "Event Spec couldn't find its language server",
            "Install event-spec, or set the path to it, then restart the language server.",
            NotificationType.WARNING,
        )
        .addAction(NotificationAction.createSimple("Install") { BrowserUtil.browse(INSTALL_URL) })
        .addAction(
            NotificationAction.createSimple("Settings") {
              ShowSettingsUtil.getInstance()
                  .showSettingsDialog(project, EventSpecConfigurable::class.java)
            },
        )
        .notify(project)
  }

  override fun dispose() {}

  companion object {
    const val INSTALL_URL = "https://event-spec.io/docs/getting-started/installation"

    fun getInstance(project: Project): EventSpecProject = project.service()
  }
}
