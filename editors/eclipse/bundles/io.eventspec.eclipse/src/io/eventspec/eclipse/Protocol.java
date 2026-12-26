// The language server's requests and results beyond the Language Server Protocol, as
// `event-spec lsp` documents them. Gson fills these records from the server's JSON, so a field
// the server leaves out is null: read lists through orEmpty().
package io.eventspec.eclipse;

import com.google.gson.annotations.SerializedName;
import java.util.List;

public final class Protocol {
  private Protocol() {}

  public static final String CATALOG = "event-spec/catalog";
  public static final String DOCUMENT = "event-spec/document";
  public static final String CATALOG_CHANGED = "event-spec/catalogChanged";
  public static final String CHOICES = "event-spec/choices";
  public static final String FORM = "event-spec/form";
  public static final String FORM_EDIT = "event-spec/formEdit";

  // The server's commands, run with workspace/executeCommand.
  public static final String VALIDATE = "event-spec.validate";
  public static final String GENERATE = "event-spec.generate";
  public static final String PULL = "event-spec.pull";
  public static final String PUBLISH = "event-spec.publish";
  public static final String NEW_EVENT = "event-spec.new.event";
  public static final String NEW_SOURCE = "event-spec.new.source";
  public static final String NEW_DESTINATION = "event-spec.new.destination";
  public static final String NEW_VERSION = "event-spec.new.version";

  /** The URI scheme of a registry item without a file, read with event-spec/document. */
  public static final String DOCUMENT_SCHEME = "event-spec";

  public static final String WORKSPACE_FILE = "event-spec.yaml";

  public static <T> List<T> orEmpty(List<T> list) {
    return list == null ? List.of() : list;
  }

  public static String orEmpty(String s) {
    return s == null ? "" : s;
  }

  public record Catalog(
      Registry registry,
      List<Event> events,
      List<Source> sources,
      List<Destination> destinations) {}

  public record Registry(
      String mode, String remote, String ref, String commit, String url, String error) {}

  public record Event(
      String namespace, String name, String eventName, List<Version> versions, List<Usage> usage) {
    public String id() {
      return orEmpty(namespace) + "/" + orEmpty(name);
    }
  }

  public record Version(
      String version, String status, String uri, boolean readOnly, Boolean published) {}

  public record Usage(String source, boolean used, List<Location> locations) {}

  public record Location(String uri, int line) {}

  public record Source(
      String name, String language, List<String> events, String uri, boolean readOnly) {}

  public record Destination(String name, String provider, String uri, boolean readOnly) {}

  public record Choices(
      List<String> registryModes,
      List<String> languages,
      List<String> providers,
      List<String> eventTypes,
      List<String> statuses,
      List<String> bumps) {}

  /** What a scaffolding command returns: the file it wrote. */
  public record ScaffoldResult(String path, String uri) {}

  public record Finding(String severity, String message, Integer line) {}

  public record FormField(
      /** Keys, and list indexes as numbers (Gson reads them as Double). Null on a template. */
      List<Object> path,
      String key,
      String label,
      /** text, enum, boolean, number, list, map or object. */
      String type,
      String description,
      boolean required,
      @SerializedName("enum") List<String> choices,
      boolean allowOther,
      Object value,
      boolean set,
      boolean secret,
      boolean reference,
      boolean readOnly,
      boolean unknown,
      List<FormField> fields,
      List<FormField> items,
      List<FormField> entries,
      FormField template,
      /** The keys a map's new entry is offered; it takes others too. */
      List<String> keys,
      List<Finding> findings) {
    public String kind() {
      return type == null || type.isEmpty() ? "text" : type;
    }

    public boolean isContainer() {
      String t = kind();
      return t.equals("object") || t.equals("list") || t.equals("map");
    }

    public String title() {
      return label == null || label.isEmpty() ? orEmpty(key) : label;
    }
  }

  public record FormAction(String title, String command, List<Object> arguments) {}

  public record Form(
      String uri,
      String kind,
      boolean readOnly,
      String readOnlyReason,
      List<FormAction> actions,
      List<FormField> fields,
      List<Finding> findings) {}

  public record FormChange(List<Object> path, Object value) {}

  public record UriParams(String uri) {}

  public record DocumentText(String text) {}

  public record FormEditParams(String uri, List<FormChange> changes) {}

  /** A path as the server wants it: list indexes as integers, not Gson's doubles. */
  public static List<Object> normalizePath(List<Object> path) {
    return orEmpty(path).stream()
        .map(p -> p instanceof Number n ? (Object) n.intValue() : p)
        .toList();
  }
}
