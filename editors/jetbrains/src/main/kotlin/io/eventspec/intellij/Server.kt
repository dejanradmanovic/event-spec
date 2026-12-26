// Runs `event-spec lsp` through LSP4IJ, which gives the IDE its diagnostics, completion and
// hover. The interface and the client add the requests and the notification that aren't part
// of the Language Server Protocol.
package io.eventspec.intellij

import com.intellij.execution.configurations.GeneralCommandLine
import com.intellij.openapi.project.Project
import com.intellij.openapi.util.SystemInfo
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.util.EnvironmentUtil
import com.redhat.devtools.lsp4ij.LanguageServerFactory
import com.redhat.devtools.lsp4ij.client.LanguageClientImpl
import com.redhat.devtools.lsp4ij.client.features.LSPClientFeatures
import com.redhat.devtools.lsp4ij.server.OSProcessStreamConnectionProvider
import com.redhat.devtools.lsp4ij.server.StreamConnectionProvider
import java.io.File
import java.util.concurrent.CompletableFuture
import org.eclipse.lsp4j.InitializeParams
import org.eclipse.lsp4j.WorkspaceEdit
import org.eclipse.lsp4j.WorkspaceFolder
import org.eclipse.lsp4j.jsonrpc.services.JsonNotification
import org.eclipse.lsp4j.jsonrpc.services.JsonRequest
import org.eclipse.lsp4j.services.LanguageServer

/** The id of the server's definition in plugin.xml. */
const val SERVER_ID = "eventSpec"

/** The requests `event-spec lsp` takes beyond the Language Server Protocol. */
interface EventSpecLanguageServer : LanguageServer {
  @JsonRequest(Method.CATALOG) fun catalog(): CompletableFuture<Catalog>

  @JsonRequest(Method.DOCUMENT) fun document(params: UriParams): CompletableFuture<DocumentText>

  @JsonRequest(Method.CHOICES) fun choices(): CompletableFuture<Choices>

  @JsonRequest(Method.FORM) fun form(params: UriParams): CompletableFuture<Form>

  @JsonRequest(Method.FORM_EDIT)
  fun formEdit(params: FormEditParams): CompletableFuture<WorkspaceEdit>
}

data class UriParams(val uri: String)

data class DocumentText(val text: String = "")

data class FormEditParams(val uri: String, val changes: List<FormChange>)

/** The executable that runs the server: the setting, else `event-spec` on PATH. */
fun serverCommand(): String = EventSpecSettings.instance.serverPath.trim().ifEmpty { "event-spec" }

/** The server's executable as a file, or null when there is none to run. */
fun findServer(command: String = serverCommand()): File? {
  val file = File(command)
  if (file.isAbsolute || command.contains('/') || command.contains('\\')) {
    return file.takeIf { it.isFile }
  }
  return findInPath(command)
}

/** The executable named name in PATH, the shell's on macOS, with Windows' extensions. */
private fun findInPath(name: String): File? {
  val path = EnvironmentUtil.getValue("PATH") ?: System.getenv("PATH") ?: return null
  val extensions =
      if (SystemInfo.isWindows)
          listOf("") +
              (System.getenv("PATHEXT") ?: ".EXE;.BAT;.CMD").split(';').filter { it.isNotEmpty() }
      else listOf("")
  for (dir in path.split(File.pathSeparatorChar).filter { it.isNotBlank() }) {
    for (ext in extensions) {
      val file = File(dir, name + ext)
      if (file.isFile && file.canExecute()) return file
    }
  }
  return null
}

class EventSpecServerFactory : LanguageServerFactory {
  override fun createConnectionProvider(project: Project): StreamConnectionProvider {
    val root = EventSpecProject.getInstance(project).rootNow()
    val command = findServer()?.path ?: serverCommand()
    val line =
        GeneralCommandLine(command, "lsp")
            .withParentEnvironmentType(GeneralCommandLine.ParentEnvironmentType.CONSOLE)
            .withCharset(Charsets.UTF_8)
    root?.let { line.withWorkDirectory(it.path) }
    return OSProcessStreamConnectionProvider(line)
  }

  override fun createLanguageClient(project: Project): LanguageClientImpl = EventSpecClient(project)

  override fun getServerInterface(): Class<out LanguageServer> = EventSpecLanguageServer::class.java

  override fun createClientFeatures(): LSPClientFeatures = EventSpecClientFeatures()
}

/** Tells the plugin when the catalog may have changed. */
class EventSpecClient(project: Project) : LanguageClientImpl(project) {
  @JsonNotification(Method.CATALOG_CHANGED)
  fun catalogChanged() {
    EventSpecProject.getInstance(project).catalogChanged()
  }
}

class EventSpecClientFeatures : LSPClientFeatures() {
  // Only in a project with an event-spec.yaml: other YAML files get nothing from the server.
  // A registry item opened read-only is a copy in memory, not a workspace file.
  override fun isEnabled(file: VirtualFile): Boolean =
      file.isInLocalFileSystem && EventSpecProject.getInstance(project).rootNow() != null

  // The server works on the folder with the event-spec.yaml, which may be below the
  // project's folder, as in a monorepo.
  override fun initializeParams(params: InitializeParams) {
    super.initializeParams(params)
    val root = EventSpecProject.getInstance(project).rootNow() ?: return
    val uri = fileUri(root)
    params.workspaceFolders = listOf(WorkspaceFolder(uri, root.name))
  }
}
