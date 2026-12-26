// The Event Spec editor: a Form tab and a Source tab, like the plugin manifest editor. The Form
// tab renders the server's form description of the file; the Source tab is the platform's
// generic text editor, with the language server's diagnostics, completion and hover. Both edit
// one document, so undo, redo and saving work the same on either.
package io.eventspec.eclipse;

import org.eclipse.core.resources.IFile;
import org.eclipse.core.resources.IMarker;
import org.eclipse.core.runtime.CoreException;
import org.eclipse.core.runtime.IConfigurationElement;
import org.eclipse.core.runtime.IProgressMonitor;
import org.eclipse.core.runtime.Platform;
import org.eclipse.jface.text.IDocument;
import org.eclipse.ui.IEditorInput;
import org.eclipse.ui.IEditorPart;
import org.eclipse.ui.IEditorSite;
import org.eclipse.ui.IFileEditorInput;
import org.eclipse.ui.PartInitException;
import org.eclipse.ui.editors.text.TextEditor;
import org.eclipse.ui.ide.IDE;
import org.eclipse.ui.ide.IGotoMarker;
import org.eclipse.ui.part.MultiPageEditorPart;
import org.eclipse.ui.texteditor.ITextEditor;

public class EventSpecEditor extends MultiPageEditorPart implements IGotoMarker {
  public static final String ID = "io.eventspec.eclipse.editor";

  private ITextEditor text;
  private FormPage form;
  private int formIndex = -1;
  private int sourceIndex = -1;

  @Override
  public void init(IEditorSite site, IEditorInput input) throws PartInitException {
    if (!(input instanceof IFileEditorInput)) {
      throw new PartInitException("The Event Spec editor opens files in the workspace.");
    }
    super.init(site, input);
    setPartName(input.getName());
  }

  public IFile file() {
    return ((IFileEditorInput) getEditorInput()).getFile();
  }

  FormPage formPage() {
    return form;
  }

  public ITextEditor textEditor() {
    return text;
  }

  public IDocument document() {
    return text == null ? null : text.getDocumentProvider().getDocument(getEditorInput());
  }

  @Override
  protected void createPages() {
    text = createTextEditor();
    form = new FormPage(this, getContainer());
    formIndex = addPage(form.control());
    setPageText(formIndex, "Form");
    try {
      sourceIndex = addPage(text, getEditorInput());
    } catch (PartInitException e) {
      Activator.log(e);
      return;
    }
    setPageText(sourceIndex, "Source");
    form.connect();
    // As in the Project Explorer: the file opens as text, and the views open its form.
    setActivePage(sourceIndex);
  }

  /** The platform's generic editor, which TM4E and LSP4E extend; else the plain text editor. */
  private static ITextEditor createTextEditor() {
    for (IConfigurationElement e :
        Platform.getExtensionRegistry().getConfigurationElementsFor("org.eclipse.ui.editors")) {
      if (Files.GENERIC_EDITOR.equals(e.getAttribute("id"))) {
        try {
          if (e.createExecutableExtension("class") instanceof ITextEditor t) return t;
        } catch (CoreException ex) {
          Activator.log(ex);
        }
      }
    }
    return new TextEditor();
  }

  @Override
  protected void pageChange(int newPageIndex) {
    super.pageChange(newPageIndex);
    if (form != null) form.setVisible(newPageIndex == formIndex);
  }

  public void showForm() {
    if (formIndex >= 0) setActivePage(formIndex);
  }

  public void showSource() {
    if (sourceIndex >= 0) setActivePage(sourceIndex);
  }

  /** Shows the Source tab at line, 1-based. */
  public void showLine(Integer line) {
    showSource();
    if (text != null && line != null && line > 0) Files.reveal(text, line);
  }

  public boolean isFormShown() {
    return getActivePage() == formIndex;
  }

  @Override
  public void doSave(IProgressMonitor monitor) {
    if (text != null) text.doSave(monitor);
  }

  @Override
  public void doSaveAs() {}

  @Override
  public boolean isSaveAsAllowed() {
    return false;
  }

  @Override
  public void gotoMarker(IMarker marker) {
    showSource();
    if (text != null) IDE.gotoMarker(text, marker);
  }

  @Override
  public <T> T getAdapter(Class<T> adapter) {
    if (adapter == ITextEditor.class) return adapter.cast(text);
    if (adapter == IGotoMarker.class) return adapter.cast(this);
    if (text != null && adapter != IEditorPart.class) {
      T a = text.getAdapter(adapter);
      if (a != null) return a;
    }
    return super.getAdapter(adapter);
  }

  @Override
  public void dispose() {
    if (form != null) form.dispose();
    super.dispose();
  }
}
