// Which projects have an Event Spec workspace, and where: the folder with the event-spec.yaml.
// It tells each project's language server about YAML files created, changed or deleted outside
// the editor, which the server answers with catalogChanged, and its listeners when the catalog or
// the files may have changed.
package io.eventspec.eclipse;

import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.Deque;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import org.eclipse.core.resources.IContainer;
import org.eclipse.core.resources.IFile;
import org.eclipse.core.resources.IProject;
import org.eclipse.core.resources.IResource;
import org.eclipse.core.resources.IResourceChangeEvent;
import org.eclipse.core.resources.IResourceChangeListener;
import org.eclipse.core.resources.IResourceDelta;
import org.eclipse.core.resources.ResourcesPlugin;
import org.eclipse.core.runtime.CoreException;
import org.eclipse.core.runtime.ListenerList;
import org.eclipse.lsp4e.LSPEclipseUtils;
import org.eclipse.lsp4j.FileChangeType;
import org.eclipse.lsp4j.FileEvent;
import org.eclipse.lsp4j.services.LanguageServer;

public final class Workspaces implements IResourceChangeListener {
  private static final Workspaces INSTANCE = new Workspaces();

  /** Told when a project's catalog, or its files, may have changed. */
  public interface Listener {
    void catalogChanged(IProject project);

    /** A file was saved, created or deleted, or an editor's text changed: its state may have. */
    default void filesChanged(IProject project) {}
  }

  // Folders a workspace isn't looked for in.
  private static final Set<String> SKIPPED =
      Set.of("node_modules", "target", "build", "dist", "bin", "out", "vendor");

  // How deep below the project's folder an event-spec.yaml is looked for.
  private static final int DEPTH = 3;

  private final Map<IProject, Optional<IContainer>> roots = new ConcurrentHashMap<>();
  private final Map<IProject, EventSpecWorkspace> workspaces = new ConcurrentHashMap<>();
  private final ListenerList<Listener> listeners = new ListenerList<>();

  private Workspaces() {}

  public static Workspaces get() {
    return INSTANCE;
  }

  /** The folder with the event-spec.yaml: the project's, or one below it. Null when none. */
  public IContainer root(IProject project) {
    if (project == null || !project.isAccessible()) return null;
    return roots.computeIfAbsent(project, p -> Optional.ofNullable(findRoot(p))).orElse(null);
  }

  private static IContainer findRoot(IProject project) {
    // Breadth first, so the shallowest event-spec.yaml wins.
    Deque<IContainer> queue = new ArrayDeque<>(List.of(project));
    while (!queue.isEmpty()) {
      IContainer c = queue.removeFirst();
      if (c.getFile(org.eclipse.core.runtime.IPath.fromOSString(Protocol.WORKSPACE_FILE))
          .exists()) {
        return c;
      }
      if (c.getFullPath().segmentCount() - project.getFullPath().segmentCount() >= DEPTH) continue;
      try {
        List<IContainer> children = new ArrayList<>();
        for (IResource r : c.members()) {
          String name = r.getName();
          if (r instanceof IContainer child
              && !name.startsWith(".")
              && !SKIPPED.contains(name)
              && !r.isDerived()) {
            children.add(child);
          }
        }
        children.sort(Comparator.comparing(IResource::getName));
        queue.addAll(children);
      } catch (CoreException e) {
        // A folder that can't be read has no workspace.
      }
    }
    return null;
  }

  /** The project's workspace, or null when it has no event-spec.yaml. */
  public EventSpecWorkspace of(IProject project) {
    if (root(project) == null) return null;
    return workspaces.computeIfAbsent(project, EventSpecWorkspace::new);
  }

  /** The workspace of the project res is in, when res is in its folder. */
  public EventSpecWorkspace ofResource(IResource res) {
    if (res == null) return null;
    IContainer root = root(res.getProject());
    if (root == null || !root.getFullPath().isPrefixOf(res.getFullPath())) return null;
    return of(res.getProject());
  }

  /** The open projects with an Event Spec workspace, by name. */
  public List<EventSpecWorkspace> all() {
    List<EventSpecWorkspace> all = new ArrayList<>();
    for (IProject p : ResourcesPlugin.getWorkspace().getRoot().getProjects()) {
      EventSpecWorkspace w = of(p);
      if (w != null) all.add(w);
    }
    all.sort(Comparator.comparing(w -> w.project().getName()));
    return all;
  }

  public void addListener(Listener l) {
    listeners.add(l);
  }

  public void removeListener(Listener l) {
    listeners.remove(l);
  }

  public void fireCatalogChanged(IProject project) {
    for (Listener l : listeners) l.catalogChanged(project);
  }

  public void fireFilesChanged(IProject project) {
    for (Listener l : listeners) l.filesChanged(project);
  }

  /** The server said its catalog may have changed. */
  void serverChanged(LanguageServer server) {
    for (EventSpecWorkspace w : workspaces.values()) {
      if (w.runs(server)) {
        w.forgetCatalog();
        fireCatalogChanged(w.project());
        return;
      }
    }
    workspaces.values().forEach(w -> fireCatalogChanged(w.project()));
  }

  @Override
  public void resourceChanged(IResourceChangeEvent event) {
    IResourceDelta delta = event.getDelta();
    if (delta == null) return;
    Map<IProject, List<FileEvent>> changes = new ConcurrentHashMap<>();
    Set<IProject> moved = new HashSet<>();
    try {
      delta.accept(d -> {
        IResource r = d.getResource();
        if (r instanceof IProject project) {
          // Opened, closed, added or removed: look for its workspace again.
          if ((d.getFlags() & IResourceDelta.OPEN) != 0
              || d.getKind() == IResourceDelta.ADDED
              || d.getKind() == IResourceDelta.REMOVED) {
            moved.add(project);
          }
          return true;
        }
        if (!(r instanceof IFile file)) return true;
        String ext = file.getFileExtension();
        if (!"yaml".equals(ext) && !"yml".equals(ext)) return false;
        IProject project = file.getProject();
        if (file.getName().equals(Protocol.WORKSPACE_FILE)
            && d.getKind() != IResourceDelta.CHANGED) {
          moved.add(project);
          return false;
        }
        if (d.getKind() == IResourceDelta.CHANGED && (d.getFlags() & IResourceDelta.CONTENT) == 0) {
          return false;
        }
        FileChangeType type =
            switch (d.getKind()) {
              case IResourceDelta.ADDED -> FileChangeType.Created;
              case IResourceDelta.REMOVED -> FileChangeType.Deleted;
              default -> FileChangeType.Changed;
            };
        var uri = LSPEclipseUtils.toUri(file);
        if (uri != null) {
          changes
              .computeIfAbsent(project, p -> new ArrayList<>())
              .add(new FileEvent(uri.toASCIIString(), type));
        }
        return false;
      });
    } catch (CoreException e) {
      Activator.log(e);
    }
    for (IProject project : moved) {
      // At once, so the next look for the workspace finds it.
      roots.remove(project);
      EventSpecWorkspace w = workspaces.remove(project);
      if (w != null) w.stop();
      changes.remove(project);
      fireCatalogChanged(project);
    }
    changes.forEach((project, events) -> {
      EventSpecWorkspace w = workspaces.get(project);
      if (w == null || root(project) == null) return;
      w.filesChanged(events);
      fireFilesChanged(project);
    });
  }

  /** Restarts every project's server, as after the preferences change. */
  public void restartAll() {
    roots.clear();
    for (EventSpecWorkspace w : workspaces.values()) {
      w.restart();
      fireCatalogChanged(w.project());
    }
  }

  /** Restarts the project's server, finding its workspace again. */
  public void restart(IProject project) {
    roots.remove(project);
    EventSpecWorkspace w = workspaces.get(project);
    if (w != null) w.restart();
    fireCatalogChanged(project);
  }
}
