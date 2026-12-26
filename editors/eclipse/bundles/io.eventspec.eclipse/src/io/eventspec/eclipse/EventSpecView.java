// The Event Spec view: Events, Sources and Destinations tabs, from the server's catalog, for one
// project's workspace at a time: the one of the file being edited or selected, or the one chosen
// in the view's menu.
package io.eventspec.eclipse;

import io.eventspec.eclipse.CatalogModel.FileStates;
import io.eventspec.eclipse.CatalogModel.Node;
import io.eventspec.eclipse.CatalogModel.NodeIcon;
import io.eventspec.eclipse.Protocol.Catalog;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import org.eclipse.core.resources.IFile;
import org.eclipse.core.resources.IProject;
import org.eclipse.core.resources.IResource;
import org.eclipse.core.runtime.Adapters;
import org.eclipse.core.runtime.jobs.Job;
import org.eclipse.jface.action.Action;
import org.eclipse.jface.action.IAction;
import org.eclipse.jface.action.IMenuManager;
import org.eclipse.jface.action.MenuManager;
import org.eclipse.jface.action.Separator;
import org.eclipse.jface.resource.JFaceResources;
import org.eclipse.jface.viewers.DelegatingStyledCellLabelProvider;
import org.eclipse.jface.viewers.DelegatingStyledCellLabelProvider.IStyledLabelProvider;
import org.eclipse.jface.viewers.ISelection;
import org.eclipse.jface.viewers.ISelectionChangedListener;
import org.eclipse.jface.viewers.ISelectionProvider;
import org.eclipse.jface.viewers.IStructuredSelection;
import org.eclipse.jface.viewers.ITreeContentProvider;
import org.eclipse.jface.viewers.LabelProvider;
import org.eclipse.jface.viewers.SelectionChangedEvent;
import org.eclipse.jface.viewers.StructuredSelection;
import org.eclipse.jface.viewers.StyledString;
import org.eclipse.jface.viewers.TreeViewer;
import org.eclipse.swt.SWT;
import org.eclipse.swt.custom.CTabFolder;
import org.eclipse.swt.custom.CTabItem;
import org.eclipse.swt.custom.StackLayout;
import org.eclipse.swt.graphics.Color;
import org.eclipse.swt.graphics.Image;
import org.eclipse.swt.layout.GridData;
import org.eclipse.swt.layout.GridLayout;
import org.eclipse.swt.widgets.Composite;
import org.eclipse.swt.widgets.Display;
import org.eclipse.swt.widgets.Label;
import org.eclipse.swt.widgets.Link;
import org.eclipse.swt.widgets.Text;
import org.eclipse.ui.IEditorPart;
import org.eclipse.ui.IFileEditorInput;
import org.eclipse.ui.ISelectionListener;
import org.eclipse.ui.ISharedImages;
import org.eclipse.ui.IWorkbenchPage;
import org.eclipse.ui.IWorkbenchPart;
import org.eclipse.ui.PlatformUI;
import org.eclipse.ui.dialogs.PreferencesUtil;
import org.eclipse.ui.handlers.IHandlerService;
import org.eclipse.ui.part.ViewPart;

public class EventSpecView extends ViewPart implements Workspaces.Listener {
  public static final String ID = "io.eventspec.eclipse.view";

  enum Tab {
    EVENTS("Events"),
    SOURCES("Sources"),
    DESTINATIONS("Destinations");

    final String title;

    Tab(String title) {
      this.title = title;
    }
  }

  private final List<TabPart> tabs = new ArrayList<>();
  private CTabFolder folder;
  private Label status;
  private Text search;
  private String filter = "";
  private EventSpecWorkspace workspace;
  private String error;
  private FileStates states = FileStates.NONE;
  private final Selections selection = new Selections();
  private final ISelectionListener follow = this::followSelection;
  private Runnable reload = this::reload;

  /** The view, when it's open. */
  public static EventSpecView find() {
    var window = PlatformUI.getWorkbench().getActiveWorkbenchWindow();
    IWorkbenchPage page = window == null ? null : window.getActivePage();
    return page == null ? null : (EventSpecView) page.findView(ID);
  }

  public EventSpecWorkspace workspace() {
    return workspace;
  }

  @Override
  public void createPartControl(Composite parent) {
    Composite root = new Composite(parent, SWT.NONE);
    var layout = new GridLayout(1, false);
    layout.marginWidth = layout.marginHeight = 0;
    layout.verticalSpacing = 2;
    root.setLayout(layout);

    folder = new CTabFolder(root, SWT.TOP | SWT.FLAT);
    folder.setLayoutData(new GridData(SWT.FILL, SWT.FILL, true, true));
    for (Tab tab : Tab.values()) tabs.add(new TabPart(tab));
    folder.setSelection(0);
    folder.addListener(SWT.Selection, e -> selection.changed());

    status = new Label(root, SWT.WRAP);
    status.setLayoutData(new GridData(SWT.FILL, SWT.BOTTOM, true, false));

    getSite().setSelectionProvider(selection);
    var menu = new MenuManager("#PopupMenu");
    menu.add(new Separator("additions"));
    for (TabPart t : tabs) {
      t.viewer.getTree().setMenu(menu.createContextMenu(t.viewer.getTree()));
    }
    getSite().registerContextMenu(menu, selection);

    IMenuManager viewMenu = getViewSite().getActionBars().getMenuManager();
    var projects = new MenuManager("Show Workspace of");
    projects.setRemoveAllWhenShown(true);
    projects.addMenuListener(this::fillProjects);
    projects.add(new Action("") {});
    viewMenu.add(projects);
    viewMenu.add(new Separator("additions"));

    Workspaces.get().addListener(this);
    getSite().getPage().addPostSelectionListener(follow);
    IEditorPart editor = getSite().getPage().getActiveEditor();
    if (editor != null) followSelection(editor, StructuredSelection.EMPTY);
    if (workspace == null) {
      List<EventSpecWorkspace> all = Workspaces.get().all();
      if (!all.isEmpty()) workspace = all.get(0);
    }
    reloadSoon(0);
  }

  private void fillProjects(IMenuManager menu) {
    List<EventSpecWorkspace> all = Workspaces.get().all();
    if (all.isEmpty()) {
      var none = new Action("No project has an event-spec.yaml") {};
      none.setEnabled(false);
      menu.add(none);
    }
    for (EventSpecWorkspace w : all) {
      var a =
          new Action(w.project().getName(), IAction.AS_RADIO_BUTTON) {
            @Override
            public void run() {
              show(w);
            }
          };
      a.setChecked(w == workspace);
      menu.add(a);
    }
  }

  /** Shows the workspace of the file being edited or selected. */
  private void followSelection(IWorkbenchPart part, ISelection sel) {
    if (part == this) return;
    IResource res = null;
    if (part instanceof IEditorPart editor
        && editor.getEditorInput() instanceof IFileEditorInput in) {
      res = in.getFile();
    } else if (sel instanceof IStructuredSelection s && !s.isEmpty()) {
      res = Adapters.adapt(s.getFirstElement(), IResource.class);
    }
    if (res == null) return;
    EventSpecWorkspace w = Workspaces.get().of(res.getProject());
    if (w != null && w != workspace) show(w);
  }

  public void show(EventSpecWorkspace w) {
    if (w == null || w == workspace) return;
    workspace = w;
    reloadSoon(0);
  }

  public void focusSearch() {
    folder.setSelection(0);
    selection.changed();
    search.setFocus();
  }

  @Override
  public void setFocus() {
    current().viewer.getControl().setFocus();
  }

  @Override
  public void catalogChanged(IProject project) {
    Display.getDefault()
        .asyncExec(() -> {
          if (folder.isDisposed()) return;
          if (workspace == null || !workspace.project().equals(project)) {
            // A project made or lost its workspace.
            if (workspace == null || Workspaces.get().of(workspace.project()) == null) {
              List<EventSpecWorkspace> all = Workspaces.get().all();
              workspace = all.isEmpty() ? null : all.get(0);
            } else {
              return;
            }
          }
          reloadSoon(150);
        });
  }

  @Override
  public void filesChanged(IProject project) {
    Display.getDefault()
        .asyncExec(() -> {
          if (!folder.isDisposed() && workspace != null && workspace.project().equals(project)) {
            reloadSoon(150);
          }
        });
  }

  private void reloadSoon(int delay) {
    Display d = folder.getDisplay();
    d.timerExec(-1, reload);
    if (delay <= 0) d.asyncExec(reload);
    else d.timerExec(delay, reload);
  }

  private void reload() {
    if (folder.isDisposed()) return;
    EventSpecWorkspace w = workspace;
    if (w == null || w.root() == null) {
      error = null;
      render();
      return;
    }
    setContentDescription(w.project().getName());
    Job.create(
            "Reading the Event Spec workspace",
            monitor -> {
              String err = null;
              try {
                Commands.await(w.refreshCatalog(), monitor);
              } catch (InterruptedException e) {
                return org.eclipse.core.runtime.Status.CANCEL_STATUS;
              } catch (Exception e) {
                err = Activator.messageOf(e);
              }
              FileStates s = Git.states(w.root());
              String message = err;
              Display.getDefault()
                  .asyncExec(() -> {
                    if (folder.isDisposed() || w != workspace) return;
                    error = message;
                    states = s;
                    render();
                  });
              return org.eclipse.core.runtime.Status.OK_STATUS;
            })
        .schedule();
  }

  private void render() {
    Catalog c = workspace == null ? null : workspace.catalog();
    if (workspace == null) setContentDescription("");
    for (TabPart t : tabs) {
      List<Node> nodes =
          error != null || c == null
              ? List.of()
              : switch (t.tab) {
                case EVENTS -> CatalogModel.eventNodes(c, filter, states);
                case SOURCES -> CatalogModel.sourceNodes(c, states);
                case DESTINATIONS -> CatalogModel.destinationNodes(c, states);
              };
      t.show(nodes);
    }
    String text;
    boolean bad = error != null;
    if (workspace == null) text = "";
    else if (error != null) text = error;
    else if (c == null) text = "";
    else {
      text = "Registry: " + CatalogModel.registryLabel(c.registry());
      if (c.registry() != null && c.registry().error() != null) {
        text += " \u2014 " + c.registry().error();
        bad = true;
      }
    }
    status.setText(text);
    status.setForeground(bad ? status.getDisplay().getSystemColor(SWT.COLOR_RED) : null);
    ((GridData) status.getLayoutData()).exclude = text.isEmpty();
    status.setVisible(!text.isEmpty());
    status.getParent().layout(true, true);
  }

  /** A tab's tree, which it selects, for tests. */
  TreeViewer select(Tab tab) {
    folder.setSelection(tab.ordinal());
    selection.changed();
    return tabs.get(tab.ordinal()).viewer;
  }

  private TabPart current() {
    int i = Math.max(folder.getSelectionIndex(), 0);
    return tabs.get(i);
  }

  private void open(Node node) {
    if (node.uri() == null || workspace == null) return;
    try {
      Files.openItem(workspace, node);
    } catch (Exception e) {
      Commands.showError("Couldn't open " + node.label(), e);
    }
  }

  private void runCommand(String id) {
    try {
      getSite().getService(IHandlerService.class).executeCommand(id, null);
    } catch (Exception e) {
      Commands.showError("Couldn't run it", e);
    }
  }

  private void newWizard(String wizard) {
    try {
      var service = getSite().getService(org.eclipse.ui.commands.ICommandService.class);
      var command = service.getCommand("org.eclipse.ui.newWizard");
      var params = java.util.Map.of("newWizardId", wizard);
      var parameterized =
          org.eclipse.core.commands.ParameterizedCommand.generateCommand(command, params);
      getSite().getService(IHandlerService.class).executeCommand(parameterized, null);
    } catch (Exception e) {
      Commands.showError("Couldn't open the wizard", e);
    }
  }

  @Override
  public void dispose() {
    Workspaces.get().removeListener(this);
    getSite().getPage().removePostSelectionListener(follow);
    if (folder != null && !folder.isDisposed()) folder.getDisplay().timerExec(-1, reload);
    super.dispose();
  }

  /** A tab: its tree, and the message shown when the tree is empty. */
  private final class TabPart {
    final Tab tab;
    final TreeViewer viewer;
    final Composite stack;
    final Link empty;

    TabPart(Tab tab) {
      this.tab = tab;
      Composite page = new Composite(folder, SWT.NONE);
      var layout = new GridLayout(1, false);
      layout.marginWidth = layout.marginHeight = 0;
      page.setLayout(layout);
      if (tab == Tab.EVENTS) {
        search = new Text(page, SWT.SEARCH | SWT.ICON_SEARCH | SWT.ICON_CANCEL);
        search.setMessage("Search: namespace/name or event name");
        search.setLayoutData(new GridData(SWT.FILL, SWT.TOP, true, false));
        search.addListener(
            SWT.Modify,
            e -> {
              filter = search.getText();
              render();
            });
      }
      stack = new Composite(page, SWT.NONE);
      stack.setLayoutData(new GridData(SWT.FILL, SWT.FILL, true, true));
      stack.setLayout(new StackLayout());
      viewer = new TreeViewer(stack, SWT.SINGLE | SWT.V_SCROLL | SWT.H_SCROLL);
      viewer.setContentProvider(new Content());
      viewer.setLabelProvider(new DelegatingStyledCellLabelProvider(new Labels()));
      viewer.setUseHashlookup(true);
      viewer.setComparer(
          new org.eclipse.jface.viewers.IElementComparer() {
            @Override
            public boolean equals(Object a, Object b) {
              return a instanceof Node x && b instanceof Node y
                  ? x.id().equals(y.id())
                  : a.equals(b);
            }

            @Override
            public int hashCode(Object o) {
              return o instanceof Node n ? n.id().hashCode() : o.hashCode();
            }
          });
      org.eclipse.jface.viewers.ColumnViewerToolTipSupport.enableFor(viewer);
      viewer.addOpenListener(e -> {
        if (e.getSelection() instanceof IStructuredSelection s
            && s.getFirstElement() instanceof Node n) {
          if (n.uri() != null) open(n);
          else viewer.setExpandedState(n, !viewer.getExpandedState(n));
        }
      });
      viewer.addSelectionChangedListener(e -> selection.changed());
      empty = new Link(stack, SWT.WRAP);
      empty.addListener(
          SWT.Selection,
          e -> {
            switch (e.text) {
              case "workspace" -> newWizard("io.eventspec.eclipse.newWorkspace");
              case "event" -> newWizard("io.eventspec.eclipse.newEvent");
              case "source" -> newWizard("io.eventspec.eclipse.newSource");
              case "destination" -> newWizard("io.eventspec.eclipse.newDestination");
              case "preferences" ->
                  PreferencesUtil.createPreferenceDialogOn(
                          getSite().getShell(), Servers.PREFERENCE_PAGE, null, null)
                      .open();
              case "restart" -> runCommand("io.eventspec.eclipse.restartServer");
              default -> {}
            }
          });
      CTabItem item = new CTabItem(folder, SWT.NONE);
      item.setText(tab.title);
      item.setControl(page);
    }

    void show(List<Node> nodes) {
      Object[] expanded = viewer.getExpandedElements();
      Set<String> open = new HashSet<>();
      for (Object o : expanded) if (o instanceof Node n) open.add(n.id());
      boolean first = viewer.getInput() == null;
      ISelection selected = viewer.getSelection();
      viewer.setInput(nodes);
      List<Node> toExpand = new ArrayList<>();
      collect(nodes, open, first, toExpand);
      viewer.setExpandedElements(toExpand.toArray());
      viewer.setSelection(selected);
      emptyText(nodes.isEmpty());
    }

    private void collect(List<Node> nodes, Set<String> open, boolean first, List<Node> out) {
      for (Node n : nodes) {
        if (open.contains(n.id())
            || (first && n.expanded())
            || (!filter.isBlank() && n.has("namespace"))) {
          out.add(n);
        }
        collect(n.children(), open, first, out);
      }
    }

    private void emptyText(boolean isEmpty) {
      String text;
      if (workspace == null) {
        text = "No project has an event-spec.yaml. <a href=\"workspace\">New Workspace</a>";
      } else if (error != null) {
        text =
            "The language server isn't running. <a href=\"preferences\">Preferences</a> \u00b7 <a"
                + " href=\"restart\">Restart</a>";
      } else if (tab == Tab.EVENTS && !filter.isBlank()) {
        text = "No event matches \u201c" + filter.replace("<", "&lt;") + "\u201d.";
      } else {
        String what = tab == Tab.EVENTS ? "event" : tab == Tab.SOURCES ? "source" : "destination";
        text =
            "No "
                + what
                + "s yet. <a href=\""
                + what
                + "\">New "
                + Character.toUpperCase(what.charAt(0))
                + what.substring(1)
                + "</a>";
      }
      empty.setText(text);
      var stackLayout = (StackLayout) stack.getLayout();
      stackLayout.topControl = isEmpty ? empty : viewer.getControl();
      stack.layout();
    }
  }

  private static final class Content implements ITreeContentProvider {
    @Override
    public Object[] getElements(Object input) {
      return input instanceof List<?> l ? l.toArray() : new Object[0];
    }

    @Override
    public Object[] getChildren(Object parent) {
      return parent instanceof Node n ? n.children().toArray() : new Object[0];
    }

    @Override
    public Object getParent(Object element) {
      return null;
    }

    @Override
    public boolean hasChildren(Object element) {
      return element instanceof Node n && !n.children().isEmpty();
    }
  }

  static Image iconOf(NodeIcon icon) {
    var shared = PlatformUI.getWorkbench().getSharedImages();
    return switch (icon) {
      case NAMESPACE -> shared.getImage(ISharedImages.IMG_OBJ_FOLDER);
      case EVENT -> Activator.image("event");
      case DRAFT -> Activator.image("draft");
      case ACTIVE -> Activator.image("active");
      case DEPRECATED, UNCALLED -> shared.getImage(ISharedImages.IMG_OBJS_WARN_TSK);
      case DELETED -> shared.getImage(ISharedImages.IMG_ETOOL_DELETE);
      case VERSION -> shared.getImage(ISharedImages.IMG_OBJ_FILE);
      case USAGE -> Activator.image("usage");
      case LOCATION -> shared.getImage(ISharedImages.IMG_OBJ_ELEMENT);
      case SOURCE -> Activator.image("source");
      case DESTINATION -> Activator.image("destination");
    };
  }

  private static final class Labels extends LabelProvider
      implements IStyledLabelProvider, org.eclipse.jface.viewers.IToolTipProvider {
    private static final StyledString.Styler WARNING =
        new StyledString.Styler() {
          @Override
          public void applyStyles(org.eclipse.swt.graphics.TextStyle style) {
            Color c = JFaceResources.getColorRegistry().get("ERROR_COLOR");
            style.foreground =
                c != null ? c : Display.getDefault().getSystemColor(SWT.COLOR_DARK_YELLOW);
          }
        };

    @Override
    public StyledString getStyledText(Object element) {
      if (!(element instanceof Node n)) return new StyledString(String.valueOf(element));
      var s = new StyledString(n.label(), n.warning() ? WARNING : null);
      List<String> notes = new ArrayList<>();
      if (!n.description().isEmpty()) notes.add(n.description());
      if (n.has("uncommitted")) notes.add("uncommitted");
      else if (n.has("changed")) notes.add("changed");
      if (!notes.isEmpty())
        s.append("  " + String.join(" \u00b7 ", notes), StyledString.DECORATIONS_STYLER);
      return s;
    }

    @Override
    public Image getImage(Object element) {
      return element instanceof Node n ? iconOf(n.icon()) : null;
    }

    @Override
    public String getToolTipText(Object element) {
      return element instanceof Node n ? n.tooltip() : null;
    }
  }

  /** The view's selection: the selected item of the tab shown. */
  private final class Selections implements ISelectionProvider {
    private final List<ISelectionChangedListener> listeners = new ArrayList<>();

    void changed() {
      var event = new SelectionChangedEvent(this, getSelection());
      for (var l : List.copyOf(listeners)) l.selectionChanged(event);
    }

    @Override
    public void addSelectionChangedListener(ISelectionChangedListener l) {
      listeners.add(l);
    }

    @Override
    public void removeSelectionChangedListener(ISelectionChangedListener l) {
      listeners.remove(l);
    }

    @Override
    public ISelection getSelection() {
      return tabs.isEmpty() ? StructuredSelection.EMPTY : current().viewer.getSelection();
    }

    @Override
    public void setSelection(ISelection s) {
      current().viewer.setSelection(s);
    }
  }

  /** The selected file, for commands that also take one from the Project Explorer. */
  static IFile fileOf(Node n) {
    return n == null ? null : Files.fileAt(n.uri());
  }
}
