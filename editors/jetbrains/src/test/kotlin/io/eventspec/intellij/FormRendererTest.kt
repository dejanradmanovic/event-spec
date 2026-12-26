package io.eventspec.intellij

import com.intellij.openapi.ui.ComboBox
import com.intellij.testFramework.fixtures.BasePlatformTestCase
import com.intellij.ui.components.JBTextField
import com.intellij.util.ui.UIUtil
import java.awt.event.ActionEvent
import javax.swing.JComponent

class FormRendererTest : BasePlatformTestCase() {
  private val form =
      Form(
          uri = "file:///shop/destinations/amp.yaml",
          kind = "destination",
          fields =
              listOf(
                  FormField(
                      path = listOf("name"),
                      key = "name",
                      label = "Name",
                      required = true,
                      value = "amp",
                      set = true,
                  ),
                  FormField(
                      path = listOf("provider"),
                      key = "provider",
                      label = "Provider",
                      type = "enum",
                      required = true,
                      enum = listOf("amplitude", "posthog"),
                      allowOther = true,
                      value = "amplitude",
                      set = true,
                  ),
                  FormField(
                      path = listOf("config"),
                      key = "config",
                      label = "Config",
                      type = "object",
                      set = true,
                      fields =
                          listOf(
                              FormField(
                                  path = listOf("config", "batch_size"),
                                  key = "batch_size",
                                  type = "number",
                                  value = 50.0,
                                  set = true,
                              ),
                              FormField(
                                  path = listOf("config", "api_key"),
                                  key = "api_key",
                                  secret = true,
                                  value = "\${KEY}",
                                  set = true,
                              ),
                          ),
                  ),
              ),
      )

  private fun render(form: Form): Pair<JComponent, MutableList<FormChange>> {
    val edits = mutableListOf<FormChange>()
    return FormRenderer({ edits += it }, {}, {}).render(form) to edits
  }

  private inline fun <reified T : JComponent> JComponent.byKey(path: List<Any>): T =
      UIUtil.uiTraverser(this).filter(T::class.java).first {
        it.getClientProperty(FormRenderer.KEY) == FormRenderer.keyOf(path)
      }

  fun testAComboBoxSendsAChangeOnce() {
    val (panel, edits) = render(form)
    val combo = panel.byKey<ComboBox<*>>(listOf("provider"))
    combo.editor.item = "segment"
    // An editable combo box reports a typed value as changed, then as edited.
    combo.actionListeners.forEach { it.actionPerformed(ActionEvent(combo, 0, "comboBoxChanged")) }
    combo.actionListeners.forEach { it.actionPerformed(ActionEvent(combo, 0, "comboBoxEdited")) }
    assertEquals(listOf(FormChange(listOf("provider"), "segment")), edits)
  }

  fun testANumberIsCheckedBeforeItIsSent() {
    val (panel, edits) = render(form)
    val field = panel.byKey<JBTextField>(listOf("config", "batch_size"))
    assertEquals("50", field.text)
    field.text = "fifty"
    field.postActionEvent()
    assertEquals(emptyList<FormChange>(), edits)
    assertEquals("error", field.getClientProperty("JComponent.outline"))
    field.text = "100"
    field.postActionEvent()
    assertEquals(listOf(FormChange(listOf("config", "batch_size"), 100L)), edits)
  }

  fun testASecretTakesOnlyAReference() {
    val (panel, edits) = render(form)
    val field = panel.byKey<JBTextField>(listOf("config", "api_key"))
    field.text = "sk-live-123"
    field.postActionEvent()
    assertEquals(emptyList<FormChange>(), edits)
  }

  fun testAReadOnlyFormChangesNothing() {
    val (panel, edits) = render(form.copy(readOnly = true, readOnlyReason = "Published."))
    val field = panel.byKey<JBTextField>(listOf("name"))
    assertFalse(field.isEnabled)
    field.text = "other"
    field.postActionEvent()
    assertEquals(emptyList<FormChange>(), edits)
  }
}
