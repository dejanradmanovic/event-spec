// The plugin: its preferences, images and log, and the resource listener that tells each
// project's language server about YAML files changed outside the editor.
package io.eventspec.eclipse;

import java.util.concurrent.CompletionException;
import java.util.concurrent.ExecutionException;
import org.eclipse.core.resources.IResourceChangeEvent;
import org.eclipse.core.resources.ResourcesPlugin;
import org.eclipse.core.runtime.IStatus;
import org.eclipse.core.runtime.Status;
import org.eclipse.jface.resource.ImageDescriptor;
import org.eclipse.jface.resource.ImageRegistry;
import org.eclipse.lsp4j.jsonrpc.ResponseErrorException;
import org.eclipse.swt.graphics.Image;
import org.eclipse.ui.plugin.AbstractUIPlugin;
import org.osgi.framework.BundleContext;

public class Activator extends AbstractUIPlugin {
  public static final String ID = "io.eventspec.eclipse";

  /** The id of the language server's definition in plugin.xml. */
  public static final String SERVER_ID = "io.eventspec.eclipse.server";

  public static final String PREF_SERVER_PATH = "serverPath";

  public static final String INSTALL_URL =
      "https://event-spec.io/docs/getting-started/installation";

  // The plugin's own icons, in icons/, each with an @2x for high-resolution displays.
  static final String[] ICONS = {
    "event", "source", "destination", "active", "draft", "eventSpec", "usage"
  };

  private static Activator plugin;

  @Override
  public void start(BundleContext context) throws Exception {
    super.start(context);
    plugin = this;
    ResourcesPlugin.getWorkspace()
        .addResourceChangeListener(Workspaces.get(), IResourceChangeEvent.POST_CHANGE);
  }

  @Override
  public void stop(BundleContext context) throws Exception {
    ResourcesPlugin.getWorkspace().removeResourceChangeListener(Workspaces.get());
    plugin = null;
    super.stop(context);
  }

  public static Activator getDefault() {
    return plugin;
  }

  @Override
  protected void initializeImageRegistry(ImageRegistry registry) {
    for (String name : ICONS) {
      registry.put(name, imageDescriptorFromPlugin(ID, "icons/" + name + ".png"));
    }
  }

  public static Image image(String name) {
    return getDefault().getImageRegistry().get(name);
  }

  public static ImageDescriptor descriptor(String name) {
    return getDefault().getImageRegistry().getDescriptor(name);
  }

  public static void log(Throwable e) {
    if (plugin != null) plugin.getLog().log(Status.error(messageOf(e), e));
  }

  public static IStatus error(Throwable e) {
    return new Status(IStatus.ERROR, ID, messageOf(e), e);
  }

  /** What went wrong, without the wrappers futures add, as the server put it when it was it. */
  public static String messageOf(Throwable e) {
    Throwable cause = e;
    while ((cause instanceof CompletionException || cause instanceof ExecutionException)
        && cause.getCause() != null) {
      cause = cause.getCause();
    }
    if (cause instanceof ResponseErrorException r && r.getResponseError() != null) {
      return r.getResponseError().getMessage();
    }
    return cause.getMessage() != null ? cause.getMessage() : cause.toString();
  }
}
