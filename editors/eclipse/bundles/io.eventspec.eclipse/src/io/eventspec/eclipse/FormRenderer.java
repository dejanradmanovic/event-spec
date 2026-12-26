// Renders the server's form description with Eclipse Forms. It is generic: every form, for every
// kind of file and provider, comes from the same few controls, chosen by each field's type.
package io.eventspec.eclipse;

import static io.eventspec.eclipse.Protocol.normalizePath;
import static io.eventspec.eclipse.Protocol.orEmpty;

import com.google.gson.Gson;
import io.eventspec.eclipse.FormValues.Parsed;
import io.eventspec.eclipse.Protocol.Finding;
import io.eventspec.eclipse.Protocol.Form;
import io.eventspec.eclipse.Protocol.FormAction;
import io.eventspec.eclipse.Protocol.FormChange;
import io.eventspec.eclipse.Protocol.FormField;
import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Supplier;
import org.eclipse.jface.action.Action;
import org.eclipse.jface.dialogs.IMessageProvider;
import org.eclipse.jface.resource.JFaceResources;
import org.eclipse.swt.SWT;
import org.eclipse.swt.events.FocusAdapter;
import org.eclipse.swt.events.FocusEvent;
import org.eclipse.swt.layout.GridData;
import org.eclipse.swt.layout.GridLayout;
import org.eclipse.swt.widgets.Button;
import org.eclipse.swt.widgets.Combo;
import org.eclipse.swt.widgets.Composite;
import org.eclipse.swt.widgets.Control;
import org.eclipse.swt.widgets.Label;
import org.eclipse.swt.widgets.Text;
import org.eclipse.ui.ISharedImages;
import org.eclipse.ui.PlatformUI;
import org.eclipse.ui.forms.events.ExpansionAdapter;
import org.eclipse.ui.forms.events.ExpansionEvent;
import org.eclipse.ui.forms.events.HyperlinkAdapter;
import org.eclipse.ui.forms.events.HyperlinkEvent;
import org.eclipse.ui.forms.widgets.FormToolkit;
import org.eclipse.ui.forms.widgets.ImageHyperlink;
import org.eclipse.ui.forms.widgets.ScrolledForm;
import org.eclipse.ui.forms.widgets.Section;

public final class FormRenderer {
  /** What the form's controls do. */
  public interface Host {
    void edit(List<FormChange> changes);

    void run(FormAction action);

    /** Opens the file as text, at line (1-based) when given. */
    void openText(Integer line);
  }

  /** The data key that identifies a control across renders, to keep the focus where it was. */
  public static final String KEY = "eventSpec.formKey";

  private static final Gson GSON = new Gson();
  private static final int COLUMNS = 3;

  private final FormToolkit toolkit;
  private final Host host;

  /** Which groups the user opened or closed, by path, kept across renders. */
  private final Map<String, Boolean> expanded = new HashMap<>();

  // The changes sent since the last render: a combo box can report one change more than once.
  private final Set<String> sent = new HashSet<>();
  private boolean disabled;
  // While the old controls go, a control losing the focus mustn't send its text.
  private boolean rendering;
  private ScrolledForm form;

  public FormRenderer(FormToolkit toolkit, Host host) {
    this.toolkit = toolkit;
    this.host = host;
  }

  public static String keyOf(List<Object> path, String part) {
    return part + ":" + GSON.toJson(path);
  }

  /** Replaces what form shows with f. */
  public void render(ScrolledForm form, Form f) {
    this.form = form;
    disabled = f.readOnly();
    sent.clear();
    rendering = true;
    try {
      for (Control c : form.getBody().getChildren()) c.dispose();
    } finally {
      rendering = false;
    }
    form.getMessageManager().removeAllMessages();

    String uri = orEmpty(f.uri());
    String name =
        URLDecoder.decode(uri.substring(uri.lastIndexOf('/') + 1), StandardCharsets.UTF_8);
    form.setText(name + (orEmpty(f.kind()).isEmpty() ? "" : " \u2014 " + f.kind()));
    var bar = form.getToolBarManager();
    bar.removeAll();
    for (FormAction a : orEmpty(f.actions())) {
      bar.add(
          new Action(a.title()) {
            @Override
            public void run() {
              host.run(a);
            }
          });
    }
    bar.add(
        new Action("Open as Text") {
          @Override
          public void run() {
            host.openText(null);
          }
        });
    form.updateToolBar();
    if (f.readOnly()) {
      form.setMessage(
          orEmpty(f.readOnlyReason()).isEmpty() ? "This file is read-only." : f.readOnlyReason(),
          IMessageProvider.INFORMATION);
    } else {
      form.setMessage(null, IMessageProvider.NONE);
    }

    Composite body = form.getBody();
    body.setLayout(grid());
    findings(body, f.findings());
    for (FormField field : orEmpty(f.fields())) field(body, field, false);
    form.reflow(true);
  }

  private static GridLayout grid() {
    var layout = new GridLayout(COLUMNS, false);
    layout.horizontalSpacing = 8;
    layout.verticalSpacing = 6;
    return layout;
  }

  private static GridData span(int columns) {
    var data = new GridData(SWT.FILL, SWT.TOP, true, false, columns, 1);
    data.widthHint = 200;
    return data;
  }

  private void findings(Composite parent, List<Finding> findings) {
    for (Finding f : orEmpty(findings)) {
      String image =
          switch (orEmpty(f.severity())) {
            case "error" -> ISharedImages.IMG_OBJS_ERROR_TSK;
            case "warning" -> ISharedImages.IMG_OBJS_WARN_TSK;
            default -> ISharedImages.IMG_OBJS_INFO_TSK;
          };
      Label icon = toolkit.createLabel(parent, "");
      icon.setImage(PlatformUI.getWorkbench().getSharedImages().getImage(image));
      icon.setLayoutData(new GridData(SWT.END, SWT.TOP, false, false));
      Integer line = f.line();
      if (line != null && line > 0) {
        var link = toolkit.createHyperlink(parent, orEmpty(f.message()), SWT.WRAP);
        link.addHyperlinkListener(
            new HyperlinkAdapter() {
              @Override
              public void linkActivated(HyperlinkEvent e) {
                host.openText(line);
              }
            });
        link.setLayoutData(span(COLUMNS - 1));
      } else {
        toolkit
            .createLabel(parent, orEmpty(f.message()), SWT.WRAP)
            .setLayoutData(span(COLUMNS - 1));
      }
    }
  }

  private void description(Composite parent, String text) {
    if (text == null || text.isBlank()) return;
    toolkit.createLabel(parent, "");
    Label label = toolkit.createLabel(parent, text, SWT.WRAP);
    label.setForeground(
        JFaceResources.getColorRegistry()
            .get(org.eclipse.jface.preference.JFacePreferences.DECORATIONS_COLOR));
    label.setLayoutData(span(COLUMNS - 1));
  }

  private void field(Composite parent, FormField f, boolean removable) {
    List<Object> path = normalizePath(f.path());
    boolean canRemove = removable || (f.set() && !f.required() && !f.readOnly());
    String title = f.title() + (f.required() ? " *" : "");

    if (f.unknown()) {
      label(parent, title);
      Label value = toolkit.createLabel(parent, FormValues.display(f.value()), SWT.WRAP);
      value.setFont(JFaceResources.getTextFont());
      value.setLayoutData(span(1));
      removeButton(parent, path, f.title(), canRemove);
      description(parent, "The schema doesn't describe this setting.");
      findings(parent, f.findings());
      return;
    }

    if (!f.isContainer()) {
      label(parent, title);
      control(parent, f, path).setLayoutData(span(1));
      removeButton(parent, path, f.title(), canRemove);
      description(parent, f.description());
      findings(parent, f.findings());
      return;
    }

    String id = keyOf(path, "group");
    int count = FormValues.countFindings(f);
    // A setting's object is open; a list item or map entry is collapsed unless it has findings.
    boolean open = expanded.getOrDefault(id, !removable || count > 0);
    var heading = new StringBuilder(title);
    String summary = FormValues.summary(f);
    if (!summary.isEmpty()) heading.append(" \u2014 ").append(summary);
    if (count > 0)
      heading.append(" (").append(count).append(count == 1 ? " finding)" : " findings)");

    Section section =
        toolkit.createSection(
            parent, Section.TWISTIE | (open ? Section.EXPANDED : 0) | Section.CLIENT_INDENT);
    section.setText(heading.toString());
    section.setLayoutData(span(COLUMNS));
    section.addExpansionListener(
        new ExpansionAdapter() {
          @Override
          public void expansionStateChanged(ExpansionEvent e) {
            expanded.put(id, e.getState());
            form.reflow(true);
          }
        });
    Composite client = toolkit.createComposite(section);
    client.setLayout(grid());
    section.setClient(client);
    description(client, f.description());
    if (canRemove && !disabled) {
      toolkit.createLabel(client, "");
      var remove = toolkit.createHyperlink(client, "Remove " + f.title(), SWT.NONE);
      remove.setData(KEY, keyOf(path, "remove"));
      remove.addHyperlinkListener(
          new HyperlinkAdapter() {
            @Override
            public void linkActivated(HyperlinkEvent e) {
              host.edit(List.of(new FormChange(path, null)));
            }
          });
      remove.setLayoutData(span(COLUMNS - 1));
    }
    findings(client, f.findings());
    if (f.kind().equals("object")) {
      for (FormField c : orEmpty(f.fields())) field(client, c, false);
    } else {
      boolean isMap = f.kind().equals("map");
      List<FormField> children = isMap ? orEmpty(f.entries()) : orEmpty(f.items());
      for (FormField c : children) {
        if (c.isContainer()) {
          field(client, c, true);
          continue;
        }
        List<Object> cpath = normalizePath(c.path());
        label(client, isMap ? orEmpty(c.key()) : "");
        control(client, c, cpath).setLayoutData(span(1));
        removeButton(client, cpath, isMap ? c.key() : "item " + c.label(), true);
        findings(client, c.findings());
      }
      if (!f.readOnly() && !disabled) adder(client, f, path);
    }
    toolkit.paintBordersFor(client);
  }

  private void label(Composite parent, String text) {
    Label label = toolkit.createLabel(parent, text.isEmpty() ? "" : text + ":");
    label.setLayoutData(new GridData(SWT.BEGINNING, SWT.CENTER, false, false));
  }

  private void removeButton(Composite parent, List<Object> path, String what, boolean show) {
    if (!show || disabled) {
      toolkit.createLabel(parent, "");
      return;
    }
    ImageHyperlink remove = toolkit.createImageHyperlink(parent, SWT.NONE);
    remove.setImage(
        PlatformUI.getWorkbench().getSharedImages().getImage(ISharedImages.IMG_ETOOL_DELETE));
    remove.setToolTipText("Remove " + what);
    remove.setData(KEY, keyOf(path, "remove"));
    remove.addHyperlinkListener(
        new HyperlinkAdapter() {
          @Override
          public void linkActivated(HyperlinkEvent e) {
            host.edit(List.of(new FormChange(path, null)));
          }
        });
  }

  /** The text field or combo box for a text, number, enum or boolean field. */
  private Control control(Composite parent, FormField f, List<Object> path) {
    boolean off = disabled || f.readOnly();
    String current = FormValues.display(f.value());
    String key = keyOf(path, "value");
    List<String> choices =
        switch (f.kind()) {
          case "enum" -> orEmpty(f.choices());
          case "boolean" -> List.of("true", "false");
          default -> null;
        };

    if (choices != null && !(f.allowOther() || (f.reference() && f.kind().equals("boolean")))) {
      List<String> items = new ArrayList<>();
      items.add(f.required() ? "Choose\u2026" : "(not set)");
      items.addAll(choices);
      if (!current.isEmpty() && !choices.contains(current)) items.add(current);
      Combo combo = new Combo(parent, SWT.READ_ONLY | SWT.DROP_DOWN);
      toolkit.adapt(combo, true, false);
      combo.setItems(items.toArray(String[]::new));
      combo.select(current.isEmpty() ? 0 : Math.max(items.indexOf(current), 0));
      combo.setEnabled(!off);
      combo.setData(KEY, key);
      combo.addListener(
          SWT.Selection,
          e -> {
            int i = combo.getSelectionIndex();
            commit(f, path, i <= 0 ? "" : combo.getItem(i), combo);
          });
      return combo;
    }

    if (choices != null) {
      // Any listed value, or another typed in: a custom provider, a glob, a ${VAR} reference.
      Combo combo = new Combo(parent, SWT.DROP_DOWN);
      toolkit.adapt(combo, true, false);
      combo.setItems(choices.toArray(String[]::new));
      combo.setText(current);
      combo.setEnabled(!off);
      combo.setData(KEY, key);
      combo.addListener(SWT.Selection, e -> commit(f, path, combo.getText(), combo));
      combo.addListener(SWT.DefaultSelection, e -> commit(f, path, combo.getText(), combo));
      combo.addFocusListener(
          new FocusAdapter() {
            @Override
            public void focusLost(FocusEvent e) {
              commit(f, path, combo.getText(), combo);
            }
          });
      return combo;
    }

    Text text = toolkit.createText(parent, current, SWT.SINGLE);
    text.setEditable(!off);
    text.setEnabled(!off);
    text.setData(KEY, key);
    if (f.secret()) text.setMessage("${VAR}");
    else if (f.reference()) text.setMessage("A value or ${VAR}");
    text.addListener(SWT.DefaultSelection, e -> commit(f, path, text.getText(), text));
    text.addFocusListener(
        new FocusAdapter() {
          @Override
          public void focusLost(FocusEvent e) {
            commit(f, path, text.getText(), text);
          }
        });
    return text;
  }

  /** Sends the value raw parses to, or shows why it can't. */
  private void commit(FormField f, List<Object> path, String raw, Control at) {
    if (rendering || at.isDisposed() || disabled || f.readOnly()) return;
    String key = keyOf(path, "value");
    switch (FormValues.parse(f, raw)) {
      case Parsed.Error err ->
          form.getMessageManager().addMessage(key, err.message(), null, IMessageProvider.ERROR, at);
      case Parsed.Value v -> {
        form.getMessageManager().removeMessage(key, at);
        if (FormValues.unchanged(f, v.value())) return;
        if (!sent.add(key + "=" + GSON.toJson(v.value()))) return;
        host.edit(List.of(new FormChange(path, v.value())));
      }
    }
  }

  /** The row that adds a list item or map entry. */
  private void adder(Composite parent, FormField f, List<Object> path) {
    FormField template = f.template();
    boolean isMap = f.kind().equals("map");
    boolean scalarItem = !isMap && template != null && !template.isContainer();
    int size = orEmpty(f.items()).size();
    if (!isMap && !scalarItem) {
      toolkit.createLabel(parent, "");
      Button add = toolkit.createButton(parent, "Add Item", SWT.PUSH);
      add.setData(KEY, keyOf(path, "add"));
      add.addListener(
          SWT.Selection,
          e ->
              host.edit(
                  List.of(new FormChange(append(path, size), FormValues.initialValue(template)))));
      toolkit.createLabel(parent, "");
      return;
    }
    Set<String> taken = new LinkedHashSet<>();
    if (isMap) orEmpty(f.entries()).forEach(e -> taken.add(e.key()));
    else orEmpty(f.items()).forEach(i -> taken.add(FormValues.display(i.value())));
    List<String> offered =
        (isMap
                ? orEmpty(f.keys())
                : template == null ? List.<String>of() : orEmpty(template.choices()))
            .stream().filter(o -> !taken.contains(o)).toList();

    toolkit.createLabel(parent, "");
    Control input;
    Supplier<String> text;
    if (!offered.isEmpty()) {
      // What the workspace has, or any other value typed in.
      Combo combo = new Combo(parent, SWT.DROP_DOWN);
      toolkit.adapt(combo, true, false);
      combo.setItems(offered.toArray(String[]::new));
      input = combo;
      text = combo::getText;
    } else {
      Text field = toolkit.createText(parent, "", SWT.SINGLE);
      field.setMessage(isMap ? "New key" : "New item");
      input = field;
      text = field::getText;
    }
    input.setData(KEY, keyOf(path, "add"));
    input.setLayoutData(span(1));
    Runnable add =
        () -> {
          String raw = text.get().trim();
          if (raw.isEmpty()) return;
          String key = keyOf(path, "add");
          if (isMap) {
            if (taken.contains(raw)) {
              form.getMessageManager()
                  .addMessage(key, raw + " is already there.", null, IMessageProvider.ERROR, input);
              return;
            }
            host.edit(
                List.of(new FormChange(append(path, raw), FormValues.initialValue(template))));
            return;
          }
          switch (FormValues.parse(template, raw)) {
            case Parsed.Error err ->
                form.getMessageManager()
                    .addMessage(key, err.message(), null, IMessageProvider.ERROR, input);
            case Parsed.Value v ->
                host.edit(List.of(new FormChange(append(path, size), v.value())));
          }
        };
    input.addListener(SWT.DefaultSelection, e -> add.run());
    Button button = toolkit.createButton(parent, "Add", SWT.PUSH);
    button.addListener(SWT.Selection, e -> add.run());
  }

  private static List<Object> append(List<Object> path, Object part) {
    List<Object> p = new ArrayList<>(path);
    p.add(part);
    return p;
  }

  /** The focused control's key and caret, before a render. */
  public static Object[] focused(Control focus) {
    if (focus == null || focus.isDisposed() || !(focus.getData(KEY) instanceof String key)) {
      return null;
    }
    int caret =
        focus instanceof Text t
            ? t.getCaretPosition()
            : focus instanceof Combo c ? c.getSelection().x : -1;
    return new Object[] {key, caret};
  }

  /** Focuses the control that had the focus before the render. */
  public static void refocus(Composite root, Object[] focused) {
    if (focused == null) return;
    Control target = find(root, (String) focused[0]);
    if (target == null) return;
    target.setFocus();
    int caret = (int) focused[1];
    if (caret < 0) return;
    if (target instanceof Text t) t.setSelection(Math.min(caret, t.getCharCount()));
    else if (target instanceof Combo c) {
      int at = Math.min(caret, c.getText().length());
      c.setSelection(new org.eclipse.swt.graphics.Point(at, at));
    }
  }

  private static Control find(Composite root, String key) {
    for (Control c : root.getChildren()) {
      if (key.equals(c.getData(KEY))) return c;
      if (c instanceof Composite comp) {
        Control found = find(comp, key);
        if (found != null) return found;
      }
    }
    return null;
  }
}
