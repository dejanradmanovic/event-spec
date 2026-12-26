// The Event Spec tool window: Events, Sources and Destinations tabs, from the server's catalog.
package io.eventspec.intellij

import com.intellij.icons.AllIcons
import com.intellij.ide.DefaultTreeExpander
import com.intellij.openapi.actionSystem.ActionManager
import com.intellij.openapi.actionSystem.ActionPlaces
import com.intellij.openapi.actionSystem.DataKey
import com.intellij.openapi.actionSystem.DataSink
import com.intellij.openapi.actionSystem.DefaultActionGroup
import com.intellij.openapi.actionSystem.PlatformDataKeys
import com.intellij.openapi.actionSystem.UiDataProvider
import com.intellij.openapi.application.EDT
import com.intellij.openapi.options.ShowSettingsUtil
import com.intellij.openapi.project.DumbAware
import com.intellij.openapi.project.Project
import com.intellij.openapi.ui.SimpleToolWindowPanel
import com.intellij.openapi.vcs.changes.ChangeListListener
import com.intellij.openapi.wm.ToolWindow
import com.intellij.openapi.wm.ToolWindowFactory
import com.intellij.ui.ColoredTreeCellRenderer
import com.intellij.ui.DoubleClickListener
import com.intellij.ui.JBColor
import com.intellij.ui.PopupHandler
import com.intellij.ui.ScrollPaneFactory
import com.intellij.ui.SearchTextField
import com.intellij.ui.SimpleTextAttributes
import com.intellij.ui.TreeSpeedSearch
import com.intellij.ui.content.ContentFactory
import com.intellij.ui.treeStructure.Tree
import com.intellij.util.Alarm
import com.intellij.util.ui.JBUI
import com.intellij.util.ui.UIUtil
import com.intellij.util.ui.components.BorderLayoutPanel
import java.awt.event.KeyAdapter
import java.awt.event.KeyEvent
import java.awt.event.MouseEvent
import javax.swing.Icon
import javax.swing.JLabel
import javax.swing.JTree
import javax.swing.event.DocumentEvent
import javax.swing.tree.DefaultMutableTreeNode
import javax.swing.tree.DefaultTreeModel
import javax.swing.tree.TreePath
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** The catalog item an action is for, from the tool window. */
val CATALOG_NODE: DataKey<CatalogNode> = DataKey.create("eventSpec.catalogNode")

const val TOOL_WINDOW_ID = "Event Spec"

enum class CatalogTab(val title: String, val toolbar: String) {
  EVENTS("Events", "EventSpec.EventsToolbar"),
  SOURCES("Sources", "EventSpec.SourcesToolbar"),
  DESTINATIONS("Destinations", "EventSpec.DestinationsToolbar"),
}

class EventSpecToolWindowFactory : ToolWindowFactory, DumbAware {
  // In a project with an event-spec.yaml; New Workspace shows it in one without.
  override fun shouldBeAvailable(project: Project) =
      EventSpecProject.getInstance(project).rootNow() != null

  override fun createToolWindowContent(project: Project, toolWindow: ToolWindow) {
    val factory = ContentFactory.getInstance()
    for (tab in CatalogTab.entries) {
      val panel = CatalogPanel(project, tab)
      val content = factory.createContent(panel, tab.title, false)
      content.setDisposer(panel)
      content.preferredFocusableComponent = panel.tree
      toolWindow.contentManager.addContent(content)
    }
  }
}

fun iconOf(icon: NodeIcon): Icon =
    when (icon) {
      NodeIcon.NAMESPACE -> AllIcons.Nodes.Folder
      NodeIcon.EVENT -> AllIcons.Nodes.Tag
      NodeIcon.DRAFT -> AllIcons.Actions.Edit
      NodeIcon.ACTIVE -> AllIcons.RunConfigurations.TestPassed
      NodeIcon.DEPRECATED -> AllIcons.General.Warning
      NodeIcon.DELETED -> AllIcons.Actions.GC
      NodeIcon.VERSION -> AllIcons.FileTypes.Yaml
      NodeIcon.USAGE -> AllIcons.Nodes.Method
      NodeIcon.UNCALLED -> AllIcons.General.Warning
      NodeIcon.LOCATION -> AllIcons.General.Locate
      NodeIcon.SOURCE -> AllIcons.Nodes.Module
      NodeIcon.DESTINATION -> AllIcons.Webreferences.Server
    }

class CatalogPanel(private val project: Project, val tab: CatalogTab) :
    SimpleToolWindowPanel(true, true), UiDataProvider, com.intellij.openapi.Disposable {
  private val model = DefaultTreeModel(DefaultMutableTreeNode())
  val tree = Tree(model)
  private val status = JLabel()
  private val search = SearchTextField(false)
  private val alarm = Alarm(Alarm.ThreadToUse.SWING_THREAD, this)
  private val service = EventSpecProject.getInstance(project)
  private var filter = ""

  init {
    tree.isRootVisible = false
    tree.showsRootHandles = true
    tree.cellRenderer = Renderer()
    TreeSpeedSearch.installOn(tree)
    PopupHandler.installPopupMenu(tree, "EventSpec.CatalogPopup", ActionPlaces.TOOLWINDOW_POPUP)
    object : DoubleClickListener() {
          override fun onDoubleClick(event: MouseEvent): Boolean {
            val node = nodeAt(tree.getPathForLocation(event.x, event.y)) ?: return false
            if (node.uri == null) return false
            open(node)
            return true
          }
        }
        .installOn(tree)
    tree.addKeyListener(
        object : KeyAdapter() {
          override fun keyPressed(e: KeyEvent) {
            if (e.keyCode == KeyEvent.VK_ENTER)
                selected()
                    ?.takeIf { it.uri != null }
                    ?.let {
                      open(it)
                      e.consume()
                    }
          }
        },
    )

    val group = ActionManager.getInstance().getAction(tab.toolbar) as DefaultActionGroup
    val bar =
        ActionManager.getInstance()
            .createActionToolbar(ActionPlaces.TOOLWINDOW_TOOLBAR_BAR, group, true)
    bar.targetComponent = this
    val top = BorderLayoutPanel().addToTop(bar.component)
    status.border = JBUI.Borders.empty(2, 8)
    status.foreground = UIUtil.getContextHelpForeground()
    if (tab == CatalogTab.EVENTS) {
      search.textEditor.emptyText.text = "Search: namespace/name or event name"
      search.addDocumentListener(
          object : com.intellij.ui.DocumentAdapter() {
            override fun textChanged(e: DocumentEvent) {
              filter = search.text
              render()
            }
          },
      )
      top.addToCenter(search).addToBottom(status)
    } else {
      top.addToBottom(status)
    }
    toolbar = top
    setContent(ScrollPaneFactory.createScrollPane(tree, true))

    val bus = project.messageBus.connect(this)
    bus.subscribe(CatalogListener.TOPIC, CatalogListener { reloadSoon() })
    bus.subscribe(
        ChangeListListener.TOPIC,
        object : ChangeListListener {
          override fun changeListUpdateDone() {
            alarm.cancelAllRequests()
            alarm.addRequest({ render() }, 100)
          }
        },
    )
    reloadSoon(0)
  }

  /** Focuses the search box of the Events tab. */
  fun focusSearch() = search.requestFocusInWindow()

  private fun reloadSoon(delay: Int = 150) {
    alarm.cancelAllRequests()
    alarm.addRequest({ reload() }, delay)
  }

  private fun reload() {
    service.scope.launch {
      val error =
          try {
            service.refreshCatalog()
            null
          } catch (e: Exception) {
            e.message ?: e.toString()
          }
      withContext(Dispatchers.EDT) { render(error) }
    }
  }

  private fun render(error: String? = null) {
    val c = service.catalog
    val states = fileStates(project)
    val nodes =
        when {
          error != null || c == null -> emptyList()
          tab == CatalogTab.EVENTS -> eventNodes(c, filter, states)
          tab == CatalogTab.SOURCES -> sourceNodes(c, states)
          else -> destinationNodes(c, states)
        }
    val expanded = expandedIds()
    val selectedId = selected()?.id
    val root = DefaultMutableTreeNode()
    fun add(parent: DefaultMutableTreeNode, n: CatalogNode) {
      val child = DefaultMutableTreeNode(n)
      parent.add(child)
      n.children.forEach { add(child, it) }
    }
    nodes.forEach { add(root, it) }
    model.setRoot(root)
    restore(root, expanded, selectedId)

    status.text =
        when {
          service.rootNow() == null -> ""
          error != null -> error
          c == null -> ""
          tab == CatalogTab.EVENTS ->
              listOfNotNull("Registry: ${registryLabel(c.registry)}", c.registry?.error)
                  .joinToString(" — ")
          else -> ""
        }
    status.foreground =
        if (error != null || c?.registry?.error != null) JBColor.RED
        else UIUtil.getContextHelpForeground()
    status.isVisible = status.text.isNotEmpty()

    val empty = tree.emptyText
    empty.clear()
    when {
      service.rootNow() == null -> {
        empty.appendLine("This project has no $WORKSPACE_FILE.")
        empty.appendLine("New Workspace", SimpleTextAttributes.LINK_PLAIN_ATTRIBUTES) {
          runAction("EventSpec.NewWorkspace")
        }
      }
      error != null -> {
        empty.appendLine("The language server isn't running.")
        empty.appendLine("Settings", SimpleTextAttributes.LINK_PLAIN_ATTRIBUTES) {
          ShowSettingsUtil.getInstance()
              .showSettingsDialog(project, EventSpecConfigurable::class.java)
        }
        empty.appendLine("Restart", SimpleTextAttributes.LINK_PLAIN_ATTRIBUTES) {
          service.restart()
        }
      }
      tab == CatalogTab.EVENTS && filter.isNotBlank() ->
          empty.appendLine("No event matches “$filter”.")
      tab == CatalogTab.EVENTS -> {
        empty.appendLine("No events yet.")
        empty.appendLine("New Event", SimpleTextAttributes.LINK_PLAIN_ATTRIBUTES) {
          runAction("EventSpec.NewEvent")
        }
      }
      tab == CatalogTab.SOURCES -> {
        empty.appendLine("No sources yet.")
        empty.appendLine("New Source", SimpleTextAttributes.LINK_PLAIN_ATTRIBUTES) {
          runAction("EventSpec.NewSource")
        }
      }
      else -> {
        empty.appendLine("No destinations yet.")
        empty.appendLine("New Destination", SimpleTextAttributes.LINK_PLAIN_ATTRIBUTES) {
          runAction("EventSpec.NewDestination")
        }
      }
    }
  }

  private fun runAction(id: String) {
    val action = ActionManager.getInstance().getAction(id) ?: return
    ActionManager.getInstance()
        .tryToExecute(action, null, tree, ActionPlaces.TOOLWINDOW_CONTENT, true)
  }

  private fun expandedIds(): Set<String> {
    val ids = mutableSetOf<String>()
    val root = model.root as DefaultMutableTreeNode
    tree.getExpandedDescendants(TreePath(root))?.toList()?.forEach { path ->
      nodeAt(path)?.let { ids += it.id }
    }
    return ids
  }

  private fun restore(root: DefaultMutableTreeNode, expanded: Set<String>, selectedId: String?) {
    val first = expanded.isEmpty()
    for (child in root.depthFirstEnumeration().toList().reversed()) {
      val node = (child as DefaultMutableTreeNode).userObject as? CatalogNode ?: continue
      val path = TreePath(child.path)
      if (
          node.id in expanded ||
              (first && node.expanded) ||
              (filter.isNotBlank() && node.has("namespace"))
      ) {
        tree.expandPath(path)
      }
      if (node.id == selectedId) tree.selectionPath = path
    }
  }

  fun selected(): CatalogNode? = nodeAt(tree.selectionPath)

  private fun nodeAt(path: TreePath?): CatalogNode? =
      (path?.lastPathComponent as? DefaultMutableTreeNode)?.userObject as? CatalogNode

  private fun open(node: CatalogNode) {
    val uri = node.uri ?: return
    service.scope.launch { runReporting(project) { openUri(project, uri, node.line) } }
  }

  override fun uiDataSnapshot(sink: DataSink) {
    selected()?.let { sink[CATALOG_NODE] = it }
    sink[PlatformDataKeys.TREE_EXPANDER] = DefaultTreeExpander(tree)
  }

  override fun dispose() {}

  private class Renderer : ColoredTreeCellRenderer() {
    override fun customizeCellRenderer(
        tree: JTree,
        value: Any?,
        selected: Boolean,
        expanded: Boolean,
        leaf: Boolean,
        row: Int,
        hasFocus: Boolean,
    ) {
      val node = (value as? DefaultMutableTreeNode)?.userObject as? CatalogNode ?: return
      icon = iconOf(node.icon)
      append(
          node.label,
          if (node.warning) SimpleTextAttributes(SimpleTextAttributes.STYLE_PLAIN, JBColor.ORANGE)
          else SimpleTextAttributes.REGULAR_ATTRIBUTES,
      )
      val notes =
          listOfNotNull(
              node.description.takeIf { it.isNotEmpty() },
              when {
                node.has("uncommitted") -> "uncommitted"
                node.has("changed") -> "changed"
                else -> null
              },
          )
      if (notes.isNotEmpty())
          append("  " + notes.joinToString(" · "), SimpleTextAttributes.GRAYED_ATTRIBUTES)
      toolTipText = node.tooltip
    }
  }
}

/** The tool window's panel for tab, when it's open. */
fun catalogPanel(project: Project, tab: CatalogTab): CatalogPanel? {
  val window =
      com.intellij.openapi.wm.ToolWindowManager.getInstance(project).getToolWindow(TOOL_WINDOW_ID)
          ?: return null
  return window.contentManager.contents
      .map { it.component }
      .filterIsInstance<CatalogPanel>()
      .firstOrNull { it.tab == tab }
}
