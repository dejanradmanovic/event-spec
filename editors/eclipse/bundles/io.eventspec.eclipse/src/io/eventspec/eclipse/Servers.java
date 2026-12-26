// Finds the event-spec executable that runs the language server: the preference, else
// `event-spec` on PATH.
package io.eventspec.eclipse;

import java.io.File;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.concurrent.atomic.AtomicBoolean;
import org.eclipse.jface.dialogs.MessageDialog;
import org.eclipse.swt.widgets.Display;
import org.eclipse.ui.PlatformUI;
import org.eclipse.ui.dialogs.PreferencesUtil;

public final class Servers {
  private Servers() {}

  /** The id of the preference page, Window ▸ Preferences ▸ Event Spec. */
  public static final String PREFERENCE_PAGE = "io.eventspec.eclipse.preferences";

  private static final AtomicBoolean warned = new AtomicBoolean();

  /** The command the preference names, else event-spec. */
  public static String command() {
    Activator a = Activator.getDefault();
    String path = a == null ? "" : a.getPreferenceStore().getString(Activator.PREF_SERVER_PATH);
    path = path == null ? "" : path.trim();
    return path.isEmpty() ? "event-spec" : path;
  }

  /** The executable as a file, or null when there is none to run. */
  public static File find() {
    String command = command();
    File file = new File(command);
    if (file.isAbsolute() || command.contains("/") || command.contains("\\")) {
      return file.isFile() ? file : null;
    }
    return findInPath(command);
  }

  private static boolean isWindows() {
    return System.getProperty("os.name", "").toLowerCase(Locale.ROOT).startsWith("win");
  }

  /**
   * The executable named name in PATH, with Windows' extensions. An IDE started from the desktop
   * may not have the shell's PATH, so the folders event-spec is usually installed in are tried too.
   */
  static File findInPath(String name) {
    List<String> dirs = new ArrayList<>();
    String path = System.getenv("PATH");
    if (path != null) dirs.addAll(List.of(path.split(File.pathSeparator)));
    String home = System.getProperty("user.home", "");
    dirs.add(home + "/go/bin");
    dirs.add(home + "/.local/bin");
    dirs.add("/usr/local/bin");
    dirs.add("/opt/homebrew/bin");
    List<String> extensions = new ArrayList<>(List.of(""));
    if (isWindows()) {
      String pathext = System.getenv("PATHEXT");
      for (String ext : (pathext == null ? ".EXE;.BAT;.CMD" : pathext).split(";")) {
        if (!ext.isEmpty()) extensions.add(ext);
      }
    }
    for (String dir : dirs) {
      if (dir.isBlank()) continue;
      for (String ext : extensions) {
        File file = new File(dir, name + ext);
        if (file.isFile() && file.canExecute()) return file;
      }
    }
    return null;
  }

  /** The message for a missing executable, which says how to fix it. */
  public static String missingMessage() {
    return "Event Spec couldn't find its language server, \u201c"
        + command()
        + " lsp\u201d. Install event-spec, or set its path in Preferences \u25b8 Event Spec.";
  }

  /** Says, once a session, that the executable is missing, with the ways to fix it. */
  public static void notifyMissing() {
    if (!warned.compareAndSet(false, true) || !PlatformUI.isWorkbenchRunning()) return;
    Display.getDefault()
        .asyncExec(() -> {
          var shell = Display.getDefault().getActiveShell();
          int choice =
              new MessageDialog(
                      shell,
                      "Event Spec",
                      null,
                      missingMessage(),
                      MessageDialog.WARNING,
                      1,
                      "Install Instructions",
                      "Preferences",
                      "Close")
                  .open();
          if (choice == 0) {
            org.eclipse.swt.program.Program.launch(Activator.INSTALL_URL);
          } else if (choice == 1) {
            PreferencesUtil.createPreferenceDialogOn(shell, PREFERENCE_PAGE, null, null).open();
          }
        });
  }
}
