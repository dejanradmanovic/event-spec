// The editor's Form tab: it asks the server for the file's form when the file or the catalog
// changes, renders it, and applies the server's edits to the document as one undoable change.
package io.eventspec.eclipse;

import static io.eventspec.eclipse.Protocol.orEmpty;

import io.eventspec.eclipse.Protocol.Form;
import io.eventspec.eclipse.Protocol.FormAction;
import io.eventspec.eclipse.Protocol.FormChange;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import org.eclipse.core.resources.IFile;
import org.eclipse.core.resources.IProject;
import org.eclipse.jface.dialogs.IMessageProvider;
import org.eclipse.jface.text.BadLocationException;
import org.eclipse.jface.text.DocumentEvent;
import org.eclipse.jface.text.IDocument;
import org.eclipse.jface.text.IDocumentListener;
import org.eclipse.lsp4e.LSPEclipseUtils;
import org.eclipse.lsp4j.TextDocumentEdit;
import org.eclipse.lsp4j.TextEdit;
import org.eclipse.lsp4j.WorkspaceEdit;
import org.eclipse.swt.SWT;
import org.eclipse.swt.graphics.Point;
import org.eclipse.swt.layout.GridData;
import org.eclipse.swt.layout.GridLayout;
import org.eclipse.swt.widgets.Composite;
import org.eclipse.swt.widgets.Control;
import org.eclipse.swt.widgets.Display;
import org.eclipse.text.undo.DocumentUndoManagerRegistry;
import org.eclipse.text.undo.IDocumentUndoManager;
import org.eclipse.ui.forms.events.HyperlinkAdapter;
import org.eclipse.ui.forms.events.HyperlinkEvent;
import org.eclipse.ui.forms.widgets.FormToolkit;
import org.eclipse.ui.forms.widgets.ScrolledForm;

final class FormPage implements FormRenderer.Host, Workspaces.Listener {
  private final EventSpecEditor editor;
  private final FormToolkit toolkit;
  private final ScrolledForm form;
  private final FormRenderer renderer;
  private final Runnable refresh = this::refresh;
  private final IDocumentListener documentListener =
      new IDocumentListener() {
        @Override
        public void documentAboutToBeChanged(DocumentEvent event) {}

        @Override
        public void documentChanged(DocumentEvent event) {
          refreshSoon();
        }
      };
  private IDocument document;
  private boolean visible;
  private boolean stale = true;
  private int asked;
  // One edit at a time: each is computed from the text the one before it left.
  private CompletableFuture<?> editing = CompletableFuture.completedFuture(null);

  FormPage(EventSpecEditor editor, Composite parent) {
    this.editor = editor;
    toolkit = new FormToolkit(parent.getDisplay());
    form = toolkit.createScrolledForm(parent);
    toolkit.decorateFormHeading(form.getForm());
    renderer = new FormRenderer(toolkit, this);
  }

  Control control() {
    return form;
  }

  /** Listens to the document and the catalog, once the text editor has its document. */
  void connect() {
    document = editor.document();
    if (document != null) document.addDocumentListener(documentListener);
    Workspaces.get().addListener(this);
  }

  void setVisible(boolean visible) {
    this.visible = visible;
    if (visible && stale) refresh();
  }

  private IFile file() {
    return editor.file();
  }

  private EventSpecWorkspace workspace() {
    return Workspaces.get().ofResource(file());
  }

  @Override
  public void catalogChanged(IProject project) {
    if (project.equals(file().getProject())) Display.getDefault().asyncExec(this::refreshSoon);
  }

  private void refreshSoon() {
    if (form.isDisposed()) return;
    if (!visible) {
      stale = true;
      return;
    }
    form.getDisplay().timerExec(-1, refresh);
    form.getDisplay().timerExec(150, refresh);
  }

  private void refresh() {
    if (form.isDisposed()) return;
    stale = false;
    int asked = ++this.asked;
    EventSpecWorkspace w = workspace();
    if (w == null) {
      showError("This file isn't in an Event Spec workspace.");
      return;
    }
    w.form(Files.uri(file()))
        .whenComplete((f, err) ->
            Display.getDefault()
                .asyncExec(() -> {
                  if (form.isDisposed() || asked != this.asked) return;
                  if (err != null) showError(Activator.messageOf(err));
                  else show(f);
                }));
  }

  private void show(Form f) {
    Object[] focused = FormRenderer.focused(form.getDisplay().getFocusControl());
    Point origin = form.getOrigin();
    form.setRedraw(false);
    try {
      renderer.render(form, f);
      form.setOrigin(origin);
    } finally {
      form.setRedraw(true);
    }
    FormRenderer.refocus(form.getBody(), focused);
  }

  /** Why there is no form, with the way back to the text. */
  private void showError(String message) {
    for (Control c : form.getBody().getChildren()) c.dispose();
    form.getToolBarManager().removeAll();
    form.updateToolBar();
    form.setText(file().getName());
    form.setMessage(message, IMessageProvider.ERROR);
    Composite body = form.getBody();
    body.setLayout(new GridLayout(1, false));
    var link = toolkit.createHyperlink(body, "Open as Text", SWT.NONE);
    link.setLayoutData(new GridData(SWT.BEGINNING, SWT.TOP, false, false));
    link.addHyperlinkListener(
        new HyperlinkAdapter() {
          @Override
          public void linkActivated(HyperlinkEvent e) {
            openText(null);
          }
        });
    form.reflow(true);
  }

  /** Asks the server for the edit that makes changes, and applies it as an ordinary edit. */
  @Override
  public void edit(List<FormChange> changes) {
    EventSpecWorkspace w = workspace();
    if (w == null) return;
    String uri = Files.uri(file());
    editing =
        editing
            .exceptionally(e -> null)
            .thenCompose(v -> w.formEdit(uri, changes))
            .thenCompose(edit -> {
              var applied = new CompletableFuture<Void>();
              Display.getDefault()
                  .asyncExec(() -> {
                    try {
                      if (!form.isDisposed() && !apply(edit)) refresh();
                      applied.complete(null);
                    } catch (Throwable e) {
                      applied.completeExceptionally(e);
                    }
                  });
              return applied;
            })
            .whenComplete((v, err) -> {
              if (err == null) return;
              Display.getDefault()
                  .asyncExec(() -> {
                    // The form shows the file as it is.
                    if (!form.isDisposed()) refresh();
                    Commands.showError("Couldn't make the change", err);
                  });
            });
  }

  /**
   * Applies the server's edit of the file to its document, as one change, so undo takes it back in
   * one step. It reports whether the document changed.
   */
  boolean apply(WorkspaceEdit edit) throws BadLocationException {
    IDocument doc = editor.document();
    if (doc == null || edit == null) return false;
    IFile file = file();
    List<TextEdit> edits = new ArrayList<>();
    if (edit.getChanges() != null) {
      for (Map.Entry<String, List<TextEdit>> e : edit.getChanges().entrySet()) {
        if (file.equals(Files.fileAt(e.getKey()))) edits.addAll(e.getValue());
      }
    }
    for (var change : orEmpty(edit.getDocumentChanges())) {
      TextDocumentEdit te = change.isLeft() ? change.getLeft() : null;
      if (te != null && file.equals(Files.fileAt(te.getTextDocument().getUri()))) {
        // The server's edits are plain text edits, never snippets.
        for (var e : te.getEdits()) if (e.isLeft()) edits.add(e.getLeft());
      }
    }
    if (edits.isEmpty()) return false;
    IDocumentUndoManager undo = DocumentUndoManagerRegistry.getDocumentUndoManager(doc);
    if (undo != null) undo.beginCompoundChange();
    try {
      LSPEclipseUtils.applyEdits(doc, edits);
    } finally {
      if (undo != null) undo.endCompoundChange();
    }
    return true;
  }

  @Override
  public void run(FormAction action) {
    EventSpecWorkspace w = workspace();
    if (w == null) return;
    List<Object> args = orEmpty(action.arguments());
    if (Protocol.NEW_VERSION.equals(action.command())) {
      // New version asks which part to bump, and opens the new file in a form too.
      Commands.newVersion(w, Map.of("file", Files.uri(file())), file().getName(), true);
      return;
    }
    Commands.run(
        "Running " + action.title(), () -> w.execute(action.command(), args.toArray()), null);
  }

  @Override
  public void openText(Integer line) {
    editor.showLine(line);
  }

  void dispose() {
    Workspaces.get().removeListener(this);
    if (document != null) document.removeDocumentListener(documentListener);
    if (!form.isDisposed()) form.getDisplay().timerExec(-1, refresh);
    toolkit.dispose();
  }
}
