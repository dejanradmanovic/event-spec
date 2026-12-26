// The dialogs the New actions ask what the server needs in.
package io.eventspec.intellij

import com.intellij.openapi.project.Project
import com.intellij.openapi.ui.DialogWrapper
import com.intellij.ui.dsl.builder.AlignX
import com.intellij.ui.dsl.builder.MutableProperty
import com.intellij.ui.dsl.builder.bindItem
import com.intellij.ui.dsl.builder.bindText
import com.intellij.ui.dsl.builder.panel
import com.intellij.ui.dsl.listCellRenderer.textListCellRenderer
import com.intellij.ui.layout.selectedValueMatches
import javax.swing.JComponent

private val eventRef = Regex("^[a-z0-9_-]+/[a-z0-9_-]+$", RegexOption.IGNORE_CASE)

private val registryDescriptions =
    mapOf(
        "local" to "In this repository",
        "git" to "In a tracking plan repository, read through git",
        "server" to "On an event-spec registry server",
    )

val bumpDescriptions =
    mapOf(
        "major" to "A breaking change, such as a removed or retyped property",
        "minor" to "A compatible addition, such as a new optional property",
        "patch" to "A fix that changes no property, such as a description",
    )

private fun describedRenderer(descriptions: Map<String, String>) =
    textListCellRenderer<String?> { v ->
      v?.let { descriptions[it]?.let { d -> "$it — $d" } ?: it } ?: ""
    }

class NewWorkspaceDialog(project: Project, folder: String, modes: List<String>) :
    DialogWrapper(project) {
  var name = folder
  var registry = modes.firstOrNull() ?: "local"
  var remote = ""
  var url = ""
  private val modes = modes.ifEmpty { listOf("local", "git", "server") }

  init {
    title = "New Event Spec Workspace"
    init()
  }

  override fun createCenterPanel(): JComponent = panel {
    row("Name:") { textField().bindText(::name).align(AlignX.FILL).focused() }
    lateinit var mode: com.intellij.ui.dsl.builder.Cell<com.intellij.openapi.ui.ComboBox<String>>
    row("Event specs:") {
      mode =
          comboBox(modes, describedRenderer(registryDescriptions))
              .bindItem({ registry }, { registry = it ?: "local" })
    }
    row("Git remote:") {
          textField()
              .bindText(::remote)
              .align(AlignX.FILL)
              .comment(
                  "The tracking plan repository, such as git@github.com:acme/tracking-plan.git",
              )
              .validationOnApply {
                if (mode.component.selectedItem == "git" && it.text.isBlank())
                    error("Enter the git remote.")
                else null
              }
        }
        .visibleIf(mode.component.selectedValueMatches { it == "git" })
    row("Server URL:") {
          textField()
              .bindText(::url)
              .align(AlignX.FILL)
              .comment("The event-spec registry server, such as https://registry.acme.dev")
              .validationOnApply {
                if (mode.component.selectedItem == "server" && it.text.isBlank())
                    error("Enter the server's URL.")
                else null
              }
        }
        .visibleIf(mode.component.selectedValueMatches { it == "server" })
  }

  fun args(): Map<String, String> = buildMap {
    put("name", name.trim())
    put("registry", registry)
    if (registry == "git") put("remote", remote.trim())
    if (registry == "server") put("url", url.trim())
  }
}

class NewEventDialog(project: Project, types: List<String>) : DialogWrapper(project) {
  var event = ""
  var type = types.firstOrNull() ?: "track"
  private val types = types.ifEmpty { listOf("track") }

  init {
    title = "New Event"
    init()
  }

  override fun createCenterPanel(): JComponent = panel {
    row("Event:") {
      textField()
          .bindText(::event)
          .align(AlignX.FILL)
          .focused()
          .comment("namespace/name, such as checkout/order_placed")
          .validationOnApply {
            if (eventRef.matches(it.text.trim())) null else error("Enter namespace/name.")
          }
    }
    row("Type:") { comboBox(types).bindItem({ type }, { type = it ?: "track" }) }
  }
}

/** A name and one of the server's choices, for a new source or destination. */
class NewNamedDialog(
    project: Project,
    dialogTitle: String,
    private val namePlaceholder: String,
    private val choiceLabel: String,
    choices: List<String>,
) : DialogWrapper(project) {
  var name = ""
  var choice = choices.firstOrNull().orEmpty()
  private val choices = choices

  init {
    title = dialogTitle
    init()
  }

  override fun createCenterPanel(): JComponent = panel {
    row("Name:") {
      textField()
          .bindText(::name)
          .align(AlignX.FILL)
          .focused()
          .comment("Such as $namePlaceholder")
          .validationOnApply { if (it.text.isBlank()) error("Enter a name.") else null }
    }
    row("$choiceLabel:") { comboBox(choices).bindItem({ choice }, { choice = it.orEmpty() }) }
  }
}

class NewVersionDialog(project: Project, what: String, bumps: List<String>) :
    DialogWrapper(project) {
  var bump = if ("minor" in bumps) "minor" else bumps.firstOrNull() ?: "minor"
  private val bumps = bumps.ifEmpty { listOf("major", "minor", "patch") }
  private val what = what

  init {
    title = "New Version"
    init()
  }

  override fun createCenterPanel(): JComponent = panel {
    row { label("The next version of $what. Which part of the version?") }
    buttonsGroup {
          for (b in bumps) {
            row { radioButton(b, b).comment(bumpDescriptions[b].orEmpty()) }
          }
        }
        .bind(MutableProperty({ bump }, { bump = it }), String::class.java)
  }
}
