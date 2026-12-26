// Opening what the catalog lists, and changing the workspace's files: which files the form editor
// describes, deleting a file and reverting one to the last commit.
package io.eventspec.eclipse;

import static io.eventspec.eclipse.Protocol.orEmpty;

import io.eventspec.eclipse.CatalogModel.Node;
import io.eventspec.eclipse.Protocol.Catalog;
import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.util.Objects;
import org.eclipse.core.filebuffers.FileBuffers;
import org.eclipse.core.filebuffers.ITextFileBufferManager;
import org.eclipse.core.filebuffers.LocationKind;
import org.eclipse.core.resources.IFile;
import org.eclipse.core.resources.IStorage;
import org.eclipse.core.runtime.CoreException;
import org.eclipse.core.runtime.IPath;
import org.eclipse.core.runtime.PlatformObject;
import org.eclipse.jface.resource.ImageDescriptor;
import org.eclipse.jface.text.BadLocationException;
import org.eclipse.jface.text.IDocument;
import org.eclipse.jface.text.TextUtilities;
import org.eclipse.lsp4e.LSPEclipseUtils;
import org.eclipse.swt.widgets.Display;
import org.eclipse.ui.IEditorPart;
import org.eclipse.ui.IEditorReference;
import org.eclipse.ui.IPersistableElement;
import org.eclipse.ui.IStorageEditorInput;
import org.eclipse.ui.IWorkbenchPage;
import org.eclipse.ui.PartInitException;
import org.eclipse.ui.PlatformUI;
import org.eclipse.ui.ide.IDE;
import org.eclipse.ui.part.FileEditorInput;
import org.eclipse.ui.texteditor.ITextEditor;

public final class Files {
  private Files() {}

  /** The platform's generic text editor, which registry copies open in. */
  static final String GENERIC_EDITOR = "org.eclipse.ui.genericeditor.GenericEditor";

  public static boolean isRegistryUri(String uri) {
    return uri != null && uri.startsWith(Protocol.DOCUMENT_SCHEME + ":");
  }

  /** The workspace file at uri, or null for a registry item without one. */
  public static IFile fileAt(String uri) {
    if (uri == null || isRegistryUri(uri)) return null;
    return LSPEclipseUtils.findResourceFor(uri) instanceof IFile f ? f : null;
  }

  /** The file's URI as the server knows it. */
  public static String uri(IFile file) {
    URI uri = LSPEclipseUtils.toUri(file);
    return uri == null ? "" : uri.toASCIIString();
  }

  private static boolean same(IFile file, String uri) {
    return file.equals(fileAt(uri));
  }

  /**
   * Whether the file is one the server makes a form of: event-spec.yaml, an event spec (it has the
   * schema's $schema), or a source or destination the catalog lists.
   */
  public static boolean isWorkspaceFile(IFile file) {
    String ext = file.getFileExtension();
    if (!"yaml".equals(ext) && !"yml".equals(ext)) return false;
    EventSpecWorkspace w = Workspaces.get().ofResource(file);
    if (w == null) return false;
    if (file.getName().equals(Protocol.WORKSPACE_FILE)) return true;
    Catalog c = w.catalog();
    if (c != null) {
      if (orEmpty(c.sources()).stream().anyMatch(s -> same(file, s.uri()))) return true;
      if (orEmpty(c.destinations()).stream().anyMatch(d -> same(file, d.uri()))) return true;
      if (isVersionFile(file)) return true;
    }
    // Before the catalog loads: the folders init makes, or an event spec's $schema.
    String parent = file.getParent().getName();
    if (parent.equals("sources") || parent.equals("destinations")) return true;
    return head(file).contains("event-spec.io/schemas/");
  }

  /** Whether the file is an event spec version the catalog lists. */
  public static boolean isVersionFile(IFile file) {
    EventSpecWorkspace w = Workspaces.get().ofResource(file);
    Catalog c = w == null ? null : w.catalog();
    if (c == null) return false;
    return orEmpty(c.events()).stream()
        .flatMap(ev -> orEmpty(ev.versions()).stream())
        .anyMatch(v -> same(file, v.uri()));
  }

  private static String head(IFile file) {
    if (!file.exists()) return "";
    try (InputStream in = file.getContents(true)) {
      return new String(in.readNBytes(4096), StandardCharsets.UTF_8);
    } catch (CoreException | IOException e) {
      return "";
    }
  }

  private static IWorkbenchPage page() {
    var window = PlatformUI.getWorkbench().getActiveWorkbenchWindow();
    if (window == null) {
      var windows = PlatformUI.getWorkbench().getWorkbenchWindows();
      window = windows.length > 0 ? windows[0] : null;
    }
    if (window == null || window.getActivePage() == null) {
      throw new IllegalStateException("There is no workbench window to open it in.");
    }
    return window.getActivePage();
  }

  /** Opens a workspace file in the form editor, on its Form tab. Call it on the UI thread. */
  public static EventSpecEditor openForm(IFile file) throws PartInitException {
    IEditorPart part = IDE.openEditor(page(), file, EventSpecEditor.ID, true);
    if (part instanceof EventSpecEditor e) {
      e.showForm();
      return e;
    }
    return null;
  }

  /** Opens a workspace file as text: the form editor's Source tab. Call it on the UI thread. */
  public static ITextEditor openText(IFile file, Integer line) throws PartInitException {
    IEditorPart part =
        isWorkspaceFile(file)
            ? IDE.openEditor(page(), file, EventSpecEditor.ID, true)
            : IDE.openEditor(page(), file, true);
    ITextEditor text;
    if (part instanceof EventSpecEditor e) {
      e.showSource();
      text = e.textEditor();
    } else {
      text = part == null ? null : part.getAdapter(ITextEditor.class);
    }
    if (text != null && line != null && line > 0) reveal(text, line);
    return text;
  }

  /** Selects the start of line, 1-based. */
  static void reveal(ITextEditor text, int line) {
    IDocument doc = text.getDocumentProvider().getDocument(text.getEditorInput());
    if (doc == null) return;
    try {
      int offset = doc.getLineOffset(Math.min(line - 1, Math.max(doc.getNumberOfLines() - 1, 0)));
      text.selectAndReveal(offset, 0);
    } catch (BadLocationException e) {
      // The file changed since the server read it: open it at the top.
    }
  }

  /**
   * Opens a view item: a workspace file in its Form tab, a call in the code at its line, and a
   * registry item without a file read-only, as text. Call it on the UI thread.
   */
  public static void openItem(EventSpecWorkspace w, Node node) throws PartInitException {
    String uri = node.uri();
    if (uri == null) return;
    IFile file = fileAt(uri);
    if (file != null && node.has("file")) {
      openForm(file);
    } else if (file != null) {
      openText(file, node.line());
    } else if (isRegistryUri(uri)) {
      openRegistryCopy(w, uri);
    } else {
      throw new IllegalStateException("Couldn't find " + uri + ".");
    }
  }

  /** Opens a registry item without a file, read-only, with its text from the server. */
  public static void openRegistryCopy(EventSpecWorkspace w, String uri) {
    w.document(uri)
        .whenComplete((text, err) ->
            Display.getDefault()
                .asyncExec(() -> {
                  try {
                    if (err != null) throw err;
                    IDE.openEditor(page(), new RegistryInput(uri, text), GENERIC_EDITOR);
                  } catch (Throwable e) {
                    Commands.showError("Couldn't open " + uri, e);
                  }
                }));
  }

  /**
   * Closes the file's editors, dropping changes not saved, and deletes it. Local History keeps a
   * copy. On the UI thread.
   */
  public static void deleteFile(IFile file) throws CoreException {
    IWorkbenchPage page = page();
    IEditorReference[] refs =
        page.findEditors(new FileEditorInput(file), null, IWorkbenchPage.MATCH_INPUT);
    page.closeEditors(refs, false);
    file.delete(true, true, null);
  }

  /**
   * Puts the file back as it was in the last commit, dropping its changes since, saved or not. It
   * is an edit of the document, so undo brings the changes back. On the UI thread.
   */
  public static void revertFile(IFile file) throws IOException, CoreException {
    String committed = Git.committed(file);
    ITextFileBufferManager manager = FileBuffers.getTextFileBufferManager();
    IPath path = file.getFullPath();
    manager.connect(path, LocationKind.IFILE, null);
    try {
      var buffer = manager.getTextFileBuffer(path, LocationKind.IFILE);
      IDocument doc = buffer.getDocument();
      String delimiter = TextUtilities.getDefaultLineDelimiter(doc);
      doc.set(committed.replace("\r\n", "\n").replace("\n", delimiter));
      buffer.commit(null, true);
    } finally {
      manager.disconnect(path, LocationKind.IFILE, null);
    }
  }

  /** A registry item without a file: read-only text the server gave. */
  static final class RegistryInput extends PlatformObject implements IStorageEditorInput {
    private final String uri;
    private final String text;

    RegistryInput(String uri, String text) {
      this.uri = uri;
      this.text = text;
    }

    @Override
    public IStorage getStorage() {
      return new Storage();
    }

    @Override
    public boolean exists() {
      return false;
    }

    @Override
    public ImageDescriptor getImageDescriptor() {
      return null;
    }

    @Override
    public String getName() {
      return uri.substring(uri.lastIndexOf('/') + 1);
    }

    @Override
    public IPersistableElement getPersistable() {
      return null;
    }

    @Override
    public String getToolTipText() {
      return uri + " (read-only)";
    }

    @Override
    public boolean equals(Object o) {
      return o instanceof RegistryInput r && r.uri.equals(uri) && r.text.equals(text);
    }

    @Override
    public int hashCode() {
      return Objects.hash(uri, text);
    }

    private final class Storage extends PlatformObject implements IStorage {
      @Override
      public InputStream getContents() {
        return new ByteArrayInputStream(text.getBytes(StandardCharsets.UTF_8));
      }

      @Override
      public IPath getFullPath() {
        return null;
      }

      @Override
      public String getName() {
        return RegistryInput.this.getName();
      }

      @Override
      public boolean isReadOnly() {
        return true;
      }
    }
  }
}
