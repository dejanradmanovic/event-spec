// Opening what the catalog lists, and the files' state in version control.
package io.eventspec.intellij

import com.intellij.openapi.application.EDT
import com.intellij.openapi.application.WriteAction
import com.intellij.openapi.command.WriteCommandAction
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.fileEditor.FileEditorManager
import com.intellij.openapi.fileEditor.OpenFileDescriptor
import com.intellij.openapi.project.Project
import com.intellij.openapi.util.text.StringUtil
import com.intellij.openapi.vcs.FileStatus
import com.intellij.openapi.vcs.ProjectLevelVcsManager
import com.intellij.openapi.vcs.changes.ChangeListManager
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.testFramework.LightVirtualFile
import com.redhat.devtools.lsp4ij.LSPIJUtils
import java.util.concurrent.ConcurrentHashMap
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.future.await
import kotlinx.coroutines.withContext
import org.jetbrains.yaml.YAMLFileType

/** A registry item without a file, opened read-only from event-spec/document. */
private val copies = ConcurrentHashMap<String, LightVirtualFile>()

fun isRegistryUri(uri: String) = uri.startsWith("$DOCUMENT_SCHEME:")

/** The workspace file at uri, or null for a registry item without one. */
fun fileAt(uri: String): VirtualFile? =
    if (isRegistryUri(uri)) null else LSPIJUtils.findResourceFor(uri)

/** Opens the file or registry item at uri, at line (1-based) when given. */
suspend fun openUri(project: Project, uri: String, line: Int? = null) {
  val file =
      if (isRegistryUri(uri)) {
        val (server, _) = EventSpecProject.getInstance(project).server()
        val text = server.document(UriParams(uri)).await().text
        copies.compute(uri) { _, old ->
          if (old != null && old.content.toString() == text) old
          else
              LightVirtualFile(uri.substringAfterLast('/'), YAMLFileType.YML, text).apply {
                isWritable = false
              }
        }!!
      } else {
        fileAt(uri) ?: throw IllegalStateException("Couldn't find $uri.")
      }
  withContext(Dispatchers.EDT) {
    if (line != null && line > 0) OpenFileDescriptor(project, file, line - 1, 0).navigate(true)
    else OpenFileDescriptor(project, file).navigate(true)
  }
}

/**
 * Opens a tool window item: a workspace file in its Form tab, a call in the code at its line, and a
 * registry item without a file read-only.
 */
suspend fun openItem(project: Project, node: CatalogNode) {
  val uri = node.uri ?: return
  val file = if (node.has("file")) fileAt(uri) else null
  if (file == null) {
    openUri(project, uri, node.line)
    return
  }
  withContext(Dispatchers.EDT) {
    OpenFileDescriptor(project, file).navigate(true)
    selectForm(project, file)
  }
}

/** Opens a workspace file in its Text tab. */
suspend fun openText(project: Project, file: VirtualFile) {
  withContext(Dispatchers.EDT) {
    OpenFileDescriptor(project, file).navigate(true)
    FileEditorManager.getInstance(project).setSelectedEditor(file, TEXT_EDITOR_TYPE)
  }
}

/**
 * How a workspace file differs from the last commit: "changed" when it has, "uncommitted" when it
 * has never been committed, null when it hasn't changed or isn't in a repository.
 */
fun fileStates(project: Project): FileStates {
  val changes = ChangeListManager.getInstance(project)
  val vcs = ProjectLevelVcsManager.getInstance(project)
  return { uri ->
    fileAt(uri)?.let { file ->
      if (vcs.getVcsFor(file) == null) null
      else
          when (changes.getStatus(file)) {
            FileStatus.MODIFIED -> "changed"
            FileStatus.ADDED,
            FileStatus.UNKNOWN -> "uncommitted"
            else ->
                // A change not saved yet shows once it is: until then, the document says so.
                if (FileDocumentManager.getInstance().isFileModified(file)) "changed" else null
          }
    }
  }
}

/** Closes the file's editors, dropping changes not saved, and deletes it. */
suspend fun deleteFile(project: Project, file: VirtualFile) {
  withContext(Dispatchers.EDT) {
    FileEditorManager.getInstance(project).closeFile(file)
    FileDocumentManager.getInstance().getCachedDocument(file)?.let {
      FileDocumentManager.getInstance().reloadFromDisk(it)
    }
    WriteAction.run<java.io.IOException> { file.delete(EventSpecProject::class.java) }
  }
}

/**
 * Puts the file back as it was in the last commit, dropping its changes since, saved or not. It is
 * an edit of the document, so undo brings the changes back.
 */
suspend fun revertFile(project: Project, file: VirtualFile) {
  val change = ChangeListManager.getInstance(project).getChange(file)
  val committed =
      withContext(Dispatchers.IO) { change?.beforeRevision?.content }
          ?: throw IllegalStateException("Couldn't read ${file.name} as it was in the last commit.")
  withContext(Dispatchers.EDT) {
    val documents = FileDocumentManager.getInstance()
    val document = documents.getDocument(file) ?: return@withContext
    WriteCommandAction.runWriteCommandAction(
        project,
        "Revert to Last Commit",
        null,
        {
          document.setText(StringUtil.convertLineSeparators(committed))
        },
    )
    documents.saveDocument(document)
  }
}
