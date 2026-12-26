// Builds form fields for the tests: the record has a component for every property the server
// sends, and a test sets a few.
package io.eventspec.eclipse;

import io.eventspec.eclipse.Protocol.FormField;
import java.util.List;

final class Fields {
  List<Object> path;
  String key = "";
  String label;
  String type = "text";
  boolean required;
  List<String> choices;
  boolean allowOther;
  Object value;
  boolean set;
  boolean secret;
  boolean reference;
  List<FormField> fields;

  static Fields of(String key, String type) {
    var f = new Fields();
    f.key = key;
    f.path = List.of(key);
    f.type = type;
    return f;
  }

  Fields path(Object... path) {
    this.path = List.of(path);
    return this;
  }

  Fields label(String label) {
    this.label = label;
    return this;
  }

  Fields required() {
    required = true;
    return this;
  }

  Fields choices(String... choices) {
    this.choices = List.of(choices);
    return this;
  }

  Fields allowOther() {
    allowOther = true;
    return this;
  }

  Fields value(Object value) {
    this.value = value;
    this.set = true;
    return this;
  }

  Fields secret() {
    secret = true;
    return this;
  }

  Fields reference() {
    reference = true;
    return this;
  }

  Fields fields(FormField... fields) {
    this.fields = List.of(fields);
    return this;
  }

  FormField build() {
    return new FormField(
        path,
        key,
        label,
        type,
        null,
        required,
        choices,
        allowOther,
        value,
        set,
        secret,
        reference,
        false,
        false,
        fields,
        null,
        null,
        null,
        null,
        null);
  }
}
