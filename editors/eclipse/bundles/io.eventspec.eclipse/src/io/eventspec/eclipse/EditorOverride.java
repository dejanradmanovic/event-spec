// Makes the Event Spec editor the default for a workspace's files, and offers it in Open With,
// without claiming every YAML file: the files are told apart by where they are and what they
// hold, which a file name pattern can't do.
package io.eventspec.eclipse;

import java.util.Arrays;
import org.eclipse.core.runtime.content.IContentType;
import org.eclipse.ui.IEditorDescriptor;
import org.eclipse.ui.IEditorInput;
import org.eclipse.ui.IFileEditorInput;
import org.eclipse.ui.PlatformUI;
import org.eclipse.ui.ide.IEditorAssociationOverride;

public class EditorOverride implements IEditorAssociationOverride {
  private static IEditorDescriptor ours() {
    return PlatformUI.getWorkbench().getEditorRegistry().findEditor(EventSpecEditor.ID);
  }

  private static boolean isOurs(IEditorInput input) {
    return input instanceof IFileEditorInput f && Files.isWorkspaceFile(f.getFile());
  }

  @Override
  public IEditorDescriptor[] overrideEditors(
      IEditorInput input, IContentType contentType, IEditorDescriptor[] editors) {
    IEditorDescriptor ours = ours();
    if (ours == null || !isOurs(input) || Arrays.asList(editors).contains(ours)) return editors;
    IEditorDescriptor[] more = Arrays.copyOf(editors, editors.length + 1);
    more[editors.length] = ours;
    return more;
  }

  @Override
  public IEditorDescriptor[] overrideEditors(
      String fileName, IContentType contentType, IEditorDescriptor[] editors) {
    return editors;
  }

  @Override
  public IEditorDescriptor overrideDefaultEditor(
      IEditorInput input, IContentType contentType, IEditorDescriptor editor) {
    IEditorDescriptor ours = ours();
    return ours != null && isOurs(input) ? ours : editor;
  }

  @Override
  public IEditorDescriptor overrideDefaultEditor(
      String fileName, IContentType contentType, IEditorDescriptor editor) {
    return editor;
  }
}
