// Runs `event-spec lsp` through LSP4E, which gives the editor its diagnostics, completion and
// hover. The interface and the client add the requests and the notification that aren't part of
// the Language Server Protocol.
package io.eventspec.eclipse;

import io.eventspec.eclipse.Protocol.Catalog;
import io.eventspec.eclipse.Protocol.Choices;
import io.eventspec.eclipse.Protocol.DocumentText;
import io.eventspec.eclipse.Protocol.Form;
import io.eventspec.eclipse.Protocol.FormEditParams;
import io.eventspec.eclipse.Protocol.UriParams;
import java.io.File;
import java.net.URI;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import org.eclipse.core.resources.IContainer;
import org.eclipse.core.resources.IProject;
import org.eclipse.core.resources.ResourcesPlugin;
import org.eclipse.lsp4e.LSPEclipseUtils;
import org.eclipse.lsp4e.LanguageClientImpl;
import org.eclipse.lsp4e.server.ProcessStreamConnectionProvider;
import org.eclipse.lsp4j.WorkspaceEdit;
import org.eclipse.lsp4j.WorkspaceFolder;
import org.eclipse.lsp4j.jsonrpc.services.JsonNotification;
import org.eclipse.lsp4j.jsonrpc.services.JsonRequest;
import org.eclipse.lsp4j.services.LanguageServer;

public final class Server {
  private Server() {}

  /** The requests `event-spec lsp` takes beyond the Language Server Protocol. */
  public interface EventSpecServer extends LanguageServer {
    @JsonRequest(Protocol.CATALOG)
    CompletableFuture<Catalog> catalog();

    @JsonRequest(Protocol.DOCUMENT)
    CompletableFuture<DocumentText> document(UriParams params);

    @JsonRequest(Protocol.CHOICES)
    CompletableFuture<Choices> choices();

    @JsonRequest(Protocol.FORM)
    CompletableFuture<Form> form(UriParams params);

    @JsonRequest(Protocol.FORM_EDIT)
    CompletableFuture<WorkspaceEdit> formEdit(FormEditParams params);
  }

  /** Tells the plugin when the catalog may have changed. */
  public static class Client extends LanguageClientImpl {
    @JsonNotification(Protocol.CATALOG_CHANGED)
    public void catalogChanged() {
      Workspaces.get().serverChanged(getLanguageServer());
    }

    /**
     * The open projects' Event Spec workspaces, not every open project, which is what LSP4E lists.
     * A server that predates initializationOptions.root works on the first, so with one such
     * project it still works on the right folder.
     */
    @Override
    public CompletableFuture<List<WorkspaceFolder>> workspaceFolders() {
      List<WorkspaceFolder> folders = new ArrayList<>();
      for (EventSpecWorkspace w : Workspaces.get().all()) {
        IContainer root = w.root();
        if (root != null) {
          folders.add(
              new WorkspaceFolder(LSPEclipseUtils.toUri(root).toASCIIString(), root.getName()));
        }
      }
      return folders.isEmpty()
          ? super.workspaceFolders()
          : CompletableFuture.completedFuture(folders);
    }
  }

  /**
   * Starts `event-spec lsp` in the project's Event Spec workspace: the folder with the
   * event-spec.yaml, which may be below the project's folder, as in a monorepo.
   */
  public static class Connection extends ProcessStreamConnectionProvider {
    public Connection() {
      File exe = Servers.find();
      setCommands(List.of(exe != null ? exe.getPath() : Servers.command(), "lsp"));
    }

    // LSP4E lists every open project as a workspace folder: name the one to work on.
    @Override
    public Object getInitializationOptions(URI rootUri) {
      IContainer root = rootOf(rootUri);
      if (root == null || root.getLocation() == null) return null;
      setWorkingDirectory(root.getLocation().toOSString());
      return Map.of("root", LSPEclipseUtils.toUri(root).toASCIIString());
    }

    private static IContainer rootOf(URI rootUri) {
      if (rootUri == null) return null;
      for (IContainer c :
          ResourcesPlugin.getWorkspace().getRoot().findContainersForLocationURI(rootUri)) {
        if (c instanceof IProject project) return Workspaces.get().root(project);
      }
      return null;
    }
  }
}
