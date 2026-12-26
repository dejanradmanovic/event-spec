package io.eventspec.eclipse;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotNull;

import io.eventspec.eclipse.Protocol.Form;
import io.eventspec.eclipse.Protocol.FormAction;
import io.eventspec.eclipse.Protocol.FormChange;
import java.util.ArrayList;
import java.util.List;
import org.eclipse.swt.SWT;
import org.eclipse.swt.widgets.Combo;
import org.eclipse.swt.widgets.Composite;
import org.eclipse.swt.widgets.Control;
import org.eclipse.swt.widgets.Display;
import org.eclipse.swt.widgets.Shell;
import org.eclipse.swt.widgets.Text;
import org.eclipse.ui.forms.widgets.FormToolkit;
import org.eclipse.ui.forms.widgets.ScrolledForm;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;

public class FormRendererTest {
  private static final Form FORM =
      new Form(
          "file:///shop/destinations/amp.yaml",
          "destination",
          false,
          null,
          null,
          List.of(
              Fields.of("name", "text").label("Name").required().value("amp").build(),
              Fields.of("provider", "enum")
                  .label("Provider")
                  .required()
                  .choices("amplitude", "posthog")
                  .allowOther()
                  .value("amplitude")
                  .build(),
              Fields.of("config", "object")
                  .label("Config")
                  .value(null)
                  .fields(
                      Fields.of("batch_size", "number")
                          .path("config", "batch_size")
                          .value(50.0)
                          .build(),
                      Fields.of("api_key", "text")
                          .path("config", "api_key")
                          .secret()
                          .value("${KEY}")
                          .build())
                  .build()),
          null);

  private Shell shell;
  private FormToolkit toolkit;
  private final List<FormChange> edits = new ArrayList<>();

  private final FormRenderer.Host host =
      new FormRenderer.Host() {
        @Override
        public void edit(List<FormChange> changes) {
          edits.addAll(changes);
        }

        @Override
        public void run(FormAction action) {}

        @Override
        public void openText(Integer line) {}
      };

  @Before
  public void setUp() {
    Display.getDefault()
        .syncExec(() -> {
          shell = new Shell(Display.getDefault());
          toolkit = new FormToolkit(Display.getDefault());
        });
  }

  @After
  public void tearDown() {
    Display.getDefault()
        .syncExec(() -> {
          toolkit.dispose();
          shell.dispose();
        });
  }

  private interface UiTest {
    void run(ScrolledForm form);
  }

  private void render(Form f, UiTest test) {
    Display.getDefault()
        .syncExec(() -> {
          ScrolledForm form = toolkit.createScrolledForm(shell);
          new FormRenderer(toolkit, host).render(form, f);
          test.run(form);
        });
  }

  @SuppressWarnings("unchecked")
  private static <T extends Control> T byKey(Composite root, List<Object> path) {
    String key = FormRenderer.keyOf(path, "value");
    T found = find(root, key);
    assertNotNull("no control for " + key, found);
    return found;
  }

  @SuppressWarnings("unchecked")
  private static <T extends Control> T find(Composite root, String key) {
    for (Control c : root.getChildren()) {
      if (key.equals(c.getData(FormRenderer.KEY))) return (T) c;
      if (c instanceof Composite comp) {
        T found = find(comp, key);
        if (found != null) return found;
      }
    }
    return null;
  }

  @Test
  public void aComboBoxSendsAChangeOnce() {
    render(
        FORM,
        form -> {
          Combo combo = byKey(form.getBody(), List.of("provider"));
          combo.setText("segment");
          // A typed value is reported when Enter is pressed and again when the focus leaves.
          combo.notifyListeners(SWT.DefaultSelection, null);
          combo.notifyListeners(SWT.FocusOut, null);
        });
    assertEquals(List.of(new FormChange(List.of("provider"), "segment")), edits);
  }

  @Test
  public void aNumberIsCheckedBeforeItIsSent() {
    render(
        FORM,
        form -> {
          Text field = byKey(form.getBody(), List.of("config", "batch_size"));
          assertEquals("50", field.getText());
          field.setText("fifty");
          field.notifyListeners(SWT.DefaultSelection, null);
          assertEquals(List.of(), edits);
          field.setText("100");
          field.notifyListeners(SWT.DefaultSelection, null);
        });
    assertEquals(List.of(new FormChange(List.of("config", "batch_size"), 100L)), edits);
  }

  @Test
  public void aSecretTakesOnlyAReference() {
    render(
        FORM,
        form -> {
          Text field = byKey(form.getBody(), List.of("config", "api_key"));
          field.setText("sk-live-123");
          field.notifyListeners(SWT.DefaultSelection, null);
        });
    assertEquals(List.of(), edits);
  }

  @Test
  public void aReadOnlyFormChangesNothing() {
    Form readOnly =
        new Form(FORM.uri(), FORM.kind(), true, "Published.", null, FORM.fields(), null);
    render(
        readOnly,
        form -> {
          Text field = byKey(form.getBody(), List.of("name"));
          assertFalse(field.isEnabled());
          field.setText("other");
          field.notifyListeners(SWT.DefaultSelection, null);
        });
    assertEquals(List.of(), edits);
  }
}
