// The editor's actions: the Source tab's editing actions, and on the Form tab undo and redo,
// which take back the form's changes to the file as they do the text's.
package io.eventspec.eclipse;

import org.eclipse.jface.action.IAction;
import org.eclipse.ui.IActionBars;
import org.eclipse.ui.IEditorPart;
import org.eclipse.ui.actions.ActionFactory;
import org.eclipse.ui.part.MultiPageEditorActionBarContributor;
import org.eclipse.ui.texteditor.ITextEditor;
import org.eclipse.ui.texteditor.ITextEditorActionConstants;

public class EditorContributor extends MultiPageEditorActionBarContributor {
  private EventSpecEditor editor;

  private static final String[] TEXT_ACTIONS = {
    ActionFactory.CUT.getId(),
    ActionFactory.COPY.getId(),
    ActionFactory.PASTE.getId(),
    ActionFactory.DELETE.getId(),
    ActionFactory.SELECT_ALL.getId(),
    ActionFactory.FIND.getId(),
  };

  @Override
  public void setActiveEditor(IEditorPart part) {
    editor = part instanceof EventSpecEditor e ? e : null;
    super.setActiveEditor(part);
  }

  @Override
  public void setActivePage(IEditorPart page) {
    IActionBars bars = getActionBars();
    if (bars == null) return;
    ITextEditor text = editor == null ? null : editor.textEditor();
    // An editor being made shows its first page before it's the active one, while this still
    // has the last active editor, which may be closed: its setActiveEditor follows.
    if (page instanceof ITextEditor && page != text) return;
    if (text != null && text.getDocumentProvider() == null) text = null;
    bars.setGlobalActionHandler(
        ActionFactory.UNDO.getId(), action(text, ITextEditorActionConstants.UNDO));
    bars.setGlobalActionHandler(
        ActionFactory.REDO.getId(), action(text, ITextEditorActionConstants.REDO));
    // On the Form tab, the form's fields cut, copy and paste their own text.
    boolean source = page instanceof ITextEditor;
    for (String id : TEXT_ACTIONS) {
      bars.setGlobalActionHandler(id, source ? action(text, id) : null);
    }
    bars.updateActionBars();
  }

  private static IAction action(ITextEditor text, String id) {
    return text == null ? null : text.getAction(id);
  }
}
