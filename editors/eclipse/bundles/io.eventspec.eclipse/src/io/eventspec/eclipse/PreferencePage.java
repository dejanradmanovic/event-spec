// Window ▸ Preferences ▸ Event Spec: the event-spec executable the language server runs.
package io.eventspec.eclipse;

import org.eclipse.jface.preference.FieldEditorPreferencePage;
import org.eclipse.jface.preference.FileFieldEditor;
import org.eclipse.swt.SWT;
import org.eclipse.swt.layout.GridData;
import org.eclipse.swt.widgets.Label;
import org.eclipse.ui.IWorkbench;
import org.eclipse.ui.IWorkbenchPreferencePage;

public class PreferencePage extends FieldEditorPreferencePage implements IWorkbenchPreferencePage {
  public PreferencePage() {
    super(GRID);
    setPreferenceStore(Activator.getDefault().getPreferenceStore());
    setDescription(
        "Event Spec runs \u201cevent-spec lsp\u201d, from the event-spec CLI, for each project with"
            + " an event-spec.yaml.");
  }

  @Override
  protected void createFieldEditors() {
    var path =
        new FileFieldEditor(
            Activator.PREF_SERVER_PATH, "&Executable:", true, getFieldEditorParent());
    path.setEmptyStringAllowed(true);
    addField(path);
    var hint = new Label(getFieldEditorParent(), SWT.WRAP);
    hint.setText("Leave it empty to use \u201cevent-spec\u201d on PATH.");
    var data = new GridData(SWT.FILL, SWT.TOP, true, false, 3, 1);
    data.widthHint = 300;
    hint.setLayoutData(data);
  }

  @Override
  public void init(IWorkbench workbench) {}

  @Override
  public boolean performOk() {
    String before = Servers.command();
    boolean ok = super.performOk();
    // The servers running use the executable they started with.
    if (ok && !before.equals(Servers.command())) Workspaces.get().restartAll();
    return ok;
  }
}
