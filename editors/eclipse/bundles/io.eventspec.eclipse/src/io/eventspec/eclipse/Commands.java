// The plugin's commands, in the Event Spec view, the Project menu, the Project Explorer's and the
// editor's context menus, and Quick Access. Each runs one of the server's commands.
package io.eventspec.eclipse;

import static io.eventspec.eclipse.Protocol.orEmpty;

import io.eventspec.eclipse.CatalogModel.Node;
import io.eventspec.eclipse.Protocol.Catalog;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.function.Consumer;
import java.util.function.Supplier;
import org.eclipse.core.commands.AbstractHandler;
import org.eclipse.core.commands.ExecutionEvent;
import org.eclipse.core.resources.IFile;
import org.eclipse.core.resources.IResource;
import org.eclipse.core.runtime.Adapters;
import org.eclipse.core.runtime.IProgressMonitor;
import org.eclipse.core.runtime.Status;
import org.eclipse.core.runtime.jobs.Job;
import org.eclipse.jface.dialogs.MessageDialog;
import org.eclipse.jface.viewers.ArrayContentProvider;
import org.eclipse.jface.viewers.IStructuredSelection;
import org.eclipse.jface.viewers.LabelProvider;
import org.eclipse.jface.window.Window;
import org.eclipse.swt.widgets.Display;
import org.eclipse.swt.widgets.Shell;
import org.eclipse.ui.IEditorPart;
import org.eclipse.ui.IFileEditorInput;
import org.eclipse.ui.IWorkbenchPart;
import org.eclipse.ui.PlatformUI;
import org.eclipse.ui.dialogs.ListSelectionDialog;
import org.eclipse.ui.handlers.HandlerUtil;

public final class Commands {
  private Commands() {}

  static Shell shell() {
    Shell shell = Display.getDefault().getActiveShell();
    if (shell != null) return shell;
    var window = PlatformUI.getWorkbench().getActiveWorkbenchWindow();
    return window == null ? null : window.getShell();
  }

  /** Shows why something failed. On any thread. */
  public static void showError(String what, Throwable e) {
    Activator.log(e);
    Display.getDefault()
        .asyncExec(() ->
            MessageDialog.openError(shell(), "Event Spec", what + ": " + Activator.messageOf(e)));
  }

  /** Runs work as a job, then done on the UI thread with its result, or shows why it failed. */
  public static <T> void run(String title, Supplier<CompletableFuture<T>> work, Consumer<T> done) {
    Job job =
        Job.create(
            title,
            monitor -> {
              CompletableFuture<T> future;
              try {
                future = work.get();
              } catch (RuntimeException e) {
                showError(title + " failed", e);
                return Status.OK_STATUS;
              }
              T result;
              try {
                result = await(future, monitor);
              } catch (InterruptedException e) {
                future.cancel(true);
                return Status.CANCEL_STATUS;
              } catch (Exception e) {
                showError(title + " failed", e);
                return Status.OK_STATUS;
              }
              if (done != null) Display.getDefault().asyncExec(() -> done.accept(result));
              return Status.OK_STATUS;
            });
    job.setUser(false);
    job.schedule();
  }

  /** Waits for future, until the monitor cancels. */
  static <T> T await(CompletableFuture<T> future, IProgressMonitor monitor) throws Exception {
    while (true) {
      if (monitor != null && monitor.isCanceled()) throw new InterruptedException();
      try {
        return future.get(200, TimeUnit.MILLISECONDS);
      } catch (TimeoutException e) {
        // Still running.
      }
    }
  }

  static boolean confirm(String title, String message, String action) {
    return new MessageDialog(
                shell(), title, null, message, MessageDialog.WARNING, 0, action, "Cancel")
            .open()
        == 0;
  }

  /** The items the user picks, or null when cancelled. */
  static List<String> pickMany(String title, String message, List<String> items) {
    ListSelectionDialog dialog =
        ListSelectionDialog.of(items)
            .contentProvider(ArrayContentProvider.getInstance())
            .labelProvider(new LabelProvider())
            .message(message)
            .title(title)
            .preselect(items.toArray())
            .create(shell());
    if (dialog.open() != Window.OK) return null;
    List<String> picked = new ArrayList<>();
    for (Object o : dialog.getResult()) picked.add((String) o);
    return picked;
  }

  static void saveAll() {
    PlatformUI.getWorkbench().saveAllEditors(false);
  }

  /** Opens the file a command made, in its form when form, else as the Project Explorer would. */
  static void open(IFile file, boolean form) {
    try {
      if (form) Files.openForm(file);
      else
        org.eclipse.ui.ide.IDE.openEditor(
            PlatformUI.getWorkbench().getActiveWorkbenchWindow().getActivePage(), file);
    } catch (Exception e) {
      showError("Couldn't open " + file.getName(), e);
    }
  }

  // ── What a command is for ─────────────────────────────────────────────────────────────

  /** The view item the command is for, from the Event Spec view. */
  static Node node(ExecutionEvent e) {
    if (!(HandlerUtil.getActivePart(e) instanceof EventSpecView)) return null;
    return HandlerUtil.getCurrentSelection(e) instanceof IStructuredSelection s
            && s.getFirstElement() instanceof Node n
        ? n
        : null;
  }

  /** The files selected, as in the Project Explorer. */
  static List<IFile> files(ExecutionEvent e) {
    List<IFile> files = new ArrayList<>();
    if (HandlerUtil.getCurrentSelection(e) instanceof IStructuredSelection s) {
      for (Object o : s) {
        if (Adapters.adapt(o, IResource.class) instanceof IFile f) files.add(f);
      }
    }
    if (files.isEmpty()
        && HandlerUtil.getActivePart(e) instanceof IEditorPart editor
        && editor.getEditorInput() instanceof IFileEditorInput in) {
      files.add(in.getFile());
    }
    return files;
  }

  /**
   * The workspace the command is for: the view's, else that of what's selected or edited, else the
   * only one there is.
   */
  static EventSpecWorkspace workspace(ExecutionEvent e) {
    IWorkbenchPart part = HandlerUtil.getActivePart(e);
    if (part instanceof EventSpecView view && view.workspace() != null) return view.workspace();
    if (HandlerUtil.getCurrentSelection(e) instanceof IStructuredSelection s) {
      for (Object o : s) {
        IResource r = Adapters.adapt(o, IResource.class);
        if (r != null && Workspaces.get().of(r.getProject()) != null) {
          return Workspaces.get().of(r.getProject());
        }
      }
    }
    if (HandlerUtil.getActiveEditor(e) != null
        && HandlerUtil.getActiveEditor(e).getEditorInput() instanceof IFileEditorInput in) {
      EventSpecWorkspace w = Workspaces.get().of(in.getFile().getProject());
      if (w != null) return w;
    }
    List<EventSpecWorkspace> all = Workspaces.get().all();
    if (all.size() == 1) return all.get(0);
    EventSpecView view = EventSpecView.find();
    if (view != null && view.workspace() != null) return view.workspace();
    MessageDialog.openInformation(
        shell(),
        "Event Spec",
        all.isEmpty()
            ? "No project has an event-spec.yaml: make one with File \u25b8 New \u25b8 Event Spec Workspace."
            : "Select a file of the project to run it for, or show its workspace in the Event Spec view.");
    return null;
  }

  /** The event spec version file the command is for: a version in the view, or the file. */
  static String versionFile(ExecutionEvent e) {
    Node n = node(e);
    if (n != null) return n.has("version") ? n.uri() : null;
    for (IFile f : files(e)) {
      if (Files.isVersionFile(f)) return Files.uri(f);
    }
    return null;
  }

  // ── Shared flows ─────────────────────────────────────────────────────────────────────

  /** Asks which part of the version to bump, makes the next version, and opens it. */
  static void newVersion(
      EventSpecWorkspace w, Map<String, String> args, String what, boolean form) {
    run(
        "Reading the workspace's choices",
        w::choices,
        choices -> {
          var dialog = new Dialogs.NewVersionDialog(shell(), what, orEmpty(choices.bumps()));
          if (dialog.open() != Window.OK) return;
          Map<String, String> all = new LinkedHashMap<>(args);
          all.put("bump", dialog.bump());
          run(
              "Making the next version",
              () -> w.scaffold(Protocol.NEW_VERSION, all),
              f -> open(f, form));
        });
  }

  // ── Handlers ─────────────────────────────────────────────────────────────────────────

  /** A command that runs on a workspace. */
  abstract static class Handler extends AbstractHandler {
    @Override
    public Object execute(ExecutionEvent e) {
      EventSpecWorkspace w = workspace(e);
      if (w != null) perform(w, e);
      return null;
    }

    abstract void perform(EventSpecWorkspace w, ExecutionEvent e);
  }

  /** On a source, validates what concerns it alone; otherwise the whole workspace. */
  public static class Validate extends Handler {
    @Override
    void perform(EventSpecWorkspace w, ExecutionEvent e) {
      Node n = node(e);
      saveAll();
      if (n != null && n.has("source")) {
        run("Validating " + n.label(), () -> w.execute(Protocol.VALIDATE, n.label()), null);
      } else {
        run("Validating the workspace", () -> w.execute(Protocol.VALIDATE), null);
      }
    }
  }

  public static class Generate extends Handler {
    @Override
    void perform(EventSpecWorkspace w, ExecutionEvent e) {
      saveAll();
      Node n = node(e);
      if (n != null && n.has("source")) {
        run(
            "Generating code for " + n.label(),
            () -> w.execute(Protocol.GENERATE, n.label()),
            null);
        return;
      }
      run(
          "Reading the workspace",
          w::refreshCatalog,
          c -> {
            List<String> sources = orEmpty(c.sources()).stream().map(s -> s.name()).toList();
            if (sources.size() <= 1) {
              run("Generating code", () -> w.execute(Protocol.GENERATE), null);
              return;
            }
            List<String> picked =
                pickMany("Generate Code", "Generate code for which sources?", sources);
            if (picked == null || picked.isEmpty()) return;
            Object[] names = picked.size() == sources.size() ? new Object[0] : picked.toArray();
            run("Generating code", () -> w.execute(Protocol.GENERATE, names), null);
          });
    }
  }

  public static class Pull extends Handler {
    @Override
    void perform(EventSpecWorkspace w, ExecutionEvent e) {
      run(
          "Pulling the registry",
          () -> w.execute(Protocol.PULL),
          r -> Workspaces.get().fireCatalogChanged(w.project()));
    }
  }

  public static class Publish extends Handler {
    @Override
    void perform(EventSpecWorkspace w, ExecutionEvent e) {
      List<String> files = new ArrayList<>();
      Node n = node(e);
      if (n != null && n.has("version")) {
        files.add(n.uri());
      } else if (n == null) {
        for (IFile f : files(e)) {
          if (Files.isVersionFile(f)) files.add(Files.uri(f));
        }
      }
      if (!files.isEmpty()) {
        publish(w, files);
        return;
      }
      run(
          "Reading the workspace",
          w::refreshCatalog,
          c -> {
            Map<String, String> unpublished = unpublished(c);
            if (unpublished.isEmpty()) {
              MessageDialog.openInformation(shell(), "Publish", "Every version is published.");
              return;
            }
            List<String> picked =
                pickMany(
                    "Publish", "Publish which versions?", new ArrayList<>(unpublished.keySet()));
            if (picked == null || picked.isEmpty()) return;
            publish(w, picked.stream().map(unpublished::get).toList());
          });
    }

    private static Map<String, String> unpublished(Catalog c) {
      Map<String, String> result = new LinkedHashMap<>();
      for (var ev : orEmpty(c.events())) {
        for (var v : orEmpty(ev.versions())) {
          if (Boolean.FALSE.equals(v.published()) && !v.readOnly()) {
            result.put(ev.id() + "@" + v.version(), v.uri());
          }
        }
      }
      return result;
    }

    private static void publish(EventSpecWorkspace w, List<String> files) {
      // The server publishes the saved files.
      saveAll();
      run(
          "Publishing",
          () -> w.execute(Protocol.PUBLISH, files.toArray()),
          r -> Workspaces.get().fireCatalogChanged(w.project()));
    }
  }

  public static class Refresh extends Handler {
    @Override
    void perform(EventSpecWorkspace w, ExecutionEvent e) {
      Workspaces.get().fireCatalogChanged(w.project());
    }
  }

  public static class RestartServer extends Handler {
    @Override
    void perform(EventSpecWorkspace w, ExecutionEvent e) {
      Workspaces.get().restart(w.project());
    }
  }

  /** Opens event-spec.yaml, the workspace's own settings, in the form editor. */
  public static class OpenWorkspace extends Handler {
    @Override
    void perform(EventSpecWorkspace w, ExecutionEvent e) {
      IFile file =
          w.root().getFile(org.eclipse.core.runtime.IPath.fromOSString(Protocol.WORKSPACE_FILE));
      open(file, true);
    }
  }

  /** Opens a workspace file, or the one the view's item is, in the form editor. */
  public static class OpenForm extends AbstractHandler {
    @Override
    public Object execute(ExecutionEvent e) {
      Node n = node(e);
      try {
        if (n != null) {
          IFile file = Files.fileAt(n.uri());
          if (file != null) Files.openForm(file);
          else if (Files.isRegistryUri(n.uri())) {
            EventSpecView view = EventSpecView.find();
            if (view != null && view.workspace() != null) {
              Files.openRegistryCopy(view.workspace(), n.uri());
            }
          }
          return null;
        }
        for (IFile f : files(e)) {
          if (Files.isWorkspaceFile(f)) {
            Files.openForm(f);
            return null;
          }
        }
      } catch (Exception ex) {
        showError("Couldn't open the form", ex);
      }
      return null;
    }
  }

  /** Opens the view item's file, or the selected one, as text. */
  public static class OpenText extends AbstractHandler {
    @Override
    public Object execute(ExecutionEvent e) {
      Node n = node(e);
      IFile file = n != null ? Files.fileAt(n.uri()) : files(e).stream().findFirst().orElse(null);
      if (file == null) return null;
      try {
        Files.openText(file, null);
      } catch (Exception ex) {
        showError("Couldn't open " + file.getName(), ex);
      }
      return null;
    }
  }

  /** The next version of an event, from an event in the view or a version file. */
  public static class NewVersion extends Handler {
    @Override
    void perform(EventSpecWorkspace w, ExecutionEvent e) {
      Node n = node(e);
      Map<String, String> args = new HashMap<>();
      String what;
      if (n != null && n.has("event")) {
        what = n.id().substring("event:".length());
        args.put("event", what);
      } else {
        String file = versionFile(e);
        if (file == null) return;
        args.put("file", file);
        what =
            n != null && n.tooltip() != null
                ? n.tooltip()
                : file.substring(file.lastIndexOf('/') + 1);
      }
      boolean form =
          HandlerUtil.getActivePart(e) instanceof EventSpecEditor editor && editor.isFormShown();
      newVersion(w, args, what, form);
    }
  }

  /**
   * Deprecating or deleting an event makes its next version with that status, by the bump the
   * status change needs: the files of the versions before it stay.
   */
  abstract static class Retire extends Handler {
    private final String status;
    private final String bump;

    Retire(String status, String bump) {
      this.status = status;
      this.bump = bump;
    }

    @Override
    void perform(EventSpecWorkspace w, ExecutionEvent e) {
      Node n = node(e);
      if (n == null || !n.has("event")) return;
      String event = n.id().substring("event:".length());
      boolean deleted = status.equals("deleted");
      // An older event-spec ignores the status, and would make a draft.
      run(
          "Checking the language server",
          () -> w.hasCapability("versionStatus"),
          ok -> {
            if (!ok) {
              MessageDialog.openError(
                  shell(),
                  "Event Spec",
                  "Deprecating and deleting an event need a newer event-spec than the one running."
                      + " Update it, or set its path in Preferences \u25b8 Event Spec.");
              return;
            }
            boolean go =
                confirm(
                    deleted ? "Delete " + event + "?" : "Deprecate " + event + "?",
                    deleted
                        ? "This makes the event's next major version, with status deleted: the"
                            + " versions before it stay, so sources that pin one keep working."
                            + " Generated code leaves a deleted event out."
                        : "This makes the event's next minor version, with status deprecated."
                            + " Tracking it still works, with a warning.",
                    deleted ? "Delete" : "Deprecate");
            if (!go) return;
            run(
                deleted ? "Deleting " + event : "Deprecating " + event,
                () ->
                    w.scaffold(
                        Protocol.NEW_VERSION,
                        Map.of("event", event, "bump", bump, "status", status)),
                f -> open(f, false));
          });
    }
  }

  public static class DeprecateEvent extends Retire {
    public DeprecateEvent() {
      super("deprecated", "minor");
    }
  }

  public static class DeleteEvent extends Retire {
    public DeleteEvent() {
      super("deleted", "major");
    }
  }

  private static String relative(EventSpecWorkspace w, IFile file) {
    return file.getFullPath().makeRelativeTo(w.project().getFullPath()).toString();
  }

  /** Deletes a version that has never been released. */
  public static class DeleteVersion extends Handler {
    @Override
    void perform(EventSpecWorkspace w, ExecutionEvent e) {
      Node n = node(e);
      IFile file = n == null || !n.has("discardable") ? null : Files.fileAt(n.uri());
      if (file == null) return;
      boolean go =
          confirm(
              "Delete " + (n.tooltip() != null ? n.tooltip() : n.label()) + "?",
              "It hasn't been released, so its file, "
                  + relative(w, file)
                  + ", is deleted, and the event's versions before it stay as they are.",
              "Delete");
      if (!go) return;
      try {
        Files.deleteFile(file);
      } catch (Exception ex) {
        showError("Couldn't delete " + file.getName(), ex);
      }
      Workspaces.get().fireCatalogChanged(w.project());
    }
  }

  /** Deletes a source's or destination's file. */
  public static class Delete extends Handler {
    @Override
    void perform(EventSpecWorkspace w, ExecutionEvent e) {
      Node n = node(e);
      if (n == null || !(n.has("source") || n.has("destination"))) return;
      IFile file = Files.fileAt(n.uri());
      if (file == null) return;
      String kind = n.has("source") ? "source" : "destination";
      boolean go =
          confirm(
              "Delete " + kind + " \u201c" + n.label() + "\u201d?",
              "Its file, "
                  + relative(w, file)
                  + ", is deleted. Event specs and sources that refer to it will show an error until"
                  + " you change them.",
              "Delete");
      if (!go) return;
      try {
        Files.deleteFile(file);
      } catch (Exception ex) {
        showError("Couldn't delete " + file.getName(), ex);
      }
      Workspaces.get().fireCatalogChanged(w.project());
    }
  }

  /**
   * Puts a source's or destination's file back as it was in the last commit. A file never committed
   * has nothing to go back to, so reverting it deletes it.
   */
  public static class Revert extends Handler {
    @Override
    void perform(EventSpecWorkspace w, ExecutionEvent e) {
      Node n = node(e);
      if (n == null || !(n.has("changed") || n.has("uncommitted"))) return;
      IFile file = Files.fileAt(n.uri());
      if (file == null) return;
      String kind = n.has("source") ? "source" : "destination";
      boolean uncommitted = n.has("uncommitted");
      boolean go =
          confirm(
              "Revert " + kind + " \u201c" + n.label() + "\u201d?",
              uncommitted
                  ? relative(w, file)
                      + " has never been committed, so there is no earlier version to go back to:"
                      + " reverting it deletes the file."
                  : relative(w, file)
                      + " goes back to how it was in the last commit. Its changes since, saved or"
                      + " not, are lost.",
              uncommitted ? "Delete" : "Revert");
      if (!go) return;
      try {
        if (uncommitted) Files.deleteFile(file);
        else Files.revertFile(file);
      } catch (Exception ex) {
        showError("Couldn't revert " + file.getName(), ex);
      }
      Workspaces.get().fireCatalogChanged(w.project());
    }
  }

  /** Shows the Event Spec view with the focus in its search box. */
  public static class SearchEvents extends AbstractHandler {
    @Override
    public Object execute(ExecutionEvent e) {
      try {
        var view =
            HandlerUtil.getActiveWorkbenchWindowChecked(e)
                .getActivePage()
                .showView(EventSpecView.ID);
        if (view instanceof EventSpecView v) v.focusSearch();
      } catch (Exception ex) {
        showError("Couldn't show the Event Spec view", ex);
      }
      return null;
    }
  }
}
