// File ▸ New ▸ Event Spec: a workspace, an event, a source and a destination. The workspace runs
// `event-spec init`; the others run the server's scaffolding commands.
package io.eventspec.eclipse;

import static io.eventspec.eclipse.Protocol.orEmpty;

import io.eventspec.eclipse.Protocol.Choices;
import java.io.File;
import java.io.IOException;
import java.lang.reflect.InvocationTargetException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.concurrent.TimeUnit;
import java.util.regex.Pattern;
import org.eclipse.core.resources.IFile;
import org.eclipse.core.resources.IProject;
import org.eclipse.core.resources.IResource;
import org.eclipse.core.resources.ResourcesPlugin;
import org.eclipse.core.runtime.Adapters;
import org.eclipse.core.runtime.IPath;
import org.eclipse.core.runtime.IProgressMonitor;
import org.eclipse.jface.viewers.IStructuredSelection;
import org.eclipse.jface.wizard.Wizard;
import org.eclipse.jface.wizard.WizardPage;
import org.eclipse.swt.SWT;
import org.eclipse.swt.custom.BusyIndicator;
import org.eclipse.swt.layout.GridData;
import org.eclipse.swt.layout.GridLayout;
import org.eclipse.swt.widgets.Combo;
import org.eclipse.swt.widgets.Composite;
import org.eclipse.swt.widgets.Control;
import org.eclipse.swt.widgets.Label;
import org.eclipse.swt.widgets.Text;
import org.eclipse.ui.INewWizard;
import org.eclipse.ui.IWorkbench;
import org.eclipse.ui.PlatformUI;

public final class Wizards {
  private Wizards() {}

  private static final Pattern EVENT_REF =
      Pattern.compile("^[a-z0-9_-]+/[a-z0-9_-]+$", Pattern.CASE_INSENSITIVE);

  static final Map<String, String> REGISTRY_DESCRIPTIONS =
      Map.of(
          "local", "In this repository",
          "git", "In a tracking plan repository, read through git",
          "server", "On an event-spec registry server");

  private static IProject selectedProject(IStructuredSelection selection) {
    if (selection != null) {
      for (Object o : selection) {
        IResource r = Adapters.adapt(o, IResource.class);
        if (r != null && r.getProject() != null) return r.getProject();
      }
    }
    var window = PlatformUI.getWorkbench().getActiveWorkbenchWindow();
    var editor = window == null ? null : window.getActivePage().getActiveEditor();
    if (editor != null && editor.getEditorInput().getAdapter(IFile.class) instanceof IFile f) {
      return f.getProject();
    }
    return null;
  }

  private static Combo combo(Composite parent, String label, List<String> items, int style) {
    new Label(parent, SWT.NONE).setText(label);
    Combo combo = new Combo(parent, style | SWT.DROP_DOWN);
    combo.setItems(items.toArray(String[]::new));
    if (!items.isEmpty()) combo.select(0);
    combo.setLayoutData(new GridData(SWT.FILL, SWT.CENTER, true, false));
    return combo;
  }

  private static Text text(Composite parent, String label, String value, String hint) {
    new Label(parent, SWT.NONE).setText(label);
    Text text = new Text(parent, SWT.BORDER | SWT.SINGLE);
    text.setText(value);
    if (hint != null) text.setMessage(hint);
    text.setLayoutData(new GridData(SWT.FILL, SWT.CENTER, true, false));
    return text;
  }

  // ── Event, source and destination ─────────────────────────────────────────────────────

  /** A wizard that runs a scaffolding command in one of the workspaces. */
  abstract static class ScaffoldWizard extends Wizard implements INewWizard {
    final List<EventSpecWorkspace> workspaces = new ArrayList<>();
    EventSpecWorkspace preferred;

    @Override
    public void init(IWorkbench workbench, IStructuredSelection selection) {
      workspaces.addAll(Workspaces.get().all());
      IProject project = selectedProject(selection);
      preferred = project == null ? null : Workspaces.get().of(project);
      if (preferred == null) {
        EventSpecView view = EventSpecView.find();
        if (view != null) preferred = view.workspace();
      }
      if (preferred == null && !workspaces.isEmpty()) preferred = workspaces.get(0);
      setNeedsProgressMonitor(true);
    }

    abstract String command();

    abstract Map<String, String> args(ScaffoldPage page);

    abstract void addFields(ScaffoldPage page, Composite parent, Choices choices);

    abstract String validate(ScaffoldPage page);

    @Override
    public boolean performFinish() {
      ScaffoldPage page = (ScaffoldPage) getPages()[0];
      EventSpecWorkspace w = page.workspace();
      Map<String, String> args = args(page);
      IFile[] made = new IFile[1];
      try {
        getContainer()
            .run(
                true,
                true,
                monitor -> {
                  monitor.beginTask(getWindowTitle(), IProgressMonitor.UNKNOWN);
                  try {
                    made[0] = Commands.await(w.scaffold(command(), args), monitor);
                  } catch (InterruptedException e) {
                    throw e;
                  } catch (Exception e) {
                    throw new InvocationTargetException(e);
                  }
                });
      } catch (InvocationTargetException e) {
        page.setErrorMessage(Activator.messageOf(e.getCause()));
        return false;
      } catch (InterruptedException e) {
        return false;
      }
      Commands.open(made[0], false);
      return true;
    }
  }

  /** The page of a scaffolding wizard: the project, when there are several, and its fields. */
  static final class ScaffoldPage extends WizardPage {
    private final ScaffoldWizard wizard;
    private Combo project;
    private Composite fields;
    private Composite container;
    final Map<String, Control> controls = new java.util.HashMap<>();

    ScaffoldPage(ScaffoldWizard wizard, String title, String description) {
      super("main", title, null);
      this.wizard = wizard;
      setDescription(description);
    }

    EventSpecWorkspace workspace() {
      if (project == null) return wizard.preferred;
      int i = project.getSelectionIndex();
      return i < 0 ? null : wizard.workspaces.get(i);
    }

    String value(String name) {
      return switch (controls.get(name)) {
        case Text t -> t.getText().trim();
        case Combo c -> c.getText().trim();
        case null, default -> "";
      };
    }

    @Override
    public void createControl(Composite parent) {
      container = new Composite(parent, SWT.NONE);
      container.setLayout(new GridLayout(1, false));
      setControl(container);
      if (wizard.workspaces.isEmpty()) {
        new Label(container, SWT.WRAP)
            .setText(
                "No project has an event-spec.yaml: make one with File \u25b8 New \u25b8 Event Spec"
                    + " Workspace first.");
        setPageComplete(false);
        return;
      }
      if (wizard.workspaces.size() > 1) {
        Composite top = new Composite(container, SWT.NONE);
        top.setLayout(new GridLayout(2, false));
        top.setLayoutData(new GridData(SWT.FILL, SWT.TOP, true, false));
        project =
            combo(
                top,
                "&Project:",
                wizard.workspaces.stream().map(w -> w.project().getName()).toList(),
                SWT.READ_ONLY);
        project.select(Math.max(wizard.workspaces.indexOf(wizard.preferred), 0));
        project.addListener(SWT.Selection, e -> buildFields());
      }
      buildFields();
    }

    /** The fields, with the choices of the chosen project's server. */
    private void buildFields() {
      if (fields != null) fields.dispose();
      controls.clear();
      fields = new Composite(container, SWT.NONE);
      fields.setLayout(new GridLayout(2, false));
      fields.setLayoutData(new GridData(SWT.FILL, SWT.FILL, true, true));
      EventSpecWorkspace w = workspace();
      Choices[] choices = {null};
      BusyIndicator.showWhile(
          container.getDisplay(),
          () -> {
            try {
              choices[0] = w.choices().get(15, TimeUnit.SECONDS);
            } catch (Exception e) {
              setErrorMessage(Activator.messageOf(e));
            }
          });
      Choices c = choices[0] != null ? choices[0] : new Choices(null, null, null, null, null, null);
      wizard.addFields(this, fields, c);
      container.layout(true, true);
      check();
    }

    void check() {
      String problem = workspace() == null ? "Choose a project." : wizard.validate(this);
      setErrorMessage(problem);
      setPageComplete(problem == null);
    }

    Text addText(Composite parent, String name, String label, String hint) {
      Text t = text(parent, label, "", hint);
      t.addListener(SWT.Modify, e -> check());
      controls.put(name, t);
      return t;
    }

    Combo addCombo(Composite parent, String name, String label, List<String> items) {
      Combo c = combo(parent, label, items, SWT.READ_ONLY);
      controls.put(name, c);
      return c;
    }

    void hint(Composite parent, String text) {
      new Label(parent, SWT.NONE);
      Label l = new Label(parent, SWT.WRAP);
      l.setText(text);
      l.setLayoutData(new GridData(SWT.FILL, SWT.TOP, true, false));
    }
  }

  public static class NewEventWizard extends ScaffoldWizard {
    public NewEventWizard() {
      setWindowTitle("New Event");
    }

    @Override
    public void addPages() {
      addPage(new ScaffoldPage(this, "Event", "An event spec, as its first version, a draft."));
    }

    @Override
    String command() {
      return Protocol.NEW_EVENT;
    }

    @Override
    void addFields(ScaffoldPage page, Composite parent, Choices choices) {
      page.addText(parent, "event", "&Event:", "namespace/name");
      page.hint(parent, "Such as checkout/order_placed");
      List<String> types = orEmpty(choices.eventTypes());
      page.addCombo(parent, "type", "&Type:", types.isEmpty() ? List.of("track") : types);
    }

    @Override
    String validate(ScaffoldPage page) {
      return EVENT_REF.matcher(page.value("event")).matches() ? null : "Enter namespace/name.";
    }

    @Override
    Map<String, String> args(ScaffoldPage page) {
      return Map.of("event", page.value("event"), "type", page.value("type"));
    }
  }

  /** A name and one of the server's choices, for a new source or destination. */
  abstract static class NamedWizard extends ScaffoldWizard {
    private final String example;
    private final String choiceLabel;

    NamedWizard(String title, String example, String choiceLabel) {
      setWindowTitle(title);
      this.example = example;
      this.choiceLabel = choiceLabel;
    }

    abstract List<String> choices(Choices c);

    abstract String choiceKey();

    @Override
    void addFields(ScaffoldPage page, Composite parent, Choices choices) {
      page.addText(parent, "name", "&Name:", example);
      page.addCombo(parent, "choice", choiceLabel, choices(choices));
    }

    @Override
    String validate(ScaffoldPage page) {
      if (page.value("name").isEmpty()) return "Enter a name.";
      if (page.value("choice").isEmpty()) return "The language server offers no choices.";
      return null;
    }

    @Override
    Map<String, String> args(ScaffoldPage page) {
      return Map.of("name", page.value("name"), choiceKey(), page.value("choice"));
    }
  }

  public static class NewSourceWizard extends NamedWizard {
    public NewSourceWizard() {
      super("New Source", "web-app", "&Language:");
    }

    @Override
    public void addPages() {
      addPage(new ScaffoldPage(this, "Source", "An app or service that sends events."));
    }

    @Override
    String command() {
      return Protocol.NEW_SOURCE;
    }

    @Override
    List<String> choices(Choices c) {
      return orEmpty(c.languages());
    }

    @Override
    String choiceKey() {
      return "language";
    }
  }

  public static class NewDestinationWizard extends NamedWizard {
    public NewDestinationWizard() {
      super("New Destination", "amplitude-prod", "&Provider:");
    }

    @Override
    public void addPages() {
      addPage(
          new ScaffoldPage(this, "Destination", "Where events are sent: an analytics provider."));
    }

    @Override
    String command() {
      return Protocol.NEW_DESTINATION;
    }

    @Override
    List<String> choices(Choices c) {
      return orEmpty(c.providers());
    }

    @Override
    String choiceKey() {
      return "provider";
    }
  }

  // ── Workspace ────────────────────────────────────────────────────────────────────────

  /** Makes an event-spec.yaml in a project that has none, with `event-spec init`. */
  public static class NewWorkspaceWizard extends Wizard implements INewWizard {
    private final List<IProject> projects = new ArrayList<>();
    private IProject preferred;
    private WorkspacePage page;

    public NewWorkspaceWizard() {
      setWindowTitle("New Event Spec Workspace");
      setNeedsProgressMonitor(true);
    }

    @Override
    public void init(IWorkbench workbench, IStructuredSelection selection) {
      for (IProject p : ResourcesPlugin.getWorkspace().getRoot().getProjects()) {
        if (p.isAccessible() && Workspaces.get().root(p) == null) projects.add(p);
      }
      projects.sort(java.util.Comparator.comparing(IProject::getName));
      preferred = selectedProject(selection);
      if (!projects.contains(preferred)) preferred = projects.isEmpty() ? null : projects.get(0);
    }

    @Override
    public void addPages() {
      page = new WorkspacePage();
      addPage(page);
    }

    @Override
    public boolean performFinish() {
      IProject project = page.project();
      List<String> command = new ArrayList<>();
      File exe = Servers.find();
      if (exe == null) {
        page.setErrorMessage(Servers.missingMessage());
        return false;
      }
      command.add(exe.getPath());
      command.add("init");
      if (!page.name().isEmpty()) command.add(page.name());
      command.add("--registry");
      command.add(page.registry());
      if (page.registry().equals("git")) {
        command.add("--remote");
        command.add(page.remote());
      }
      if (page.registry().equals("server")) {
        command.add("--url");
        command.add(page.url());
      }
      try {
        getContainer()
            .run(
                true,
                false,
                monitor -> {
                  try {
                    init(command, project.getLocation().toFile());
                    project.refreshLocal(IResource.DEPTH_ONE, monitor);
                  } catch (Exception e) {
                    throw new InvocationTargetException(e);
                  }
                });
      } catch (InvocationTargetException e) {
        page.setErrorMessage(Activator.messageOf(e.getCause()));
        return false;
      } catch (InterruptedException e) {
        return false;
      }
      Workspaces.get().restart(project);
      IFile file = project.getFile(IPath.fromOSString(Protocol.WORKSPACE_FILE));
      Commands.open(file, true);
      try {
        var window = PlatformUI.getWorkbench().getActiveWorkbenchWindow();
        if (window.getActivePage().showView(EventSpecView.ID) instanceof EventSpecView v) {
          v.show(Workspaces.get().of(project));
        }
      } catch (Exception e) {
        Activator.log(e);
      }
      return true;
    }

    private static void init(List<String> command, File folder)
        throws IOException, InterruptedException {
      Process p = new ProcessBuilder(command).directory(folder).redirectErrorStream(true).start();
      p.getOutputStream().close();
      String out = new String(p.getInputStream().readAllBytes(), StandardCharsets.UTF_8).trim();
      if (!p.waitFor(60, TimeUnit.SECONDS)) {
        p.destroyForcibly();
        throw new IOException("event-spec init didn't finish.");
      }
      if (p.exitValue() != 0)
        throw new IOException(out.isEmpty() ? "event-spec init failed." : out);
    }

    private final class WorkspacePage extends WizardPage {
      private Combo project;
      private Text name;
      private Combo registry;
      private Text remote;
      private Text url;
      private final List<String> modes = List.of("local", "git", "server");

      WorkspacePage() {
        super("workspace", "Event Spec Workspace", null);
        setDescription("An event-spec.yaml, which makes the project an Event Spec workspace.");
      }

      IProject project() {
        int i = project.getSelectionIndex();
        return i < 0 ? null : projects.get(i);
      }

      String name() {
        return name.getText().trim();
      }

      String registry() {
        return modes.get(Math.max(registry.getSelectionIndex(), 0));
      }

      String remote() {
        return remote.getText().trim();
      }

      String url() {
        return url.getText().trim();
      }

      @Override
      public void createControl(Composite parent) {
        Composite c = new Composite(parent, SWT.NONE);
        c.setLayout(new GridLayout(2, false));
        setControl(c);
        if (projects.isEmpty()) {
          new Label(c, SWT.WRAP)
              .setText("Every open project has an event-spec.yaml already, or there is none open.");
          setPageComplete(false);
          return;
        }
        project =
            combo(c, "&Project:", projects.stream().map(IProject::getName).toList(), SWT.READ_ONLY);
        project.select(Math.max(projects.indexOf(preferred), 0));
        name = text(c, "&Name:", project().getName(), null);
        project.addListener(SWT.Selection, e -> name.setText(project().getName()));
        registry =
            combo(
                c,
                "&Event specs:",
                modes.stream().map(m -> m + " \u2014 " + REGISTRY_DESCRIPTIONS.get(m)).toList(),
                SWT.READ_ONLY);
        remote = text(c, "Git &remote:", "", "git@github.com:acme/tracking-plan.git");
        url = text(c, "Server &URL:", "", "https://registry.acme.dev");
        registry.addListener(SWT.Selection, e -> update());
        remote.addListener(SWT.Modify, e -> update());
        url.addListener(SWT.Modify, e -> update());
        update();
      }

      private void update() {
        boolean git = registry().equals("git");
        boolean server = registry().equals("server");
        for (Text t : new Text[] {remote, url}) {
          boolean show = t == remote ? git : server;
          t.setVisible(show);
          ((GridData) t.getLayoutData()).exclude = !show;
          Control label = t.getParent().getChildren()[indexOf(t) - 1];
          label.setVisible(show);
          if (label.getLayoutData() == null) label.setLayoutData(new GridData());
          ((GridData) label.getLayoutData()).exclude = !show;
        }
        remote.getParent().layout(true);
        String problem =
            git && remote().isEmpty()
                ? "Enter the git remote."
                : server && url().isEmpty() ? "Enter the server's URL." : null;
        setErrorMessage(problem);
        setPageComplete(problem == null);
      }

      private int indexOf(Control c) {
        Control[] all = c.getParent().getChildren();
        for (int i = 0; i < all.length; i++) if (all[i] == c) return i;
        return -1;
      }
    }
  }
}
