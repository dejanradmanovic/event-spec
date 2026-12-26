package io.eventspec.eclipse;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertNotEquals;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertTrue;
import static org.junit.Assume.assumeTrue;

import io.eventspec.eclipse.Protocol.Catalog;
import io.eventspec.eclipse.Protocol.Form;
import io.eventspec.eclipse.Protocol.FormChange;
import io.eventspec.eclipse.Protocol.FormField;
import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Path;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;
import org.eclipse.core.resources.IFile;
import org.eclipse.core.resources.IProject;
import org.eclipse.core.resources.IResource;
import org.eclipse.core.resources.ResourcesPlugin;
import org.eclipse.core.runtime.IPath;
import org.eclipse.jface.viewers.StructuredSelection;
import org.eclipse.swt.SWT;
import org.eclipse.swt.widgets.Display;
import org.eclipse.swt.widgets.Menu;
import org.eclipse.swt.widgets.MenuItem;
import org.eclipse.ui.PlatformUI;
import org.eclipse.ui.ide.IDE;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;

/**
 * Runs the plugin against the real language server: EVENT_SPEC, the path of an event-spec
 * executable, or event-spec on PATH. Skipped when there is neither.
 */
public class ServerIntegrationTest {
  private IProject project;
  private IProject other;
  private EventSpecWorkspace w;

  @Before
  public void setUp() throws Exception {
    String server = System.getenv("EVENT_SPEC");
    Activator.getDefault()
        .getPreferenceStore()
        .setValue(Activator.PREF_SERVER_PATH, server == null ? "" : server);
    assumeTrue("no event-spec to run: set EVENT_SPEC", Servers.find() != null);

    project = ResourcesPlugin.getWorkspace().getRoot().getProject("shop");
    project.create(null);
    project.open(null);
    Path data = Path.of(System.getProperty("eventspec.testData"));
    Path target = project.getLocation().toFile().toPath();
    try (var files = java.nio.file.Files.walk(data)) {
      for (Path p : files.toList()) {
        Path to = target.resolve(data.relativize(p).toString());
        if (java.nio.file.Files.isDirectory(p)) java.nio.file.Files.createDirectories(to);
        else java.nio.file.Files.copy(p, to);
      }
    }
    project.refreshLocal(IResource.DEPTH_INFINITE, null);

    // A project without a workspace, which LSP4E also lists as a workspace folder.
    other = ResourcesPlugin.getWorkspace().getRoot().getProject("aaa-other");
    other.create(null);
    other.open(null);
    other.getFile("ci.yaml").create(new ByteArrayInputStream("on: push\n".getBytes()), true, null);

    w = Workspaces.get().of(project);
    assertNotNull(w);
  }

  @After
  public void tearDown() throws Exception {
    Display.getDefault()
        .syncExec(() ->
            PlatformUI.getWorkbench()
                .getActiveWorkbenchWindow()
                .getActivePage()
                .closeAllEditors(false));
    if (w != null) w.stop();
    if (project != null && project.exists()) project.delete(true, true, null);
    if (other != null && other.exists()) other.delete(true, true, null);
    Activator.getDefault().getPreferenceStore().setValue(Activator.PREF_SERVER_PATH, "");
  }

  private IFile file(String path) {
    return project.getFile(IPath.fromOSString(path));
  }

  private static <T> T get(java.util.concurrent.CompletableFuture<T> f) throws Exception {
    return f.get(30, TimeUnit.SECONDS);
  }

  @Test
  public void listsTheWorkspace() throws Exception {
    assertEquals(project, Workspaces.get().root(project));
    assertEquals(null, Workspaces.get().of(other));
    Catalog c = get(w.refreshCatalog());
    // The server works on this project, not the first one LSP4E lists.
    assertEquals("local", c.registry().mode());
    assertEquals(List.of("shop/order_placed"), c.events().stream().map(e -> e.id()).toList());
    assertEquals(List.of("web"), c.sources().stream().map(s -> s.name()).toList());
    assertEquals(List.of("amplitude"), c.destinations().stream().map(d -> d.provider()).toList());
    // The URIs the server gives are the workspace's files.
    assertEquals(file("sources/web.yaml"), Files.fileAt(c.sources().get(0).uri()));
    assertEquals(
        "order_placed",
        CatalogModel.eventNodes(c, "", CatalogModel.FileStates.NONE)
            .get(0)
            .children()
            .get(0)
            .label());
  }

  @Test
  public void eachProjectHasItsOwnServer() throws Exception {
    // A second workspace, in a folder below its project, that LSP4E lists before this one.
    IProject two = ResourcesPlugin.getWorkspace().getRoot().getProject("aaa-two");
    two.create(null);
    two.open(null);
    try {
      var folder = two.getFolder("analytics");
      folder.create(true, true, null);
      folder.getFolder("sources").create(true, true, null);
      folder.getFile("event-spec.yaml").create(stream("version: 1\nworkspace: two\n"), true, null);
      folder
          .getFile("sources/ios.yaml")
          .create(stream("name: ios\nlanguage: swift\nevents: []\n"), true, null);
      EventSpecWorkspace w2 = Workspaces.get().of(two);
      assertNotNull(w2);
      assertEquals(folder, w2.root());

      assertEquals(
          List.of("ios"), get(w2.refreshCatalog()).sources().stream().map(s -> s.name()).toList());
      assertEquals(
          List.of("web"), get(w.refreshCatalog()).sources().stream().map(s -> s.name()).toList());
    } finally {
      Workspaces.get().of(two).stop();
      two.delete(true, true, null);
    }
  }

  private static ByteArrayInputStream stream(String text) {
    return new ByteArrayInputStream(text.getBytes(StandardCharsets.UTF_8));
  }

  @Test
  public void hearsOfFilesMadeOutsideTheEditor() throws Exception {
    get(w.refreshCatalog());
    var changed = new CountDownLatch(1);
    Workspaces.Listener listener =
        new Workspaces.Listener() {
          @Override
          public void catalogChanged(IProject p) {
            if (p.equals(project)) changed.countDown();
          }
        };
    Workspaces.get().addListener(listener);
    try {
      // As git would: the server hears of it, and says the catalog changed.
      file("destinations/posthog.yaml")
          .create(
              new ByteArrayInputStream(
                  "name: posthog\nprovider: posthog\nconfig:\n  api_key: ${POSTHOG_KEY}\n"
                      .getBytes(StandardCharsets.UTF_8)),
              true,
              null);
      assertTrue("no catalogChanged from the server", changed.await(15, TimeUnit.SECONDS));
    } finally {
      Workspaces.get().removeListener(listener);
    }
    assertTrue(
        get(w.refreshCatalog()).destinations().stream().anyMatch(d -> d.name().equals("posthog")));
  }

  @Test
  public void scaffolds() throws Exception {
    IFile made = get(w.scaffold(Protocol.NEW_SOURCE, Map.of("name", "ios", "language", "swift")));
    assertEquals("ios.yaml", made.getName());
    assertTrue(made.exists());
    assertTrue(get(w.refreshCatalog()).sources().stream().anyMatch(s -> s.name().equals("ios")));
    assertTrue(get(w.choices()).providers().contains("amplitude"));
    assertTrue(get(w.hasCapability("form")));
  }

  @Test
  public void editsAFileInTheFormEditor() throws Exception {
    IFile amp = file("destinations/amp.yaml");
    get(w.refreshCatalog());
    assertTrue(Files.isWorkspaceFile(amp));
    Form form = get(w.form(Files.uri(amp)));
    assertEquals("destination", form.kind());
    FormField provider =
        form.fields().stream().filter(f -> f.key().equals("provider")).findFirst().orElseThrow();
    assertEquals("amplitude", provider.value());

    var edit =
        get(
            w.formEdit(
                Files.uri(amp), List.of(new FormChange(List.of("config", "batch_size"), 100))));
    AtomicReference<String> text = new AtomicReference<>();
    AtomicReference<Throwable> failed = new AtomicReference<>();
    Display.getDefault()
        .syncExec(() -> {
          try {
            EventSpecEditor editor = Files.openForm(amp);
            assertNotNull(editor);
            assertTrue(editor.isFormShown());
            assertTrue(editor.formPage().apply(edit));
            text.set(editor.document().get());
            assertTrue(editor.isDirty());
          } catch (Throwable e) {
            failed.set(e);
          }
        });
    if (failed.get() != null) throw new AssertionError(failed.get());
    assertTrue(text.get(), text.get().contains("batch_size: 100"));
    // Only the value changed: the comments stay.
    assertTrue(text.get(), text.get().contains("# Amplitude, for production."));
    assertTrue(text.get(), text.get().contains("# set in CI"));
  }

  @Test
  public void opensAnEditorAfterTheLastActiveOneClosed() throws Exception {
    get(w.refreshCatalog());
    AtomicReference<Throwable> failed = new AtomicReference<>();
    Display.getDefault()
        .syncExec(() -> {
          try {
            var page = PlatformUI.getWorkbench().getActiveWorkbenchWindow().getActivePage();
            EventSpecEditor web = Files.openForm(file("sources/web.yaml"));
            EventSpecEditor amp = Files.openForm(file("destinations/amp.yaml"));
            // Another kind of editor becomes active, then the last Event Spec one closes.
            IDE.openEditor(page, other.getFile("ci.yaml"), Files.GENERIC_EDITOR);
            page.closeEditor(amp, false);
            // The next Event Spec editor opens, and its undo is its own.
            EventSpecEditor spec = Files.openForm(file("specs/shop/order_placed/1-0-0.yaml"));
            assertNotNull(spec);
            var bars = spec.getEditorSite().getActionBars();
            assertEquals(
                spec.textEditor()
                    .getAction(org.eclipse.ui.texteditor.ITextEditorActionConstants.UNDO),
                bars.getGlobalActionHandler(org.eclipse.ui.actions.ActionFactory.UNDO.getId()));
            assertNotNull(web);
          } catch (Throwable e) {
            failed.set(e);
          }
        });
    if (failed.get() != null) throw new AssertionError(failed.get());
  }

  @Test
  public void opensWorkspaceFilesInTheEventSpecEditor() throws Exception {
    get(w.refreshCatalog());
    AtomicReference<String> ours = new AtomicReference<>();
    AtomicReference<String> theirs = new AtomicReference<>();
    Display.getDefault()
        .syncExec(() -> {
          try {
            ours.set(IDE.getEditorDescriptor(file("sources/web.yaml"), true, false).getId());
            theirs.set(IDE.getEditorDescriptor(other.getFile("ci.yaml"), true, false).getId());
          } catch (Exception e) {
            throw new RuntimeException(e);
          }
        });
    assertEquals(EventSpecEditor.ID, ours.get());
    assertNotEquals(EventSpecEditor.ID, theirs.get());
  }

  @Test
  public void showsTheWorkspaceInTheView() throws Exception {
    AtomicReference<Throwable> failed = new AtomicReference<>();
    Display.getDefault()
        .syncExec(() -> {
          try {
            var page = PlatformUI.getWorkbench().getActiveWorkbenchWindow().getActivePage();
            var view = (EventSpecView) page.showView(EventSpecView.ID);
            view.show(w);
            var events = view.select(EventSpecView.Tab.EVENTS);
            waitFor(() -> events.getTree().getItemCount() > 0);
            assertTrue(events.getTree().getItem(0).getText().startsWith("shop"));

            var sources = view.select(EventSpecView.Tab.SOURCES);
            waitFor(() -> sources.getTree().getItemCount() > 0);
            assertTrue(sources.getTree().getItem(0).getText().startsWith("web"));
            sources.setSelection(
                new StructuredSelection(sources.getTree().getItem(0).getData()), true);
            view.select(EventSpecView.Tab.SOURCES);
            // The context menu offers what applies to a source, from plugin.xml.
            List<String> items = menu(sources.getTree().getMenu());
            assertTrue(items.toString(), items.contains("Open in Form Editor"));
            assertTrue(items.toString(), items.contains("Open as Text"));
            assertTrue(items.toString(), items.contains("Generate Code"));
            assertTrue(items.toString(), !items.contains("New Version..."));
            assertTrue(items.toString(), !items.contains("Revert to Last Commit..."));
          } catch (Throwable e) {
            failed.set(e);
          }
        });
    if (failed.get() != null) throw new AssertionError(failed.get());
  }

  /** The labels of a context menu's items, as it would show them. */
  private static List<String> menu(Menu menu) {
    menu.notifyListeners(SWT.Show, new org.eclipse.swt.widgets.Event());
    var labels = new java.util.ArrayList<String>();
    for (MenuItem item : menu.getItems()) {
      if ((item.getStyle() & SWT.SEPARATOR) == 0)
        labels.add(item.getText().replace("&", "").split("\t")[0]);
    }
    menu.notifyListeners(SWT.Hide, new org.eclipse.swt.widgets.Event());
    return labels;
  }

  /** Runs the event loop until the condition holds, for up to 15 seconds. */
  private static void waitFor(java.util.function.BooleanSupplier condition) {
    Display d = Display.getDefault();
    long end = System.currentTimeMillis() + 15_000;
    while (!condition.getAsBoolean()) {
      if (System.currentTimeMillis() > end) throw new AssertionError("timed out");
      if (!d.readAndDispatch()) {
        try {
          Thread.sleep(20);
        } catch (InterruptedException e) {
          Thread.currentThread().interrupt();
          return;
        }
      }
    }
  }

  static String read(IFile f) throws IOException, org.eclipse.core.runtime.CoreException {
    try (var in = f.getContents()) {
      return new String(in.readAllBytes(), StandardCharsets.UTF_8);
    }
  }
}
