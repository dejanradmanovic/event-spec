// Converts between a form field's value and the text its control shows. The same rules as the
// VS Code extension's webview/values.ts and the JetBrains plugin's FormValues.kt.
package io.eventspec.eclipse;

import static io.eventspec.eclipse.Protocol.orEmpty;

import com.google.gson.Gson;
import io.eventspec.eclipse.Protocol.FormField;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.regex.Pattern;
import java.util.stream.Collectors;
import java.util.stream.Stream;

public final class FormValues {
  private FormValues() {}

  static final Pattern VAR_REFERENCE = Pattern.compile("^\\$\\{[A-Za-z_][A-Za-z0-9_]*}$");

  private static final Gson GSON = new Gson();

  /** What the user entered, as the field's value or why it can't be one. */
  public sealed interface Parsed {
    record Value(Object value) implements Parsed {}

    record Error(String message) implements Parsed {}
  }

  /** The text a control shows for value. */
  public static String display(Object value) {
    if (value == null) return "";
    if (value instanceof Map<?, ?> || value instanceof List<?>) return GSON.toJson(value);
    // Gson reads every JSON number as a Double: show 3, not 3.0.
    if (value instanceof Double d) {
      return d % 1.0 == 0.0 && Math.abs(d) < 1e15 ? Long.toString(d.longValue()) : d.toString();
    }
    if (value instanceof Float f) return display(f.doubleValue());
    return value.toString();
  }

  private static boolean isReference(String text) {
    return VAR_REFERENCE.matcher(text).matches();
  }

  /** What the user entered as the field's value. An empty optional field is removed (null). */
  public static Parsed parse(FormField field, String raw) {
    String type = field.kind();
    String text = type.equals("text") || type.equals("enum") ? raw : raw.trim();
    if (text.isEmpty()) {
      return new Parsed.Value(
          field.required() && type.equals("text") && !field.secret() ? "" : null);
    }
    if (field.secret()) {
      return isReference(text)
          ? new Parsed.Value(text)
          : new Parsed.Error(
              "Enter a \"${VAR}\" reference, and set the variable in the environment.");
    }
    switch (type) {
      case "number" -> {
        if (field.reference() && isReference(text)) return new Parsed.Value(text);
        double n;
        try {
          n = Double.parseDouble(text);
        } catch (NumberFormatException e) {
          n = Double.NaN;
        }
        if (!Double.isFinite(n)) {
          return new Parsed.Error(
              field.reference() ? "Enter a number or a \"${VAR}\" reference." : "Enter a number.");
        }
        if (n % 1.0 == 0.0 && Math.abs(n) < 1e15) return new Parsed.Value((long) n);
        return new Parsed.Value(n);
      }
      case "boolean" -> {
        if (text.equals("true")) return new Parsed.Value(true);
        if (text.equals("false")) return new Parsed.Value(false);
        if (field.reference() && isReference(text)) return new Parsed.Value(text);
        return new Parsed.Error("Choose true or false.");
      }
      default -> {
        return new Parsed.Value(text);
      }
    }
  }

  /** Whether parsed is what the field already has, so there is nothing to change. */
  public static boolean unchanged(FormField field, Object parsed) {
    if (parsed == null) return !field.set();
    return field.set() && display(parsed).equals(display(field.value()));
  }

  /**
   * What a new list item or map entry described by template starts as: an object gets its required
   * settings that have an obvious first value.
   */
  public static Object initialValue(FormField template) {
    if (template == null) return "";
    return switch (template.kind()) {
      case "object" -> {
        Map<String, Object> value = new LinkedHashMap<>();
        for (FormField f : orEmpty(template.fields())) {
          if (f.required() && f.kind().equals("enum") && !orEmpty(f.choices()).isEmpty()) {
            value.put(f.key(), f.choices().get(0));
          }
        }
        yield value;
      }
      case "list" -> List.of();
      case "map" -> Map.of();
      case "enum" -> orEmpty(template.choices()).isEmpty() ? "" : template.choices().get(0);
      case "boolean" -> false;
      case "number" -> 0;
      default -> "";
    };
  }

  /** An object by its first few set scalar settings, such as "type: number · required: true". */
  public static String summary(FormField field) {
    return orEmpty(field.fields()).stream()
        .filter(f ->
            f.set()
                && f.value() != null
                && !f.isContainer()
                && !(f.value() instanceof Map<?, ?>)
                && !(f.value() instanceof List<?>))
        .limit(3)
        .map(f -> f.key() + ": " + display(f.value()))
        .collect(Collectors.joining(" · "));
  }

  /** How many findings the field and the fields inside it have. */
  public static int countFindings(FormField f) {
    return orEmpty(f.findings()).size()
        + Stream.of(orEmpty(f.fields()), orEmpty(f.items()), orEmpty(f.entries()))
            .flatMap(List::stream)
            .mapToInt(FormValues::countFindings)
            .sum();
  }
}
