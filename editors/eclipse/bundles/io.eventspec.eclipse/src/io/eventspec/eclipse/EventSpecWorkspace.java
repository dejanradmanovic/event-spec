// A project's Event Spec state: its running language server, and the catalog and choices it
// gives, which it reloads when the server says they may have changed.
package io.eventspec.eclipse;

import com.google.gson.Gson;
import com.google.gson.JsonElement;
import io.eventspec.eclipse.Protocol.Catalog;
import io.eventspec.eclipse.Protocol.Choices;
import io.eventspec.eclipse.Protocol.Form;
import io.eventspec.eclipse.Protocol.FormChange;
import io.eventspec.eclipse.Protocol.FormEditParams;
import io.eventspec.eclipse.Protocol.ScaffoldResult;
import io.eventspec.eclipse.Protocol.UriParams;
import io.eventspec.eclipse.Server.EventSpecServer;
import java.util.Arrays;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeUnit;
import org.eclipse.core.resources.IContainer;
import org.eclipse.core.resources.IFile;
import org.eclipse.core.resources.IProject;
import org.eclipse.core.resources.IResource;
import org.eclipse.core.resources.ResourcesPlugin;
import org.eclipse.core.runtime.CoreException;
import org.eclipse.core.runtime.IPath;
import org.eclipse.lsp4e.LSPEclipseUtils;
import org.eclipse.lsp4e.LanguageServerWrapper;
import org.eclipse.lsp4e.LanguageServersRegistry;
import org.eclipse.lsp4e.LanguageServiceAccessor;
import org.eclipse.lsp4j.DidChangeWatchedFilesParams;
import org.eclipse.lsp4j.ExecuteCommandParams;
import org.eclipse.lsp4j.FileEvent;
import org.eclipse.lsp4j.ServerCapabilities;
import org.eclipse.lsp4j.WorkspaceEdit;
import org.eclipse.lsp4j.services.LanguageServer;

public final class EventSpecWorkspace {
  /** Why there is no server: the user has to install event-spec, or point the preference at it. */
  public static final class ServerUnavailable extends RuntimeException {
    private static final long serialVersionUID = 1L;

    public ServerUnavailable(String message) {
      super(message);
    }
  }

  private static final Gson GSON = new Gson();

  private final IProject project;
  private volatile LanguageServerWrapper wrapper;
  private volatile LanguageServer server;
  private volatile Catalog catalog;
  private volatile Choices choices;
  private CompletableFuture<Catalog> loading;

  EventSpecWorkspace(IProject project) {
    this.project = project;
  }

  public IProject project() {
    return project;
  }

  /** The folder with the event-spec.yaml, or null when it's gone. */
  public IContainer root() {
    return Workspaces.get().root(project);
  }

  /** The catalog last loaded, or null. */
  public Catalog catalog() {
    return catalog;
  }

  boolean runs(LanguageServer s) {
    return s != null && s == server;
  }

  void forgetCatalog() {
    choices = null;
  }

  /** The running server, started if it isn't. */
  public CompletableFuture<EventSpecServer> server() {
    if (root() == null) {
      return CompletableFuture.failedFuture(
          new ServerUnavailable(
              "This project has no "
                  + Protocol.WORKSPACE_FILE
                  + ": make one with File \u25b8 New \u25b8 Event Spec Workspace."));
    }
    if (Servers.find() == null) {
      Servers.notifyMissing();
      return CompletableFuture.failedFuture(new ServerUnavailable(Servers.missingMessage()));
    }
    var definition = LanguageServersRegistry.getInstance().getDefinition(Activator.SERVER_ID);
    if (definition == null) {
      return CompletableFuture.failedFuture(
          new ServerUnavailable("The Event Spec language server isn't registered."));
    }
    LanguageServerWrapper w = LanguageServiceAccessor.getLSWrapper(project, definition);
    if (w.startupFailed()) w.restart();
    wrapper = w;
    return w.<EventSpecServer>execute(
            ls -> {
              server = ls;
              return CompletableFuture.completedFuture((EventSpecServer) ls);
            })
        .orTimeout(30, TimeUnit.SECONDS);
  }

  /** The server's experimental eventSpec capabilities: catalog, form, choices, versionStatus. */
  public CompletableFuture<Map<String, Boolean>> capabilities() {
    return server().thenApply(s -> capabilitiesOf(wrapper.getServerCapabilities()));
  }

  static Map<String, Boolean> capabilitiesOf(ServerCapabilities caps) {
    Map<String, Boolean> result = new HashMap<>();
    if (caps == null || caps.getExperimental() == null) return result;
    Object experimental = caps.getExperimental();
    JsonElement tree = experimental instanceof JsonElement e ? e : GSON.toJsonTree(experimental);
    if (!tree.isJsonObject()) return result;
    JsonElement eventSpec = tree.getAsJsonObject().get("eventSpec");
    if (eventSpec == null || !eventSpec.isJsonObject()) return result;
    eventSpec
        .getAsJsonObject()
        .entrySet()
        .forEach(e ->
            result.put(
                e.getKey(),
                e.getValue().isJsonPrimitive()
                    && e.getValue().getAsJsonPrimitive().isBoolean()
                    && e.getValue().getAsBoolean()));
    return result;
  }

  public CompletableFuture<Boolean> hasCapability(String name) {
    return capabilities().thenApply(c -> Boolean.TRUE.equals(c.get(name)));
  }

  /** Reloads the catalog. Callers at once share one request. */
  public synchronized CompletableFuture<Catalog> refreshCatalog() {
    if (loading != null && !loading.isDone()) return loading;
    loading =
        capabilities()
            .thenCompose(caps -> {
              if (!Boolean.TRUE.equals(caps.get("catalog"))) {
                throw new ServerUnavailable(
                    "This event-spec doesn't list the workspace: update it to the plugin's"
                        + " version or later.");
              }
              return ((EventSpecServer) server).catalog();
            })
            .thenApply(c -> {
              catalog = c;
              return c;
            });
    return loading;
  }

  public CompletableFuture<Choices> choices() {
    Choices c = choices;
    if (c != null) return CompletableFuture.completedFuture(c);
    return server()
        .thenCompose(EventSpecServer::choices)
        .thenApply(result -> {
          choices = result;
          return result;
        });
  }

  /** Runs one of the server's commands; its result as JSON. */
  public CompletableFuture<JsonElement> execute(String command, Object... args) {
    return server()
        .thenCompose(s ->
            s.getWorkspaceService()
                .executeCommand(new ExecuteCommandParams(command, Arrays.asList(args))))
        .thenApply(result ->
            result == null ? null : result instanceof JsonElement e ? e : GSON.toJsonTree(result));
  }

  /** Runs a scaffolding command; the file it wrote. */
  public CompletableFuture<IFile> scaffold(String command, Map<String, String> args) {
    return execute(command, args)
        .thenApply(json -> {
          ScaffoldResult result = GSON.fromJson(json, ScaffoldResult.class);
          IFile file = fileFor(result);
          Workspaces.get().fireCatalogChanged(project);
          return file;
        });
  }

  private IFile fileFor(ScaffoldResult result) {
    try {
      IContainer root = root();
      (root != null ? root : project).refreshLocal(IResource.DEPTH_INFINITE, null);
    } catch (CoreException e) {
      Activator.log(e);
    }
    if (result.uri() != null && LSPEclipseUtils.findResourceFor(result.uri()) instanceof IFile f) {
      return f;
    }
    IFile file =
        ResourcesPlugin.getWorkspace()
            .getRoot()
            .getFileForLocation(IPath.fromOSString(Protocol.orEmpty(result.path())));
    if (file == null) throw new IllegalStateException("Couldn't find " + result.path() + ".");
    return file;
  }

  public CompletableFuture<Form> form(String uri) {
    return server().thenCompose(s -> s.form(new UriParams(uri)));
  }

  public CompletableFuture<WorkspaceEdit> formEdit(String uri, List<FormChange> changes) {
    return server().thenCompose(s -> s.formEdit(new FormEditParams(uri, changes)));
  }

  public CompletableFuture<String> document(String uri) {
    return server().thenCompose(s -> s.document(new UriParams(uri))).thenApply(d -> d.text());
  }

  /** The project's server wrapper, when one started, as for an open editor. */
  private LanguageServerWrapper existingWrapper() {
    LanguageServerWrapper w = wrapper;
    if (w != null) return w;
    return LanguageServiceAccessor.getStartedWrappers(project, null, false).stream()
        .filter(s -> s.serverDefinition.id.equals(Activator.SERVER_ID))
        .findFirst()
        .orElse(null);
  }

  /** Tells the running server about files changed outside the editor. */
  void filesChanged(List<FileEvent> events) {
    LanguageServerWrapper w = existingWrapper();
    if (w == null || !w.isActive()) return;
    w.execute(ls -> {
      ls.getWorkspaceService().didChangeWatchedFiles(new DidChangeWatchedFilesParams(events));
      return CompletableFuture.completedFuture(null);
    });
  }

  /** Restarts the server, which reconnects the open editors. */
  void restart() {
    choices = null;
    catalog = null;
    LanguageServerWrapper w = existingWrapper();
    if (w != null) w.restart();
  }

  void stop() {
    LanguageServerWrapper w = existingWrapper();
    if (w != null) w.stop();
  }
}
