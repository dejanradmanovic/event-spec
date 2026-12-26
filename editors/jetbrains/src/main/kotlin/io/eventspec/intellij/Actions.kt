// The plugin's actions: in the tool window, the Tools menu, New ▸ Event Spec, the editor's and
// the Project view's context menus, and Search Everywhere. Each runs one of the server's
// commands.
package io.eventspec.intellij

import com.intellij.notification.NotificationGroupManager
import com.intellij.notification.NotificationType
import com.intellij.openapi.actionSystem.ActionPlaces
import com.intellij.openapi.actionSystem.ActionUpdateThread
import com.intellij.openapi.actionSystem.AnAction
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.actionSystem.CommonDataKeys
import com.intellij.openapi.application.EDT
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.fileEditor.OpenFileDescriptor
import com.intellij.openapi.options.ShowSettingsUtil
import com.intellij.openapi.project.DumbAware
import com.intellij.openapi.project.Project
import com.intellij.openapi.project.guessProjectDir
import com.intellij.openapi.ui.Messages
import com.intellij.openapi.ui.popup.JBPopupFactory
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.openapi.wm.ToolWindowManager
import kotlin.coroutines.cancellation.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import org.eclipse.lsp4j.jsonrpc.ResponseErrorException

/** Runs block, showing why it failed. */
suspend fun runReporting(project: Project, block: suspend () -> Unit) {
  try {
    block()
  } catch (e: CancellationException) {
    throw e
  } catch (e: Throwable) {
    var cause: Throwable = e
    while (
        (cause is java.util.concurrent.CompletionException ||
            cause is java.util.concurrent.ExecutionException) && cause.cause != null
    ) {
      cause = cause.cause!!
    }
    val message =
        (cause as? ResponseErrorException)?.responseError?.message
            ?: cause.message
            ?: cause.toString()
    NotificationGroupManager.getInstance()
        .getNotificationGroup("Event Spec")
        .createNotification(message, NotificationType.ERROR)
        .notify(project)
  }
}

/** Runs block in the project's scope, showing why it failed. */
fun launchReporting(project: Project, block: suspend () -> Unit) {
  EventSpecProject.getInstance(project).scope.launch { runReporting(project, block) }
}

/** Shows a dialog on the EDT; null when cancelled. */
private suspend fun <D : com.intellij.openapi.ui.DialogWrapper> ask(make: () -> D): D? =
    withContext(Dispatchers.EDT) { make().takeIf { it.showAndGet() } }

private suspend fun confirm(
    project: Project,
    title: String,
    message: String,
    action: String,
): Boolean =
    withContext(Dispatchers.EDT) {
      Messages.showOkCancelDialog(
          project,
          message,
          title,
          action,
          Messages.getCancelButton(),
          Messages.getWarningIcon(),
      ) == Messages.OK
    }

private suspend fun saveAll() =
    withContext(Dispatchers.EDT) { FileDocumentManager.getInstance().saveAllDocuments() }

private suspend fun openFile(project: Project, file: VirtualFile, form: Boolean = false) =
    withContext(Dispatchers.EDT) {
      OpenFileDescriptor(project, file).navigate(true)
      if (form) selectForm(project, file)
    }

/** The event spec version file the action is on: a version in the tool window, or the file. */
private fun AnActionEvent.versionFile(): String? {
  node()?.let { n ->
    return n.uri?.takeIf { n.has("version") }
  }
  val file = getData(CommonDataKeys.VIRTUAL_FILE) ?: return null
  val project = project ?: return null
  val uri = fileUri(file)
  val catalog = EventSpecProject.getInstance(project).catalog ?: return null
  return uri.takeIf {
    catalog.events.orEmpty().any { ev -> ev.versions.orEmpty().any { it.uri == uri } }
  }
}

fun AnActionEvent.node(): CatalogNode? = getData(CATALOG_NODE)

/** An action for a project with an Event Spec workspace. */
abstract class EventSpecAction : AnAction(), DumbAware {
  override fun getActionUpdateThread() = ActionUpdateThread.BGT

  override fun update(e: AnActionEvent) {
    val project = e.project
    e.presentation.isEnabledAndVisible =
        project != null && EventSpecProject.getInstance(project).rootNow() != null && isFor(e)
  }

  open fun isFor(e: AnActionEvent): Boolean = true

  override fun actionPerformed(e: AnActionEvent) {
    val project = e.project ?: return
    launchReporting(project) { perform(project, e) }
  }

  abstract suspend fun perform(project: Project, e: AnActionEvent)

  fun service(project: Project) = EventSpecProject.getInstance(project)
}

/**
 * In New ▸ Event Spec, "Event…"; elsewhere, such as a toolbar or Search Everywhere, "New Event…".
 */
private fun AnActionEvent.newText(what: String) {
  val inNewMenu =
      isFromContextMenu ||
          place == ActionPlaces.MAIN_MENU ||
          place.contains("NewGroup", ignoreCase = true)
  presentation.text = if (inNewMenu) "$what…" else "New $what…"
}

/** On a source, validates what concerns it alone; otherwise the whole workspace. */
class ValidateAction : EventSpecAction() {
  override fun isFor(e: AnActionEvent) =
      e.place != ActionPlaces.TOOLWINDOW_POPUP || e.node()?.has("source") == true

  override fun update(e: AnActionEvent) {
    super.update(e)
    val source = e.node()?.takeIf { it.has("source") }
    e.presentation.text = if (source != null) "Validate ${source.label}" else "Validate Workspace"
  }

  override suspend fun perform(project: Project, e: AnActionEvent) {
    val source = e.node()?.takeIf { it.has("source") }
    if (source != null) service(project).execute(ServerCommand.VALIDATE, source.label)
    else service(project).execute(ServerCommand.VALIDATE)
  }
}

class GenerateAction : EventSpecAction() {
  override fun isFor(e: AnActionEvent) =
      e.place != ActionPlaces.TOOLWINDOW_POPUP || e.node()?.has("source") == true

  override fun update(e: AnActionEvent) {
    super.update(e)
    val source = e.node()?.takeIf { it.has("source") }
    e.presentation.text =
        if (source != null) "Generate Code for ${source.label}" else "Generate Code"
  }

  override suspend fun perform(project: Project, e: AnActionEvent) {
    saveAll()
    val service = service(project)
    val source = e.node()?.takeIf { it.has("source") }
    if (source != null) {
      service.execute(ServerCommand.GENERATE, source.label)
      return
    }
    val sources = (service.catalog ?: service.refreshCatalog()).sources.orEmpty().map { it.name }
    if (sources.size <= 1) {
      service.execute(ServerCommand.GENERATE)
      return
    }
    val picked = pickMany(project, "Generate Code for Which Sources?", sources) ?: return
    if (picked.isEmpty()) return
    val names = if (picked.size == sources.size) emptyList() else picked
    service.execute(ServerCommand.GENERATE, *names.toTypedArray())
  }
}

private suspend fun pickMany(project: Project, title: String, items: List<String>): List<String>? =
    withContext(Dispatchers.EDT) {
      suspendCancellableCoroutine { cont ->
        var done = false
        val popup =
            JBPopupFactory.getInstance()
                .createPopupChooserBuilder(items)
                .setTitle(title)
                .setSelectionMode(javax.swing.ListSelectionModel.MULTIPLE_INTERVAL_SELECTION)
                .setAdText("Ctrl+click or Shift+click to choose several")
                .setItemsChosenCallback { chosen ->
                  done = true
                  cont.resumeWith(Result.success(chosen.toList()))
                }
                .addListener(
                    object : com.intellij.openapi.ui.popup.JBPopupListener {
                      override fun onClosed(
                          event: com.intellij.openapi.ui.popup.LightweightWindowEvent,
                      ) {
                        if (!done && cont.isActive) cont.resumeWith(Result.success(null))
                      }
                    },
                )
                .createPopup()
        popup.showCenteredInCurrentWindow(project)
      }
    }

class PullAction : EventSpecAction() {
  override fun isFor(e: AnActionEvent): Boolean {
    val mode = e.project?.let { EventSpecProject.getInstance(it).catalog?.registry?.mode }
    // In the tool window, only with a git registry; the Tools menu offers it whenever.
    return e.place != ActionPlaces.TOOLWINDOW_TOOLBAR_BAR || mode == "git"
  }

  override suspend fun perform(project: Project, e: AnActionEvent) {
    service(project).execute(ServerCommand.PULL)
    service(project).catalogChanged()
  }
}

class PublishAction : EventSpecAction() {
  override fun isFor(e: AnActionEvent): Boolean {
    val mode = e.project?.let { EventSpecProject.getInstance(it).catalog?.registry?.mode }
    return when {
      e.place == ActionPlaces.TOOLWINDOW_POPUP -> e.node()?.has("unpublished") == true
      e.place == ActionPlaces.TOOLWINDOW_TOOLBAR_BAR -> mode == "server"
      // On a file: an event spec version, with a server registry.
      e.isFromContextMenu -> mode == "server" && e.versionFile() != null
      else -> true
    }
  }

  override suspend fun perform(project: Project, e: AnActionEvent) {
    val service = service(project)
    val node = e.node()
    var files: List<String> =
        when {
          node?.has("version") == true -> listOfNotNull(node.uri)
          else ->
              e.getData(CommonDataKeys.VIRTUAL_FILE_ARRAY)
                  ?.filter { !it.isDirectory }
                  ?.map { fileUri(it) }
                  .orEmpty()
        }
    if (files.isEmpty()) {
      val catalog = service.catalog ?: service.refreshCatalog()
      val unpublished =
          catalog.events.orEmpty().flatMap { ev ->
            ev.versions
                .orEmpty()
                .filter { it.published == false && !it.readOnly }
                .map { "${ev.id}@${it.version}" to it.uri }
          }
      if (unpublished.isEmpty()) throw IllegalStateException("Every version is published.")
      val picked =
          pickMany(project, "Publish Which Versions?", unpublished.map { it.first }) ?: return
      files = unpublished.filter { it.first in picked }.map { it.second }
    }
    if (files.isEmpty()) return
    // The server publishes the saved files.
    saveAll()
    service.execute(ServerCommand.PUBLISH, *files.toTypedArray())
    service.catalogChanged()
  }
}

class RefreshAction : EventSpecAction() {
  override suspend fun perform(project: Project, e: AnActionEvent) =
      service(project).catalogChanged()
}

class RestartServerAction : EventSpecAction() {
  override suspend fun perform(project: Project, e: AnActionEvent) = service(project).restart()
}

class OpenSettingsAction : AnAction(), DumbAware {
  override fun getActionUpdateThread() = ActionUpdateThread.BGT

  override fun actionPerformed(e: AnActionEvent) {
    ShowSettingsUtil.getInstance().showSettingsDialog(e.project, EventSpecConfigurable::class.java)
  }
}

/** Opens event-spec.yaml, the workspace's own settings, in the form editor. */
class OpenWorkspaceAction : EventSpecAction() {
  override suspend fun perform(project: Project, e: AnActionEvent) {
    val file = service(project).rootNow()?.findChild(WORKSPACE_FILE) ?: return
    openFile(project, file, form = true)
  }
}

/** Opens a workspace file, or the one the tool window's item is, in the form editor. */
class OpenFormAction : EventSpecAction() {
  override fun isFor(e: AnActionEvent): Boolean {
    val node = e.node()
    if (node != null)
        return node.uri != null &&
            (node.has("file") || node.has("readonly")) &&
            !node.has("location")
    val project = e.project ?: return false
    val file = e.getData(CommonDataKeys.VIRTUAL_FILE) ?: return false
    // Not in the form itself.
    if (e.getData(FORM_EDITOR) != null) return false
    return FormEditorProvider().accept(project, file)
  }

  override suspend fun perform(project: Project, e: AnActionEvent) {
    val uri = e.node()?.uri
    val file = if (uri != null) fileAt(uri) else e.getData(CommonDataKeys.VIRTUAL_FILE)
    if (file == null) {
      // A registry copy is read-only text.
      uri?.let { openUri(project, it) }
      return
    }
    openFile(project, file, form = true)
  }
}

/** Opens the tool window item's file in its Text tab. */
class OpenTextAction : EventSpecAction() {
  override fun isFor(e: AnActionEvent) = e.node()?.let { it.has("file") && it.uri != null } == true

  override suspend fun perform(project: Project, e: AnActionEvent) {
    val file = e.node()?.uri?.let { fileAt(it) } ?: return
    openText(project, file)
  }
}

class NewWorkspaceAction : AnAction(), DumbAware {
  override fun getActionUpdateThread() = ActionUpdateThread.BGT

  override fun update(e: AnActionEvent) {
    val project = e.project
    e.presentation.isEnabledAndVisible =
        project != null && EventSpecProject.getInstance(project).rootNow() == null
    e.newText("Workspace")
  }

  override fun actionPerformed(e: AnActionEvent) {
    val project = e.project ?: return
    launchReporting(project) {
      val service = EventSpecProject.getInstance(project)
      val folder =
          project.guessProjectDir() ?: throw IllegalStateException("The project has no folder.")
      // With no workspace there is no server running: run `event-spec init` itself.
      findServer()
          ?: throw ServerUnavailable(
              "Event Spec couldn't find “${serverCommand()}”. Install event-spec, or set its path in Settings ▸ Tools ▸ Event Spec.",
          )
      val dialog =
          ask { NewWorkspaceDialog(project, folder.name, listOf("local", "git", "server")) }
              ?: return@launchReporting
      val args = dialog.args()
      val command = mutableListOf(findServer()?.path ?: serverCommand(), "init")
      args.getValue("name").takeIf { it.isNotEmpty() }?.let { command += it }
      command += listOf("--registry", args.getValue("registry"))
      args["remote"]?.let { command += listOf("--remote", it) }
      args["url"]?.let { command += listOf("--url", it) }
      runInit(command, folder)
      val file =
          com.intellij.openapi.vfs.VfsUtil.markDirtyAndRefresh(false, true, true, folder).let {
            folder.findChild(WORKSPACE_FILE)
          } ?: throw IllegalStateException("event-spec init didn't write $WORKSPACE_FILE.")
      service.restart()
      openFile(project, file)
      withContext(Dispatchers.EDT) {
        ToolWindowManager.getInstance(project).getToolWindow(TOOL_WINDOW_ID)?.let {
          it.isAvailable = true
          it.show()
        }
      }
    }
  }
}

private suspend fun runInit(command: List<String>, folder: VirtualFile) =
    withContext(Dispatchers.IO) {
      val line =
          com.intellij.execution.configurations
              .GeneralCommandLine(command)
              .withWorkDirectory(folder.path)
              .withParentEnvironmentType(
                  com.intellij.execution.configurations.GeneralCommandLine.ParentEnvironmentType
                      .CONSOLE,
              )
      val output = com.intellij.execution.util.ExecUtil.execAndGetOutput(line)
      if (output.exitCode != 0) {
        throw IllegalStateException(
            output.stderr
                .trim()
                .ifEmpty { output.stdout.trim() }
                .ifEmpty { "event-spec init failed." },
        )
      }
    }

class NewEventAction : EventSpecAction() {
  override fun update(e: AnActionEvent) {
    super.update(e)
    e.newText("Event")
  }

  override suspend fun perform(project: Project, e: AnActionEvent) {
    val service = service(project)
    val choices = service.choices()
    val dialog = ask { NewEventDialog(project, choices.eventTypes.orEmpty()) } ?: return
    val file =
        service.scaffold(
            ServerCommand.NEW_EVENT,
            mapOf("event" to dialog.event.trim(), "type" to dialog.type),
        )
    openFile(project, file)
  }
}

class NewSourceAction : EventSpecAction() {
  override fun update(e: AnActionEvent) {
    super.update(e)
    e.newText("Source")
  }

  override suspend fun perform(project: Project, e: AnActionEvent) {
    val service = service(project)
    val choices = service.choices()
    val dialog =
        ask {
          NewNamedDialog(project, "New Source", "web-app", "Language", choices.languages.orEmpty())
        } ?: return
    val file =
        service.scaffold(
            ServerCommand.NEW_SOURCE,
            mapOf("name" to dialog.name.trim(), "language" to dialog.choice),
        )
    openFile(project, file)
  }
}

class NewDestinationAction : EventSpecAction() {
  override fun update(e: AnActionEvent) {
    super.update(e)
    e.newText("Destination")
  }

  override suspend fun perform(project: Project, e: AnActionEvent) {
    val service = service(project)
    val choices = service.choices()
    val dialog =
        ask {
          NewNamedDialog(
              project,
              "New Destination",
              "amplitude-prod",
              "Provider",
              choices.providers.orEmpty(),
          )
        } ?: return
    val file =
        service.scaffold(
            ServerCommand.NEW_DESTINATION,
            mapOf("name" to dialog.name.trim(), "provider" to dialog.choice),
        )
    openFile(project, file)
  }
}

/** The next version of an event, from an event in the tool window or a version file. */
class NewVersionAction : EventSpecAction() {
  override fun isFor(e: AnActionEvent): Boolean {
    val node = e.node()
    if (node != null)
        return (node.has("event") && node.has("local")) || (node.has("version") && node.uri != null)
    return e.versionFile() != null
  }

  override suspend fun perform(project: Project, e: AnActionEvent) {
    val node = e.node()
    val args = mutableMapOf<String, String>()
    val what: String
    if (node != null && node.has("event")) {
      args["event"] = node.id.removePrefix("event:")
      what = args.getValue("event")
    } else {
      args["file"] = e.versionFile() ?: return
      what = node?.tooltip ?: args.getValue("file").substringAfterLast('/')
    }
    newVersion(
        project,
        args,
        what,
        form = e.getData(CommonDataKeys.EDITOR) == null && e.getData(FORM_EDITOR) != null,
    )
  }
}

suspend fun newVersion(
    project: Project,
    args: Map<String, String>,
    what: String,
    form: Boolean = false,
) {
  val service = EventSpecProject.getInstance(project)
  val choices = service.choices()
  val dialog = ask { NewVersionDialog(project, what, choices.bumps.orEmpty()) } ?: return
  val file = service.scaffold(ServerCommand.NEW_VERSION, args + ("bump" to dialog.bump))
  openFile(project, file, form)
}

/**
 * Deprecating or deleting an event makes its next version with that status, by the bump the status
 * change needs: the files of the versions before it stay.
 */
abstract class RetireEventAction(private val status: String, private val bump: String) :
    EventSpecAction() {
  override fun isFor(e: AnActionEvent): Boolean {
    val node = e.node() ?: return false
    return node.has("event") && node.has("local") && !node.has("latest-$status")
  }

  override suspend fun perform(project: Project, e: AnActionEvent) {
    val node = e.node() ?: return
    val service = service(project)
    // An older event-spec ignores the status, and would make a draft.
    if (!service.hasCapability("versionStatus")) {
      throw IllegalStateException(
          "Deprecating and deleting an event need a newer event-spec than the one running. " +
              "Update it, or set its path in Settings ▸ Tools ▸ Event Spec.",
      )
    }
    val event = node.id.removePrefix("event:")
    val deleted = status == "deleted"
    val ok =
        confirm(
            project,
            if (deleted) "Delete $event?" else "Deprecate $event?",
            if (deleted)
                "This makes the event's next major version, with status deleted: the versions before it stay, so sources that pin one keep working. Generated code leaves a deleted event out."
            else
                "This makes the event's next minor version, with status deprecated. Tracking it still works, with a warning.",
            if (deleted) "Delete" else "Deprecate",
        )
    if (!ok) return
    val file =
        service.scaffold(
            ServerCommand.NEW_VERSION,
            mapOf("event" to event, "bump" to bump, "status" to status),
        )
    openFile(project, file)
  }
}

class DeprecateEventAction : RetireEventAction("deprecated", "minor")

class DeleteEventAction : RetireEventAction("deleted", "major")

/** Deletes a version that has never been released. */
class DeleteVersionAction : EventSpecAction() {
  override fun isFor(e: AnActionEvent) = e.node()?.has("discardable") == true

  override suspend fun perform(project: Project, e: AnActionEvent) {
    val node = e.node() ?: return
    val file = node.uri?.let { fileAt(it) } ?: return
    val ok =
        confirm(
            project,
            "Delete ${node.tooltip ?: node.label}?",
            "It hasn't been released, so its file, ${relative(project, file)}, is deleted, and the event's versions before it stay as they are.",
            "Delete",
        )
    if (!ok) return
    deleteFile(project, file)
    service(project).catalogChanged()
  }
}

/** Deletes a source's or destination's file. */
class DeleteAction : EventSpecAction() {
  override fun isFor(e: AnActionEvent): Boolean {
    val node = e.node() ?: return false
    return (node.has("source") || node.has("destination")) && node.has("file")
  }

  override suspend fun perform(project: Project, e: AnActionEvent) {
    val node = e.node() ?: return
    val file = node.uri?.let { fileAt(it) } ?: return
    val kind = if (node.has("source")) "source" else "destination"
    val ok =
        confirm(
            project,
            "Delete $kind “${node.label}”?",
            "Its file, ${relative(project, file)}, is deleted. Event specs and sources that refer to it will show an error until you change them.",
            "Delete",
        )
    if (!ok) return
    deleteFile(project, file)
    service(project).catalogChanged()
  }
}

/**
 * Puts a source's or destination's file back as it was in the last commit. A file never committed
 * has nothing to go back to, so reverting it deletes it.
 */
class RevertAction : EventSpecAction() {
  override fun isFor(e: AnActionEvent): Boolean {
    val node = e.node() ?: return false
    return (node.has("source") || node.has("destination")) &&
        (node.has("changed") || node.has("uncommitted"))
  }

  override suspend fun perform(project: Project, e: AnActionEvent) {
    val node = e.node() ?: return
    val file = node.uri?.let { fileAt(it) } ?: return
    val kind = if (node.has("source")) "source" else "destination"
    val uncommitted = node.has("uncommitted")
    val ok =
        confirm(
            project,
            "Revert $kind “${node.label}”?",
            if (uncommitted)
                "${relative(project, file)} has never been committed, so there is no earlier version to go back to: reverting it deletes the file."
            else
                "${relative(project, file)} goes back to how it was in the last commit. Its changes since, saved or not, are lost.",
            if (uncommitted) "Delete" else "Revert",
        )
    if (!ok) return
    if (uncommitted) deleteFile(project, file) else revertFile(project, file)
    service(project).catalogChanged()
  }
}

private fun relative(project: Project, file: VirtualFile): String {
  val base = project.guessProjectDir() ?: return file.path
  return com.intellij.openapi.vfs.VfsUtilCore.getRelativePath(file, base) ?: file.path
}

/** Focuses the Events tab's search box. */
class SearchEventsAction : EventSpecAction() {
  override suspend fun perform(project: Project, e: AnActionEvent) {
    withContext(Dispatchers.EDT) {
      val window =
          ToolWindowManager.getInstance(project).getToolWindow(TOOL_WINDOW_ID) ?: return@withContext
      window.show {
        val content =
            window.contentManager.contents.firstOrNull {
              (it.component as? CatalogPanel)?.tab == CatalogTab.EVENTS
            }
        if (content != null) window.contentManager.setSelectedContent(content)
        catalogPanel(project, CatalogTab.EVENTS)?.focusSearch()
      }
    }
  }
}
