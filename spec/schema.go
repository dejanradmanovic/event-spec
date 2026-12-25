package spec

// EventStatus is the lifecycle state of an event spec.
type EventStatus string

// Valid EventStatus values.
const (
	StatusDraft      EventStatus = "draft"
	StatusActive     EventStatus = "active"
	StatusDeprecated EventStatus = "deprecated"
	StatusDeleted    EventStatus = "deleted"
)

// EventType is the analytics call type.
type EventType string

// Valid EventType values.
const (
	TypeTrack    EventType = "track"
	TypePage     EventType = "page"
	TypeIdentify EventType = "identify"
	TypeGroup    EventType = "group"
	TypeAlias    EventType = "alias"
)

// PropertyType is the JSON Schema-compatible property type.
type PropertyType string

// Valid PropertyType values.
const (
	PropertyTypeString  PropertyType = "string"
	PropertyTypeNumber  PropertyType = "number"
	PropertyTypeInteger PropertyType = "integer"
	PropertyTypeBoolean PropertyType = "boolean"
	PropertyTypeObject  PropertyType = "object"
	PropertyTypeArray   PropertyType = "array"
)

// SamplingStrategy determines how sampling decisions are made.
type SamplingStrategy string

// Valid SamplingStrategy values.
const (
	SamplingUserIDHash SamplingStrategy = "user_id_hash"
	SamplingRandom     SamplingStrategy = "random"
	SamplingNone       SamplingStrategy = "none"
)

// ValidationMode decides what the validation hook does with an event that
// fails its spec.
type ValidationMode string

// Valid ValidationMode values.
const (
	ValidationStrict ValidationMode = "strict" // block the event (the default)
	ValidationWarn   ValidationMode = "warn"   // log the violations and send the event
)

// PropertyPriority controls context vs event property collision resolution.
type PropertyPriority string

// Valid PropertyPriority values.
const (
	PriorityEventWins   PropertyPriority = "event_wins"
	PriorityContextWins PropertyPriority = "context_wins"
	PriorityMerge       PropertyPriority = "merge"
)

// SchemaVer is a parsed SchemaVer version string (e.g. "1-2-0").
// Hyphens distinguish event versions from SemVer used for CLI/SDK releases.
type SchemaVer struct {
	Major int
	Minor int
	Patch int
	Raw   string
}

// PropertyDef describes a single event property.
type PropertyDef struct {
	Type        PropertyType `yaml:"type" json:"type"`
	Required    bool         `yaml:"required" json:"required"`
	Description string       `yaml:"description,omitempty" json:"description,omitempty"`
	Enum        []string     `yaml:"enum,omitempty" json:"enum,omitempty"`
	Pattern     string       `yaml:"pattern,omitempty" json:"pattern,omitempty"`
	Minimum     *float64     `yaml:"minimum,omitempty" json:"minimum,omitempty"`
	Maximum     *float64     `yaml:"maximum,omitempty" json:"maximum,omitempty"`
	Default     any          `yaml:"default,omitempty" json:"default,omitempty"`
	Aliases     []string     `yaml:"aliases,omitempty" json:"aliases,omitempty"`
}

// ProviderOverride holds per-provider event name and property name mappings.
type ProviderOverride struct {
	EventName   string            `yaml:"event_name,omitempty" json:"event_name,omitempty"`
	PropertyMap map[string]string `yaml:"property_map,omitempty" json:"property_map,omitempty"`
}

// SamplingConfig declares the default sampling policy for an event.
type SamplingConfig struct {
	Strategy SamplingStrategy `yaml:"strategy" json:"strategy"`
	Rate     float64          `yaml:"rate" json:"rate"`
}

// ValidationConfig declares how the validation hook treats an event.
type ValidationConfig struct {
	Mode ValidationMode `yaml:"mode" json:"mode"`
}

// HookConfig holds an event's settings for the runtime hooks.
type HookConfig struct {
	Sampling   *SamplingConfig   `yaml:"sampling,omitempty" json:"sampling,omitempty"`
	Validation *ValidationConfig `yaml:"validation,omitempty" json:"validation,omitempty"`
}

// EventDef is the parsed representation of an event spec YAML file.
type EventDef struct {
	Schema            string                      `yaml:"$schema" json:"$schema"`
	Name              string                      `yaml:"name" json:"name"`
	DisplayName       string                      `yaml:"display_name,omitempty" json:"display_name,omitempty"`
	Description       string                      `yaml:"description,omitempty" json:"description,omitempty"`
	Version           string                      `yaml:"version" json:"version"`
	Changelog         string                      `yaml:"changelog,omitempty" json:"changelog,omitempty"`
	Status            EventStatus                 `yaml:"status" json:"status"`
	Namespace         string                      `yaml:"namespace" json:"namespace"`
	Tags              []string                    `yaml:"tags,omitempty" json:"tags,omitempty"`
	Owner             string                      `yaml:"owner,omitempty" json:"owner,omitempty"`
	Type              EventType                   `yaml:"type" json:"type"`
	EventName         string                      `yaml:"event_name" json:"event_name"`
	Required          bool                        `yaml:"required,omitempty" json:"required,omitempty"`
	Properties        map[string]PropertyDef      `yaml:"properties" json:"properties"`
	ContextProperties []string                    `yaml:"context_properties,omitempty" json:"context_properties,omitempty"`
	ProviderOverrides map[string]ProviderOverride `yaml:"provider_overrides,omitempty" json:"provider_overrides,omitempty"`
	Destinations      []string                    `yaml:"destinations,omitempty" json:"destinations,omitempty"`
	Hooks             *HookConfig                 `yaml:"hooks,omitempty" json:"hooks,omitempty"`
	PropertyPriority  PropertyPriority            `yaml:"property_priority,omitempty" json:"property_priority,omitempty"`

	// SourcePath is populated by the loader, not present in YAML.
	SourcePath string `yaml:"-" json:"-"`
	// UnknownFields lists the keys the loader ignored; the validator reports them.
	UnknownFields []UnknownField `yaml:"-" json:"-"`
}

// SamplingPolicy returns the event's hooks.sampling config, or nil.
func (d *EventDef) SamplingPolicy() *SamplingConfig {
	if d.Hooks == nil {
		return nil
	}
	return d.Hooks.Sampling
}

// ValidationPolicy returns the event's hooks.validation.mode, or
// ValidationStrict when none is set.
func (d *EventDef) ValidationPolicy() ValidationMode {
	if d.Hooks == nil || d.Hooks.Validation == nil || d.Hooks.Validation.Mode == "" {
		return ValidationStrict
	}
	return d.Hooks.Validation.Mode
}

// SourceOutput is the codegen output configuration for a source.
type SourceOutput struct {
	Path    string `yaml:"path" json:"path"`
	Package string `yaml:"package,omitempty" json:"package,omitempty"`
}

// SourceDef is the parsed representation of a source YAML file.
type SourceDef struct {
	// Schema names the file's JSON Schema, for editors: SchemaURL("source"). Optional.
	Schema         string            `yaml:"$schema,omitempty" json:"$schema,omitempty"`
	Name           string            `yaml:"name" json:"name"`
	Platform       string            `yaml:"platform,omitempty" json:"platform,omitempty"`
	Language       string            `yaml:"language" json:"language"`
	Events         []string          `yaml:"events" json:"events"`
	Destinations   []string          `yaml:"destinations,omitempty" json:"destinations,omitempty"`
	Output         SourceOutput      `yaml:"output" json:"output"`
	VersionPinning map[string]string `yaml:"version_pinning,omitempty" json:"version_pinning,omitempty"`
	// Audit holds this source's settings for event-spec audit; they take priority over
	// the workspace file's audit block.
	Audit AuditConfig `yaml:"audit,omitempty" json:"audit,omitempty"`

	// SourcePath is populated by the loader, not present in YAML.
	SourcePath string `yaml:"-" json:"-"`
	// UnknownFields lists the keys the loader ignored; the validator reports them.
	UnknownFields []UnknownField `yaml:"-" json:"-"`
}

// DestinationDef is the parsed representation of a destination YAML file.
type DestinationDef struct {
	// Schema names the file's JSON Schema, for editors: SchemaURL("destination"). Optional.
	Schema   string         `yaml:"$schema,omitempty" json:"$schema,omitempty"`
	Name     string         `yaml:"name" json:"name"`
	Provider string         `yaml:"provider" json:"provider"`
	Config   map[string]any `yaml:"config,omitempty" json:"config,omitempty"`

	// SourcePath is populated by the loader, not present in YAML.
	SourcePath string `yaml:"-" json:"-"`
	// UnknownFields lists the keys the loader ignored; the validator reports them.
	UnknownFields []UnknownField `yaml:"-" json:"-"`
}

// Registry mode constants.
const (
	RegistryModeLocal  = "local"  // specs live on the local filesystem (same repo)
	RegistryModeGit    = "git"    // specs live in a remote git repo; pull to local cache
	RegistryModeServer = "server" // specs served by a registry REST API
)

// RegistryConfig configures the event registry backend.
// Only the fields relevant to the active Mode are used; others are ignored.
type RegistryConfig struct {
	Mode string `yaml:"mode"` // local | git | server

	// git mode: remote repository settings.
	Remote string `yaml:"remote,omitempty"` // git clone URL of the shared tracking-plan repo
	Branch string `yaml:"branch,omitempty"` // branch to follow; each pull moves to its remote tip (default: main)
	// Ref pins the cache to an exact commit SHA or tag, overriding Branch.
	// It is resolved against the remote, so a branch name is accepted too and
	// follows that branch. Empty = follow Branch.
	Ref      string `yaml:"ref,omitempty"`
	CacheDir string `yaml:"cache_dir,omitempty"` // local clone path (default: ~/.event-spec/cache/<hash>)
	// SpecsDir (git mode only) is the path to the specs directory within the remote repo.
	// Resolved relative to the repo root. Defaults to "specs".
	// In local mode, specs_dir is declared at the workspace level instead.
	SpecsDir string `yaml:"specs_dir,omitempty"`

	// server mode: REST API endpoint.
	URL string `yaml:"url,omitempty"`

	// server mode: auth credentials.
	// APIKey is the raw value, env var name, or file path depending on APIKeySecretType.
	APIKey           string `yaml:"api_key,omitempty"`
	APIKeySecretType string `yaml:"api_key_secret_type,omitempty"` // env_var | file | inline
}

// AuditConfig holds settings for the audit command, in the workspace file or a source.
// All fields are optional. A flag wins over a source's settings, and a source's over the
// workspace file's; the CLI applies built-in defaults last.
type AuditConfig struct {
	Path        string  `yaml:"path,omitempty"`         // path to scan
	CoverageMin float64 `yaml:"coverage_min,omitempty"` // minimum coverage % (0-100)
	Report      string  `yaml:"report,omitempty"`       // json | text | html
}

// DocsConfig holds the workspace-level defaults for the docs command.
// All fields are optional; the CLI falls back to these before applying built-in defaults.
type DocsConfig struct {
	Format string `yaml:"format,omitempty"` // html | markdown (default: html)
	Out    string `yaml:"out,omitempty"`    // output directory (default: ./docs)
}

// ValidateConfig holds the workspace-level defaults for the validate command. All fields are
// optional; a flag overrides its field, and an unset field keeps the built-in default.
type ValidateConfig struct {
	Format string `yaml:"format,omitempty"` // text | json (default: text)
	Strict bool   `yaml:"strict,omitempty"` // fail on warnings (default: false)
}

// WorkspaceConfig is the top-level event-spec.yaml configuration.
type WorkspaceConfig struct {
	// Schema names the file's JSON Schema, for editors: SchemaURL("workspace"). Optional.
	Schema          string         `yaml:"$schema,omitempty"`
	Version         int            `yaml:"version"`
	Workspace       string         `yaml:"workspace"`
	Registry        RegistryConfig `yaml:"registry"`
	SpecsDir        string         `yaml:"specs_dir"`          // local and server modes only
	SourcesDir      string         `yaml:"sources_dir"`        // always local to the consuming repo
	DestinationsDir string         `yaml:"destinations_dir"`   // always local to the consuming repo
	Audit           AuditConfig    `yaml:"audit,omitempty"`    // defaults for event-spec audit
	Docs            DocsConfig     `yaml:"docs,omitempty"`     // defaults for event-spec docs
	Validate        ValidateConfig `yaml:"validate,omitempty"` // defaults for event-spec validate

	// UnknownFields lists the keys the loader ignored; the validator reports them.
	UnknownFields []UnknownField `yaml:"-"`
}
