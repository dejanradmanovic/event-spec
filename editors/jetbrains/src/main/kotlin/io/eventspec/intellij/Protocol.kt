// The language server's requests and results beyond the Language Server Protocol, as
// `event-spec lsp` documents them. Gson fills these from the server's JSON, so a field the
// server leaves out is null: read lists through orEmpty().
package io.eventspec.intellij

object Method {
  const val CATALOG = "event-spec/catalog"
  const val DOCUMENT = "event-spec/document"
  const val CATALOG_CHANGED = "event-spec/catalogChanged"
  const val CHOICES = "event-spec/choices"
  const val FORM = "event-spec/form"
  const val FORM_EDIT = "event-spec/formEdit"
}

/** The server's commands, run with workspace/executeCommand. */
object ServerCommand {
  const val VALIDATE = "event-spec.validate"
  const val GENERATE = "event-spec.generate"
  const val PULL = "event-spec.pull"
  const val PUBLISH = "event-spec.publish"
  const val INIT = "event-spec.init"
  const val NEW_EVENT = "event-spec.new.event"
  const val NEW_SOURCE = "event-spec.new.source"
  const val NEW_DESTINATION = "event-spec.new.destination"
  const val NEW_VERSION = "event-spec.new.version"
}

/** The URI scheme of a registry item without a file, read with event-spec/document. */
const val DOCUMENT_SCHEME = "event-spec"

const val WORKSPACE_FILE = "event-spec.yaml"

data class Catalog(
    val registry: CatalogRegistry? = null,
    val events: List<CatalogEvent>? = null,
    val sources: List<CatalogSource>? = null,
    val destinations: List<CatalogDestination>? = null,
)

data class CatalogRegistry(
    val mode: String? = null,
    val remote: String? = null,
    val ref: String? = null,
    val commit: String? = null,
    val url: String? = null,
    val error: String? = null,
)

data class CatalogEvent(
    val namespace: String = "",
    val name: String = "",
    val eventName: String? = null,
    val versions: List<CatalogVersion>? = null,
    val usage: List<CatalogUsage>? = null,
) {
  val id: String
    get() = "$namespace/$name"
}

data class CatalogVersion(
    val version: String = "",
    val status: String = "",
    val uri: String = "",
    val readOnly: Boolean = false,
    val published: Boolean? = null,
)

data class CatalogUsage(
    val source: String = "",
    val used: Boolean = false,
    val locations: List<CatalogLocation>? = null,
)

data class CatalogLocation(val uri: String = "", val line: Int = 0)

data class CatalogSource(
    val name: String = "",
    val language: String = "",
    val events: List<String>? = null,
    val uri: String = "",
    val readOnly: Boolean = false,
)

data class CatalogDestination(
    val name: String = "",
    val provider: String = "",
    val uri: String = "",
    val readOnly: Boolean = false,
)

data class Choices(
    val registryModes: List<String>? = null,
    val languages: List<String>? = null,
    val providers: List<String>? = null,
    val eventTypes: List<String>? = null,
    val statuses: List<String>? = null,
    val bumps: List<String>? = null,
)

/** What a scaffolding command returns: the file it wrote. */
data class ScaffoldResult(val path: String = "", val uri: String = "")

data class Finding(val severity: String = "", val message: String = "", val line: Int? = null)

data class FormField(
    /** Keys, and list indexes as numbers (Gson reads them as Double). Null on a template. */
    val path: List<Any>? = null,
    val key: String = "",
    val label: String = "",
    /** text, enum, boolean, number, list, map or object. */
    val type: String = "text",
    val description: String? = null,
    val required: Boolean = false,
    val enum: List<String>? = null,
    val allowOther: Boolean = false,
    val value: Any? = null,
    val set: Boolean = false,
    val secret: Boolean = false,
    val reference: Boolean = false,
    val readOnly: Boolean = false,
    val unknown: Boolean = false,
    val fields: List<FormField>? = null,
    val items: List<FormField>? = null,
    val entries: List<FormField>? = null,
    val template: FormField? = null,
    /** The keys a map's new entry is offered; it takes others too. */
    val keys: List<String>? = null,
    val findings: List<Finding>? = null,
) {
  val isContainer: Boolean
    get() = type == "object" || type == "list" || type == "map"
}

data class FormAction(
    val title: String = "",
    val command: String = "",
    val arguments: List<Any?>? = null,
)

data class Form(
    val uri: String = "",
    val kind: String = "",
    val readOnly: Boolean = false,
    val readOnlyReason: String? = null,
    val actions: List<FormAction>? = null,
    val fields: List<FormField>? = null,
    val findings: List<Finding>? = null,
)

data class FormChange(val path: List<Any>, val value: Any?)

/** A path as the server wants it: list indexes as integers, not Gson's doubles. */
fun normalizePath(path: List<Any>?): List<Any> =
    path.orEmpty().map { if (it is Number) it.toInt() else it }
