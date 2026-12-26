// The state of a workspace's files in git, read with the git command, so it works with or
// without EGit: which files changed since the last commit, and their committed text.
package io.eventspec.eclipse;

import io.eventspec.eclipse.CatalogModel.FileStates;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.TimeUnit;
import org.eclipse.core.filebuffers.FileBuffers;
import org.eclipse.core.filebuffers.ITextFileBuffer;
import org.eclipse.core.filebuffers.LocationKind;
import org.eclipse.core.resources.IContainer;
import org.eclipse.core.resources.IFile;
import org.eclipse.lsp4e.LSPEclipseUtils;

public final class Git {
  private Git() {}

  /** What a command printed, and how it ended. */
  record Result(int code, String out) {}

  static Result run(File dir, List<String> args) throws IOException {
    var command = new java.util.ArrayList<String>();
    command.add("git");
    command.addAll(args);
    Process p =
        new ProcessBuilder(command)
            .directory(dir)
            .redirectError(ProcessBuilder.Redirect.DISCARD)
            .start();
    p.getOutputStream().close();
    byte[] out;
    try (InputStream in = p.getInputStream()) {
      out = in.readAllBytes();
    }
    try {
      if (!p.waitFor(20, TimeUnit.SECONDS)) {
        p.destroyForcibly();
        throw new IOException("git " + String.join(" ", args) + " didn't finish.");
      }
    } catch (InterruptedException e) {
      Thread.currentThread().interrupt();
      throw new IOException(e);
    }
    return new Result(p.exitValue(), new String(out, StandardCharsets.UTF_8));
  }

  /**
   * How the workspace's files differ from the last commit: "changed" when they have, saved or not,
   * and "uncommitted" when they have never been committed. Nothing when the folder isn't in a
   * repository or git isn't installed.
   */
  public static FileStates states(IContainer root) {
    if (root == null || root.getLocation() == null) return FileStates.NONE;
    File dir = root.getLocation().toFile();
    Map<String, String> byPath = new HashMap<>();
    try {
      Result top = run(dir, List.of("rev-parse", "--show-toplevel"));
      if (top.code() != 0) return FileStates.NONE;
      File repo = new File(top.out().trim());
      Result status =
          run(dir, List.of("status", "--porcelain=v1", "-z", "--untracked-files=all", "--", "."));
      if (status.code() != 0) return FileStates.NONE;
      String[] entries = status.out().split("\0");
      for (int i = 0; i < entries.length; i++) {
        String e = entries[i];
        if (e.length() < 4) continue;
        String code = e.substring(0, 2);
        String path = e.substring(3);
        // A rename's entry is followed by the path it was renamed from.
        if (code.charAt(0) == 'R' || code.charAt(0) == 'C') i++;
        String state = code.equals("??") || code.charAt(0) == 'A' ? "uncommitted" : "changed";
        byPath.put(key(new File(repo, path)), state);
      }
    } catch (IOException e) {
      return FileStates.NONE;
    }
    return uri -> {
      if (uri == null || uri.startsWith(Protocol.DOCUMENT_SCHEME + ":")) return null;
      if (!(LSPEclipseUtils.findResourceFor(uri) instanceof IFile file)
          || file.getLocation() == null) {
        return null;
      }
      String state = byPath.get(key(file.getLocation().toFile()));
      if (state != null) return state;
      // A change not saved yet shows once it is: until then, the editor's buffer says so.
      ITextFileBuffer buffer =
          FileBuffers.getTextFileBufferManager()
              .getTextFileBuffer(file.getFullPath(), LocationKind.IFILE);
      return buffer != null && buffer.isDirty() ? "changed" : null;
    };
  }

  private static String key(File f) {
    try {
      return f.getCanonicalPath();
    } catch (IOException e) {
      return f.getAbsolutePath();
    }
  }

  /** The file's text as it was in the last commit. */
  public static String committed(IFile file) throws IOException {
    if (file.getLocation() == null) throw new IOException(file.getName() + " isn't on disk.");
    File f = file.getLocation().toFile();
    Result r = run(f.getParentFile(), List.of("show", "HEAD:./" + f.getName()));
    if (r.code() != 0) {
      throw new IOException("Couldn't read " + file.getName() + " as it was in the last commit.");
    }
    return r.out();
  }
}
