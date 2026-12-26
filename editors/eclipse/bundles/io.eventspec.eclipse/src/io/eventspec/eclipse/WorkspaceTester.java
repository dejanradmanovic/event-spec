// Tests whether a resource is in an Event Spec workspace, for plugin.xml's expressions: the
// language server runs only on YAML files there, and the menus show their commands only there.
package io.eventspec.eclipse;

import org.eclipse.core.expressions.PropertyTester;
import org.eclipse.core.resources.IFile;
import org.eclipse.core.resources.IResource;
import org.eclipse.core.runtime.Adapters;

public class WorkspaceTester extends PropertyTester {
  @Override
  public boolean test(Object receiver, String property, Object[] args, Object expected) {
    // Whether any open project has a workspace, for Project ▸ Event Spec.
    if (property.equals("hasWorkspaces")) return !Workspaces.get().all().isEmpty();
    IResource res = Adapters.adapt(receiver, IResource.class);
    if (res == null) return false;
    return switch (property) {
      // In the folder of a workspace.
      case "inWorkspace" -> Workspaces.get().ofResource(res) != null;
      // A project, or a folder in one, that has no workspace yet.
      case "canMakeWorkspace" ->
          res.getProject() != null && Workspaces.get().root(res.getProject()) == null;
      // A file the form editor describes.
      case "isWorkspaceFile" -> res instanceof IFile f && Files.isWorkspaceFile(f);
      // An event spec version file.
      case "isVersionFile" -> res instanceof IFile f && Files.isVersionFile(f);
      default -> false;
    };
  }
}
