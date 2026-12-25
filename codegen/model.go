package codegen

import "time"

// TemplateData is the top-level data passed to struct-declaration templates (eventspec.go, index.ts).
type TemplateData struct {
	Workspace   string
	Source      string
	Package     string // output package name from source config (e.g. "@my-company/analytics")
	GeneratedAt time.Time
	Events      []EventTemplateData
	Lang        LangConfig
	// Destinations are the source's destinations, sorted by name; none when generating
	// without a source, or for a source that lists none.
	Destinations []DestinationTemplateData
}

// DestinationTemplateData is one of a source's destinations, with the identifiers the
// generated code declares for it.
type DestinationTemplateData struct {
	Name       string // the destination's name, as events refer to it: "amplitude-eu"
	Field      string // the language's field name for its provider: "amplitudeEu"
	Pascal     string // "AmplitudeEu"
	UpperSnake string // "AMPLITUDE_EU"
}

// EventTemplateData is the per-event data passed to per-event templates.
type EventTemplateData struct {
	NameRaw        string // "product_viewed"
	NameDisplay    string // "Product Viewed"
	EventName      string // canonical event name sent to providers
	Version        string // "1-0-0"
	Description    string
	Status         string // "draft" | "active" | "deprecated" | "deleted"
	Type           string // "track" | "identify" | "group" | "page" | "alias"
	IsDeprecated   bool   // true when Status == "deprecated"
	IsDraft        bool   // true when Status == "draft"
	MethodName     string // language-adapted method name
	ClassName      string // language-adapted type name for the event
	ParamsTypeName string // "ProductViewedProperties"
	HasProps       bool
	RequiredProps  []PropTemplateData
	OptionalProps  []PropTemplateData
	Destinations   []string // the spec's destinations; empty means every provider
	// ContextProperties is the spec's context_properties: the context attributes the event
	// carries, each required. Empty means every attribute, none required.
	ContextProperties []string
	// PropertyPriority is the spec's property_priority when it isn't the default:
	// "context_wins" or "merge"; "" for event_wins.
	PropertyPriority string
	// ProviderOverrides is the spec's provider_overrides, sorted by key.
	ProviderOverrides []ProviderOverrideTemplateData

	// Hook settings from the spec's hooks block, for the generated event catalog.
	HasSampling      bool    // hooks.sampling is set
	SamplingStrategy string  // "user_id_hash" | "random" | "none"
	SamplingRate     float64 // 0.0-1.0
	ValidationMode   string  // "strict" | "warn"; strict when unset
}

// ProviderOverrideTemplateData is one entry of an event's provider_overrides.
type ProviderOverrideTemplateData struct {
	Key         string               // a destination name or a provider type name: "ga4"
	EventName   string               // the event name that destination gets; "" keeps it
	PropertyMap []PropertyRenameData // sorted by From
}

// PropertyRenameData renames one property for a destination.
type PropertyRenameData struct {
	From string // the name the spec declares
	To   string // the name the destination gets
}

// Scoped reports whether the spec sets call options: destinations, context properties,
// a property priority other than the default, or provider overrides.
func (e EventTemplateData) Scoped() bool {
	return len(e.Destinations) > 0 || len(e.ContextProperties) > 0 || e.PropertyPriority != "" ||
		len(e.ProviderOverrides) > 0
}

// AllProps returns the required properties, then the optional ones.
func (e EventTemplateData) AllProps() []PropTemplateData {
	return append(append([]PropTemplateData{}, e.RequiredProps...), e.OptionalProps...)
}

// CatalogEvents returns the events the generated catalog lists: track events, which the
// hooks look up by event name. Identify, group, page and alias calls share a call name
// such as "$identify", so no single spec describes them.
func (td TemplateData) CatalogEvents() []EventTemplateData {
	var out []EventTemplateData
	for _, ev := range td.Events {
		if ev.Type == "track" {
			out = append(out, ev)
		}
	}
	return out
}

// PropTemplateData is the per-property data used in templates.
type PropTemplateData struct {
	NameRaw      string // "product_id"
	NameField    string // language-adapted field name: "productId", "ProductId"
	TypeNative   string // language-native base type (or enum type name if IsEnum)
	TypeOptional string // language-idiomatic optional wrapper: "*string", "string | undefined"
	Required     bool
	Enum         []string
	IsEnum       bool
	EnumTypeName string // e.g. "ProductViewedCategory"
	Description  string

	// Schema constraints from the spec, for the generated event catalog.
	SchemaType string   // spec type: "string" | "number" | "integer" | "boolean" | "object" | "array"
	Pattern    string   // regex, string properties only
	Minimum    *float64 // inclusive lower bound
	Maximum    *float64 // inclusive upper bound
}

// AnySampling reports whether any of events sets hooks.sampling.
func AnySampling(events []EventTemplateData) bool {
	for _, ev := range events {
		if ev.HasSampling {
			return true
		}
	}
	return false
}
