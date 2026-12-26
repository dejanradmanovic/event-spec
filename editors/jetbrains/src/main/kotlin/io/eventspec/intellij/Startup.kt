// Shows the tool window once the IDE has indexed the project, in which a workspace below the
// project's folder, as in a monorepo, can be found.
package io.eventspec.intellij

import com.intellij.openapi.application.EDT
import com.intellij.openapi.project.DumbService
import com.intellij.openapi.project.Project
import com.intellij.openapi.startup.ProjectActivity
import com.intellij.openapi.wm.ToolWindowManager
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

class EventSpecStartup : ProjectActivity {
  override suspend fun execute(project: Project) {
    DumbService.getInstance(project).runWhenSmart {
      val service = EventSpecProject.getInstance(project)
      service.scope.launch {
        if (service.rootNow() == null) return@launch
        withContext(Dispatchers.EDT) {
          ToolWindowManager.getInstance(project).getToolWindow(TOOL_WINDOW_ID)?.isAvailable = true
        }
      }
    }
  }
}
