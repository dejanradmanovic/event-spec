// Tests a view item's words, for plugin.xml's expressions: which commands its context menu shows.
package io.eventspec.eclipse;

import io.eventspec.eclipse.CatalogModel.Node;
import org.eclipse.core.expressions.PropertyTester;

public class NodeTester extends PropertyTester {
  @Override
  public boolean test(Object receiver, String property, Object[] args, Object expected) {
    if (!(receiver instanceof Node node)) return false;
    return switch (property) {
      // Has every word given, such as has="source,file".
      case "has" -> {
        for (String word : String.valueOf(expected).split(",")) {
          if (!node.has(word.trim())) yield false;
        }
        yield true;
      }
      // Has none of the words given.
      case "lacks" -> {
        for (String word : String.valueOf(expected).split(",")) {
          if (node.has(word.trim())) yield false;
        }
        yield true;
      }
      case "opens" -> node.uri() != null;
      default -> false;
    };
  }
}
