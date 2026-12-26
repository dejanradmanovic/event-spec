// The dialog New Version asks which part of the version to bump in.
package io.eventspec.eclipse;

import java.util.List;
import java.util.Map;
import org.eclipse.jface.dialogs.Dialog;
import org.eclipse.swt.SWT;
import org.eclipse.swt.layout.GridData;
import org.eclipse.swt.layout.GridLayout;
import org.eclipse.swt.widgets.Button;
import org.eclipse.swt.widgets.Composite;
import org.eclipse.swt.widgets.Control;
import org.eclipse.swt.widgets.Label;
import org.eclipse.swt.widgets.Shell;

public final class Dialogs {
  private Dialogs() {}

  static final Map<String, String> BUMP_DESCRIPTIONS =
      Map.of(
          "major", "A breaking change, such as a removed or retyped property",
          "minor", "A compatible addition, such as a new optional property",
          "patch", "A fix that changes no property, such as a description");

  public static class NewVersionDialog extends Dialog {
    private final String what;
    private final List<String> bumps;
    private String bump;

    public NewVersionDialog(Shell parent, String what, List<String> bumps) {
      super(parent);
      this.what = what;
      this.bumps = bumps.isEmpty() ? List.of("major", "minor", "patch") : bumps;
      this.bump = this.bumps.contains("minor") ? "minor" : this.bumps.get(0);
    }

    public String bump() {
      return bump;
    }

    @Override
    protected void configureShell(Shell shell) {
      super.configureShell(shell);
      shell.setText("New Version");
    }

    @Override
    protected Control createDialogArea(Composite parent) {
      Composite area = (Composite) super.createDialogArea(parent);
      area.setLayout(new GridLayout(1, false));
      new Label(area, SWT.WRAP)
          .setText("The next version of " + what + ". Which part of the version?");
      for (String b : bumps) {
        Button radio = new Button(area, SWT.RADIO);
        radio.setText(b);
        radio.setSelection(b.equals(bump));
        radio.addListener(
            SWT.Selection,
            e -> {
              if (radio.getSelection()) bump = b;
            });
        String description = BUMP_DESCRIPTIONS.get(b);
        if (description != null) {
          Label label = new Label(area, SWT.WRAP);
          label.setText(description);
          var data = new GridData(SWT.FILL, SWT.TOP, true, false);
          data.horizontalIndent = 20;
          label.setLayoutData(data);
        }
      }
      return area;
    }
  }
}
