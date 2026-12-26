package io.eventspec.eclipse;

import static io.eventspec.eclipse.FormValues.display;
import static io.eventspec.eclipse.FormValues.initialValue;
import static io.eventspec.eclipse.FormValues.parse;
import static io.eventspec.eclipse.FormValues.summary;
import static io.eventspec.eclipse.FormValues.unchanged;
import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertTrue;

import io.eventspec.eclipse.FormValues.Parsed;
import java.util.Arrays;
import java.util.List;
import java.util.Map;
import org.junit.Test;

public class FormValuesTest {
  private static Parsed.Value value(Object v) {
    return new Parsed.Value(v);
  }

  @Test
  public void anEmptyOptionalFieldIsRemoved() {
    assertEquals(value(null), parse(Fields.of("x", "text").build(), ""));
    assertEquals(value(""), parse(Fields.of("x", "text").required().build(), ""));
    assertEquals(value(null), parse(Fields.of("x", "number").build(), "  "));
  }

  @Test
  public void aSecretTakesOnlyAReference() {
    var secret = Fields.of("x", "text").secret().build();
    assertEquals(value("${API_KEY}"), parse(secret, "${API_KEY}"));
    assertTrue(parse(secret, "sk-live-123") instanceof Parsed.Error);
  }

  @Test
  public void numbersAndBooleans() {
    var number = Fields.of("x", "number").build();
    assertEquals(value(50L), parse(number, "50"));
    assertEquals(value(0.5), parse(number, "0.5"));
    assertTrue(parse(number, "fifty") instanceof Parsed.Error);
    assertEquals(
        value("${BATCH}"), parse(Fields.of("x", "number").reference().build(), "${BATCH}"));
    assertEquals(value(true), parse(Fields.of("x", "boolean").build(), "true"));
    assertTrue(parse(Fields.of("x", "boolean").build(), "yes") instanceof Parsed.Error);
    assertEquals(
        value("${DEBUG}"), parse(Fields.of("x", "boolean").reference().build(), "${DEBUG}"));
  }

  @Test
  public void displaysJsonNumbersAsWritten() {
    assertEquals("50", display(50.0));
    assertEquals("0.5", display(0.5));
    assertEquals("", display(null));
    assertEquals("[\"a\",\"b\"]", display(List.of("a", "b")));
  }

  @Test
  public void aValueTheFieldHasIsUnchanged() {
    assertTrue(unchanged(Fields.of("x", "number").value(50.0).build(), 50L));
    assertTrue(unchanged(Fields.of("x", "text").build(), null));
  }

  @Test
  public void aNewObjectStartsWithItsRequiredChoices() {
    var template =
        Fields.of("item", "object")
            .fields(
                Fields.of("type", "enum").required().choices("string", "number").build(),
                Fields.of("description", "text").build())
            .build();
    assertEquals(Map.of("type", "string"), initialValue(template));
    assertEquals(List.of(), initialValue(Fields.of("x", "list").build()));
  }

  @Test
  public void summarizesAnObjectBySetScalars() {
    var f =
        Fields.of("p", "object")
            .fields(
                Fields.of("type", "text").value("number").build(),
                Fields.of("required", "text").value(true).build(),
                Fields.of("enum", "list").value(List.of()).build(),
                Fields.of("unset", "text").build())
            .build();
    assertEquals("type: number \u00b7 required: true", summary(f));
  }

  @Test
  public void pathsUseIntegerIndexes() {
    assertEquals(List.of("events", 2), Protocol.normalizePath(Arrays.asList("events", 2.0)));
  }
}
