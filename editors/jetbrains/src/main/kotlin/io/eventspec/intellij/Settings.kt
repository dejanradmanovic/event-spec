// Settings ▸ Tools ▸ Event Spec: the executable that runs the language server.
package io.eventspec.intellij

import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.components.BaseState
import com.intellij.openapi.components.Service
import com.intellij.openapi.components.SimplePersistentStateComponent
import com.intellij.openapi.components.State
import com.intellij.openapi.components.Storage
import com.intellij.openapi.fileChooser.FileChooserDescriptorFactory
import com.intellij.openapi.options.BoundSearchableConfigurable
import com.intellij.openapi.project.ProjectManager
import com.intellij.openapi.ui.DialogPanel
import com.intellij.ui.dsl.builder.AlignX
import com.intellij.ui.dsl.builder.bindText
import com.intellij.ui.dsl.builder.panel

class EventSpecSettingsState : BaseState() {
  var serverPath by string("")
}

@Service(Service.Level.APP)
@State(name = "EventSpecSettings", storages = [Storage("event-spec.xml")])
class EventSpecSettings :
    SimplePersistentStateComponent<EventSpecSettingsState>(EventSpecSettingsState()) {
  var serverPath: String
    get() = state.serverPath.orEmpty()
    set(value) {
      state.serverPath = value
    }

  companion object {
    val instance: EventSpecSettings
      get() = ApplicationManager.getApplication().getService(EventSpecSettings::class.java)
  }
}

class EventSpecConfigurable :
    BoundSearchableConfigurable("Event Spec", "Event Spec", "io.event-spec.settings") {
  override fun createPanel(): DialogPanel {
    val settings = EventSpecSettings.instance
    return panel {
      row("Server path:") {
        textFieldWithBrowseButton(
                FileChooserDescriptorFactory.singleFile().withTitle("The event-spec Executable"),
            )
            .bindText(settings::serverPath)
            .align(AlignX.FILL)
            .comment(
                "The <code>event-spec</code> executable that runs the language server. " +
                    "Empty: <code>event-spec</code> on <code>PATH</code>.",
            )
      }
    }
  }

  // A new path takes effect at once: restart each open project's server.
  override fun apply() {
    val before = EventSpecSettings.instance.serverPath
    super.apply()
    if (EventSpecSettings.instance.serverPath != before) {
      for (project in ProjectManager.getInstance().openProjects) {
        EventSpecProject.getInstance(project).restart()
      }
    }
  }
}
