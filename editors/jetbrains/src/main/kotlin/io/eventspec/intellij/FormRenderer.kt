// Renders the server's form description with the Kotlin UI DSL. It is generic: every form, for
// every kind of file and provider, comes from the same few controls, chosen by each field's
// type.
package io.eventspec.intellij

import com.google.gson.Gson
import com.intellij.icons.AllIcons
import com.intellij.openapi.ui.ComboBox
import com.intellij.openapi.ui.MessageType
import com.intellij.openapi.ui.popup.Balloon
import com.intellij.openapi.ui.popup.IconButton
import com.intellij.openapi.ui.popup.JBPopupFactory
import com.intellij.openapi.util.text.StringUtil
import com.intellij.ui.InplaceButton
import com.intellij.ui.awt.RelativePoint
import com.intellij.ui.components.JBTextField
import com.intellij.ui.dsl.builder.AlignX
import com.intellij.ui.dsl.builder.Panel
import com.intellij.ui.dsl.builder.Row
import com.intellij.ui.dsl.builder.panel
import com.intellij.ui.dsl.listCellRenderer.textListCellRenderer
import com.intellij.util.ui.JBUI
import com.intellij.util.ui.UIUtil
import java.awt.KeyboardFocusManager
import java.awt.event.FocusAdapter
import java.awt.event.FocusEvent
import javax.swing.JComponent
import javax.swing.text.JTextComponent

class FormRenderer(
    private val onEdit: (List<FormChange>) -> Unit,
    private val onRun: (FormAction) -> Unit,
    private val onOpenText: (Int?) -> Unit,
) {
  /** Which groups the user opened or closed, by path, kept across renders. */
  private val expanded = mutableMapOf<String, Boolean>()
  private var disabled = false
  // The changes sent since the last render: a combo box reports one change more than once.
  private val sent = mutableSetOf<String>()

  fun render(form: Form): JComponent {
    disabled = form.readOnly
    sent.clear()
    val name =
        form.uri.substringAfterLast('/').let {
          runCatching { java.net.URLDecoder.decode(it, "UTF-8") }.getOrDefault(it)
        }
    val panel = panel {
      row {
        label(name).bold()
        label(form.kind).applyToComponent { foreground = UIUtil.getContextHelpForeground() }
        for (a in form.actions.orEmpty()) button(a.title) { onRun(a) }
        link("Open as Text") { onOpenText(null) }
      }
      if (form.readOnly) {
        row {
          icon(AllIcons.General.Information)
          text(escape(form.readOnlyReason ?: "This file is read-only."))
        }
      }
      findings(form.findings)
      for (f in form.fields.orEmpty()) field(f, removable = false, depth = 0)
    }
    panel.border = JBUI.Borders.empty(10, 16)
    return panel
  }

  private fun Panel.findings(findings: List<Finding>?) {
    for (f in findings.orEmpty()) {
      row {
        icon(
            if (f.severity == "error") AllIcons.General.Error
            else if (f.severity == "warning") AllIcons.General.Warning
            else AllIcons.General.Information,
        )
        val line = f.line
        if (line != null && line > 0) link(f.message) { onOpenText(line) }
        else text(escape(f.message))
      }
    }
  }

  private fun Panel.field(f: FormField, removable: Boolean, depth: Int) {
    val path = normalizePath(f.path)
    val canRemove = removable || (f.set && !f.required && !f.readOnly)
    val title = f.label.ifEmpty { f.key } + if (f.required) " *" else ""

    if (f.unknown) {
      row("$title:") {
            text(escape(display(f.value))).applyToComponent {
              font = JBUI.Fonts.create("Monospaced", font.size)
            }
            if (canRemove) remove(path, f.label.ifEmpty { f.key })
          }
          .rowComment("The schema doesn't describe this setting.")
      findings(f.findings)
      return
    }

    if (!f.isContainer) {
      val row =
          row("$title:") {
            cell(control(f, path)).align(AlignX.FILL).resizableColumn()
            if (canRemove) remove(path, f.label.ifEmpty { f.key })
          }
      f.description?.takeIf { it.isNotBlank() }?.let { row.rowComment(escape(it)) }
      findings(f.findings)
      return
    }

    val id = keyOf(path, "group")
    // A setting's object is open; a list item or map entry is collapsed unless it has findings.
    val open = expanded[id] ?: (!removable || countFindings(f) > 0)
    val heading = buildString {
      append(title)
      summary(f).takeIf { it.isNotEmpty() }?.let { append(" — ").append(it) }
      countFindings(f)
          .takeIf { it > 0 }
          ?.let { append(" (").append(it).append(if (it == 1) " finding)" else " findings)") }
    }
    val group =
        collapsibleGroup(heading) {
          f.description?.takeIf { it.isNotBlank() }?.let { row { comment(escape(it)) } }
          if (canRemove) row { remove(path, f.label.ifEmpty { f.key }, text = true) }
          findings(f.findings)
          when (f.type) {
            "object" -> for (c in f.fields.orEmpty()) field(c, removable = false, depth = depth + 1)
            else -> {
              val children = if (f.type == "list") f.items.orEmpty() else f.entries.orEmpty()
              for (c in children) {
                if (c.isContainer) {
                  field(c, removable = true, depth = depth + 1)
                } else {
                  val cpath = normalizePath(c.path)
                  val item: Row.() -> Unit = {
                    cell(control(c, cpath)).align(AlignX.FILL).resizableColumn()
                    remove(cpath, if (f.type == "map") c.key else "item ${c.label}")
                  }
                  if (f.type == "map") row("${c.key}:", item) else row(init = item)
                  findings(c.findings)
                }
              }
              if (!f.readOnly && !disabled) adder(f, path)
            }
          }
        }
    group.expanded = open
    group.addExpandedListener { expanded[id] = it }
  }

  private fun Row.remove(path: List<Any>, what: String, text: Boolean = false) {
    if (disabled) return
    if (text) {
      link("Remove $what") { onEdit(listOf(FormChange(path, null))) }
      return
    }
    val button =
        InplaceButton(
            IconButton("Remove $what", AllIcons.General.Remove, AllIcons.General.Remove),
        ) {
          onEdit(listOf(FormChange(path, null)))
        }
    button.putClientProperty(KEY, keyOf(path, "remove"))
    cell(button)
  }

  /** The text field or combo box for a text, number, enum or boolean field. */
  private fun control(f: FormField, path: List<Any>): JComponent {
    val off = disabled || f.readOnly
    val current = display(f.value)
    val key = keyOf(path)
    val choices =
        when (f.type) {
          "enum" -> f.enum.orEmpty()
          "boolean" -> listOf("true", "false")
          else -> null
        }

    if (choices != null && !(f.allowOther || (f.reference && f.type == "boolean"))) {
      val items = buildList {
        add("")
        addAll(choices)
        if (current.isNotEmpty() && current !in choices) add(current)
      }
      val combo = ComboBox(items.toTypedArray())
      combo.renderer =
          textListCellRenderer<String?> { value ->
            if (value.isNullOrEmpty()) (if (f.required) "Choose…" else "(not set)") else value
          }
      combo.selectedItem = current
      combo.isEnabled = !off
      combo.putClientProperty(KEY, key)
      combo.addActionListener { commit(f, path, (combo.selectedItem as? String).orEmpty(), combo) }
      return combo
    }

    if (choices != null) {
      // Any listed value, or another typed in: a custom provider, a glob, a ${VAR} reference.
      val combo = ComboBox(choices.toTypedArray())
      combo.isEditable = true
      combo.selectedItem = current
      combo.isEnabled = !off
      combo.putClientProperty(KEY, key)
      (combo.editor.editorComponent as? JComponent)?.putClientProperty(KEY, key)
      (combo.editor.editorComponent as? JBTextField)?.emptyText?.text =
          if (f.reference) "A value or \${VAR}"
          else if (f.required) "Choose or enter a value" else "(not set)"
      val send = { commit(f, path, combo.editor.item?.toString().orEmpty(), combo) }
      combo.addActionListener { send() }
      combo.editor.editorComponent.addFocusListener(
          object : FocusAdapter() {
            override fun focusLost(e: FocusEvent) = send()
          },
      )
      return combo
    }

    val field = JBTextField(current)
    field.isEnabled = !off
    field.isEditable = !off
    field.putClientProperty(KEY, key)
    field.emptyText.text =
        when {
          f.secret -> "\${VAR}"
          f.reference -> "A value or \${VAR}"
          else -> ""
        }
    field.addActionListener { commit(f, path, field.text, field) }
    field.addFocusListener(
        object : FocusAdapter() {
          override fun focusLost(e: FocusEvent) = commit(f, path, field.text, field)
        },
    )
    return field
  }

  /** Sends the value raw parses to, or shows why it can't. */
  private fun commit(f: FormField, path: List<Any>, raw: String, at: JComponent) {
    if (disabled || f.readOnly) return
    when (val p = parse(f, raw)) {
      is Parsed.Error -> {
        at.putClientProperty("JComponent.outline", "error")
        at.repaint()
        balloon(at, p.message)
      }
      is Parsed.Value -> {
        at.putClientProperty("JComponent.outline", null)
        if (unchanged(f, p.value)) return
        if (!sent.add(keyOf(path) + "=" + gson.toJson(p.value))) return
        onEdit(listOf(FormChange(path, p.value)))
      }
    }
  }

  /** The row that adds a list item or map entry. */
  private fun Panel.adder(f: FormField, path: List<Any>) {
    val template = f.template
    val isMap = f.type == "map"
    val scalarItem = !isMap && template != null && !template.isContainer
    if (!isMap && !scalarItem) {
      row {
        button("Add Item") {
          onEdit(listOf(FormChange(path + (f.items?.size ?: 0), initialValue(template))))
        }
      }
      return
    }
    val taken =
        if (isMap) f.entries.orEmpty().map { it.key }.toSet()
        else f.items.orEmpty().map { display(it.value) }.toSet()
    val offered =
        (if (isMap) f.keys.orEmpty() else template?.enum.orEmpty()).filter { it !in taken }
    row {
      val input: JComponent
      val text: () -> String
      if (offered.isNotEmpty()) {
        // What the workspace has, or any other value typed in.
        val combo = ComboBox(offered.toTypedArray())
        combo.isEditable = true
        combo.selectedItem = null
        (combo.editor.editorComponent as? JBTextField)?.emptyText?.text =
            if (isMap) "New key" else "New item"
        combo.putClientProperty(KEY, keyOf(path, "add"))
        (combo.editor.editorComponent as? JComponent)?.putClientProperty(KEY, keyOf(path, "add"))
        input = combo
        text = { combo.editor.item?.toString().orEmpty() }
      } else {
        val field = JBTextField()
        field.emptyText.text = if (isMap) "New key" else "New item"
        field.putClientProperty(KEY, keyOf(path, "add"))
        input = field
        text = { field.text }
      }
      val add = add@{
        val raw = text().trim()
        if (raw.isEmpty()) return@add
        if (isMap) {
          if (raw in taken) {
            balloon(input, "$raw is already there.")
            return@add
          }
          onEdit(listOf(FormChange(path + raw, initialValue(template))))
          return@add
        }
        when (val p = parse(template!!, raw)) {
          is Parsed.Error -> balloon(input, p.message)
          is Parsed.Value -> onEdit(listOf(FormChange(path + (f.items?.size ?: 0), p.value)))
        }
      }
      cell(input).align(AlignX.FILL).resizableColumn()
      (input as? JBTextField)?.addActionListener { add() }
      ((input as? ComboBox<*>)?.editor?.editorComponent as? JBTextField)?.addActionListener {
        add()
      }
      button("Add") { add() }
    }
  }

  private fun balloon(at: JComponent, message: String) {
    JBPopupFactory.getInstance()
        .createHtmlTextBalloonBuilder(escape(message), MessageType.ERROR, null)
        .setFadeoutTime(4000)
        .createBalloon()
        .show(RelativePoint.getSouthWestOf(at), Balloon.Position.below)
  }

  companion object {
    /** Identifies a control across renders, to keep focus where it was. */
    const val KEY = "eventSpec.formKey"
    private val gson = Gson()

    fun keyOf(path: List<Any>, part: String = "value") = "$part:${gson.toJson(path)}"

    private fun escape(s: String) = StringUtil.escapeXmlEntities(s)

    /** The focused control's key and caret, before a render. */
    fun focusedKey(): Pair<String, Int>? {
      val owner =
          KeyboardFocusManager.getCurrentKeyboardFocusManager().focusOwner as? JComponent
              ?: return null
      val key = owner.getClientProperty(KEY) as? String ?: return null
      return key to ((owner as? JTextComponent)?.caretPosition ?: -1)
    }

    /** Focuses the control that had the focus before the render. */
    fun refocus(root: JComponent, focused: Pair<String, Int>?) {
      if (focused == null) return
      val target =
          UIUtil.uiTraverser(root).filter(JComponent::class.java).firstOrNull {
            it.getClientProperty(KEY) == focused.first &&
                (it is JTextComponent || it !is ComboBox<*> || !it.isEditable)
          } ?: return
      target.requestFocusInWindow()
      if (target is JTextComponent && focused.second >= 0)
          target.caretPosition = minOf(focused.second, target.document.length)
    }
  }
}
