// The form editor: a Form tab beside a workspace file's Text tab. It renders the server's form
// description of the file, and applies the server's edits to the document, so undo, redo and
// the modified state work as they do in the text editor.
package io.eventspec.intellij

import com.intellij.openapi.actionSystem.DataKey
import com.intellij.openapi.actionSystem.DataSink
import com.intellij.openapi.actionSystem.UiDataProvider
import com.intellij.openapi.application.EDT
import com.intellij.openapi.command.WriteCommandAction
import com.intellij.openapi.command.undo.DocumentReference
import com.intellij.openapi.command.undo.DocumentReferenceManager
import com.intellij.openapi.command.undo.DocumentReferenceProvider
import com.intellij.openapi.editor.Document
import com.intellij.openapi.editor.event.DocumentEvent
import com.intellij.openapi.editor.event.DocumentListener
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.fileEditor.FileEditor
import com.intellij.openapi.fileEditor.FileEditorManager
import com.intellij.openapi.fileEditor.FileEditorPolicy
import com.intellij.openapi.fileEditor.FileEditorProvider
import com.intellij.openapi.fileEditor.FileEditorState
import com.intellij.openapi.fileEditor.OpenFileDescriptor
import com.intellij.openapi.project.DumbAware
import com.intellij.openapi.project.Project
import com.intellij.openapi.util.UserDataHolderBase
import com.intellij.openapi.vfs.VfsUtilCore
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.ui.EditorNotificationPanel
import com.intellij.ui.components.JBScrollPane
import com.intellij.util.Alarm
import com.intellij.util.ui.JBUI
import com.intellij.util.ui.components.BorderLayoutPanel
import com.redhat.devtools.lsp4ij.LSPIJUtils
import java.beans.PropertyChangeListener
import javax.swing.JComponent
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.future.await
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import org.eclipse.lsp4j.TextEdit
import org.eclipse.lsp4j.WorkspaceEdit

/** The form editor an action is in. */
val FORM_EDITOR: DataKey<FormEditor> = DataKey.create("eventSpec.formEditor")

const val FORM_EDITOR_TYPE = "event-spec-form"

/** The platform's text editor, a file's Text tab. */
private const val TEXT_EDITOR_TYPE = "text-editor"

/** Opens the file's Form tab. */
fun selectForm(project: Project, file: VirtualFile) {
  FileEditorManager.getInstance(project).setSelectedEditor(file, FORM_EDITOR_TYPE)
}

class FormEditorProvider : FileEditorProvider, DumbAware {
  override fun accept(project: Project, file: VirtualFile): Boolean {
    if (file.isDirectory || !file.isInLocalFileSystem) return false
    if (file.extension != "yaml" && file.extension != "yml") return false
    val root = EventSpecProject.getInstance(project).rootNow() ?: return false
    if (!VfsUtilCore.isAncestor(root, file, false)) return false
    return isWorkspaceFile(project, file)
  }

  override fun createEditor(project: Project, file: VirtualFile): FileEditor =
      FormEditor(project, file)

  override fun getEditorTypeId() = FORM_EDITOR_TYPE

  override fun getPolicy() = FileEditorPolicy.PLACE_AFTER_DEFAULT_EDITOR
}

/**
 * Whether the file is one the server makes a form of: event-spec.yaml, an event spec (it has the
 * schema's $schema), or a source or destination the catalog lists.
 */
fun isWorkspaceFile(project: Project, file: VirtualFile): Boolean {
  if (file.name == WORKSPACE_FILE) return true
  val uri = fileUri(file)
  val catalog = EventSpecProject.getInstance(project).catalog
  if (catalog != null) {
    if (
        catalog.sources.orEmpty().any { it.uri == uri } ||
            catalog.destinations.orEmpty().any { it.uri == uri }
    )
        return true
    if (catalog.events.orEmpty().any { ev -> ev.versions.orEmpty().any { it.uri == uri } })
        return true
  }
  // Before the catalog loads: the folders init makes, or an event spec's $schema.
  val parent = file.parent?.name
  if (parent == "sources" || parent == "destinations") return true
  val head = runCatching {
    String(file.contentsToByteArray().copyOf(minOf(file.length.toInt(), 4096)), Charsets.UTF_8)
  }
      .getOrNull()
  return head != null && head.contains("event-spec.io/schemas/")
}

class FormEditor(private val project: Project, private val file: VirtualFile) :
    UserDataHolderBase(), FileEditor, UiDataProvider, DocumentReferenceProvider {
  private val service = EventSpecProject.getInstance(project)
  private val document: Document? = FileDocumentManager.getInstance().getDocument(file)
  private val root = FormRoot()
  private val alarm = Alarm(Alarm.ThreadToUse.SWING_THREAD, this)
  private var asked = 0
  // One edit at a time: each is computed from the text the one before it left.
  private val editing = Mutex()
  private var visible = false
  private var stale = true
  private val renderer =
      FormRenderer(
          onEdit = { changes -> edit(changes) },
          onRun = { action -> run(action) },
          onOpenText = { line -> openText(line) },
      )

  init {
    document?.addDocumentListener(
        object : DocumentListener {
          override fun documentChanged(event: DocumentEvent) = refreshSoon()
        },
        this,
    )
    project.messageBus
        .connect(this)
        .subscribe(CatalogListener.TOPIC, CatalogListener { refreshSoon() })
  }

  private fun refreshSoon(delay: Int = 150) {
    if (!visible) {
      stale = true
      return
    }
    alarm.cancelAllRequests()
    alarm.addRequest({ refresh() }, delay)
  }

  private fun refresh() {
    stale = false
    val asked = ++this.asked
    service.scope.launch {
      val result =
          try {
            val (server, _) = service.server()
            Result.success(server.form(UriParams(fileUri(file))).await())
          } catch (e: Exception) {
            Result.failure(e)
          }
      withContext(Dispatchers.EDT) {
        if (asked != this@FormEditor.asked) return@withContext
        result.fold(
            { form -> root.show(renderer.render(form)) },
            { e -> root.error(messageOf(e)) { openText(null) } },
        )
      }
    }
  }

  /** Asks the server for the edit that makes changes, and applies it as an ordinary edit. */
  private fun edit(changes: List<FormChange>) {
    service.scope.launch {
      runReporting(project) {
        editing.withLock { send(changes) }
      }
    }
  }

  private suspend fun send(changes: List<FormChange>) {
    try {
      val (server, _) = service.server()
      val edit = server.formEdit(FormEditParams(fileUri(file), changes)).await()
      withContext(Dispatchers.EDT) {
        if (document == null || !applyEdit(project, file, document, edit)) refresh()
      }
    } catch (e: Exception) {
      withContext(Dispatchers.EDT) { refresh() } // the form shows the file as it is
      throw e
    }
  }

  private fun run(action: FormAction) {
    val args = action.arguments.orEmpty()
    service.scope.launch {
      runReporting(project) {
        if (action.command == ServerCommand.NEW_VERSION) {
          // New version asks which part to bump, and opens the new file in a form too.
          @Suppress("UNCHECKED_CAST")
          val given =
              (args.firstOrNull() as? Map<String, Any?>)?.mapValues { it.value.toString() }
                  ?: mapOf("file" to fileUri(file))
          newVersion(project, given, file.name, form = true)
        } else {
          service.execute(action.command, *args.toTypedArray())
        }
      }
    }
  }

  private fun openText(line: Int?) {
    FileEditorManager.getInstance(project).setSelectedEditor(file, TEXT_EDITOR_TYPE)
    OpenFileDescriptor(project, file, maxOf((line ?: 1) - 1, 0), 0).navigate(true)
  }

  override fun getComponent(): JComponent = root

  override fun getPreferredFocusedComponent(): JComponent? = root.focusTarget()

  override fun getName() = "Form"

  // Undo in the form undoes the file's edits, as in its text editor.
  override fun getDocumentReferences(): Collection<DocumentReference> =
      document?.let { listOf(DocumentReferenceManager.getInstance().create(it)) }.orEmpty()

  override fun getFile() = file

  override fun setState(state: FileEditorState) {}

  override fun isModified() =
      document?.let { FileDocumentManager.getInstance().isDocumentUnsaved(it) } == true

  override fun isValid() = file.isValid

  override fun selectNotify() {
    visible = true
    if (stale) refresh()
  }

  override fun deselectNotify() {
    visible = false
  }

  override fun addPropertyChangeListener(listener: PropertyChangeListener) {}

  override fun removePropertyChangeListener(listener: PropertyChangeListener) {}

  override fun uiDataSnapshot(sink: DataSink) {
    sink[FORM_EDITOR] = this
  }

  override fun dispose() {}
}

/**
 * Applies the server's edit of file to its document, as one command named for the form, so undo
 * takes it back in one step. It reports whether the document changed.
 */
fun applyEdit(
    project: Project,
    file: VirtualFile,
    document: Document,
    edit: WorkspaceEdit,
): Boolean {
  val uri = fileUri(file)
  fun sameFile(other: String) =
      other == uri || (!isRegistryUri(other) && LSPIJUtils.findResourceFor(other) == file)
  val edits: List<TextEdit> =
      edit.changes?.entries?.filter { sameFile(it.key) }?.flatMap { it.value }.orEmpty() +
          edit.documentChanges
              .orEmpty()
              .mapNotNull { it.left }
              .filter { sameFile(it.textDocument.uri) }
              .flatMap { it.edits }
  if (edits.isEmpty()) return false
  WriteCommandAction.runWriteCommandAction(
      project,
      "Edit in Form",
      null,
      {
        // From the end, so each edit's range is where the server meant it.
        for (e in edits.sortedByDescending { LSPIJUtils.toOffset(it.range.start, document) }) {
          val start = LSPIJUtils.toOffset(e.range.start, document)
          val end = LSPIJUtils.toOffset(e.range.end, document)
          document.replaceString(start, end, e.newText)
        }
      },
  )
  return true
}

/** The form's frame: the rendered form, or why there is none. */
private class FormRoot : BorderLayoutPanel() {
  private var content: JComponent? = null

  fun show(form: JComponent) {
    val focusKey = FormRenderer.focusedKey()
    val scroll = (components.firstOrNull() as? JBScrollPane)
    val position = scroll?.viewport?.viewPosition
    removeAll()
    val pane = JBScrollPane(form)
    pane.border = JBUI.Borders.empty()
    addToCenter(pane)
    content = form
    revalidate()
    repaint()
    if (position != null) pane.viewport.viewPosition = position
    FormRenderer.refocus(form, focusKey)
  }

  fun error(message: String, openText: () -> Unit) {
    removeAll()
    val banner = EditorNotificationPanel(EditorNotificationPanel.Status.Error)
    banner.text = message
    banner.createActionLabel("Open as Text") { openText() }
    addToTop(banner)
    content = null
    revalidate()
    repaint()
  }

  fun focusTarget(): JComponent? = content
}

fun messageOf(e: Throwable): String {
  var cause: Throwable = e
  while (
      (cause is java.util.concurrent.CompletionException ||
          cause is java.util.concurrent.ExecutionException) && cause.cause != null
  ) {
    cause = cause.cause!!
  }
  return (cause as? org.eclipse.lsp4j.jsonrpc.ResponseErrorException)?.responseError?.message
      ?: cause.message
      ?: cause.toString()
}
