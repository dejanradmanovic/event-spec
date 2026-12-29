package spec

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v5"

	"github.com/dejanradmanovic/event-spec/internal/gitref"
)

// ValidationError represents a single validation problem in a spec or event payload.
type ValidationError struct {
	File    string
	Field   string
	Message string
}

func (e ValidationError) Error() string {
	if e.File != "" {
		return fmt.Sprintf("%s: %s: %s", e.File, e.Field, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

// ValidateEventDef checks that an EventDef is structurally valid.
// Returns one ValidationError per problem found; nil slice means valid.
func ValidateEventDef(def *EventDef) []ValidationError {
	var errs []ValidationError
	add := func(field, msg string) {
		errs = append(errs, ValidationError{File: def.SourcePath, Field: field, Message: msg})
	}
	errs = append(errs, unknownFieldErrors(def.SourcePath, def.UnknownFields, eventFieldHints)...)

	if def.Name == "" {
		add("name", "required")
	}
	if def.Version == "" {
		add("version", "required")
	} else if _, err := ParseSchemaVer(def.Version); err != nil {
		add("version", err.Error())
	}
	if def.Namespace == "" {
		add("namespace", "required")
	}
	if def.EventName == "" {
		add("event_name", "required")
	}

	if def.Status == "" {
		add("status", "required; must be one of: draft, active, deprecated, deleted")
	}
	if def.Type == "" {
		add("type", "required; must be one of: track, page, identify, group, alias")
	}
	validateChoices(def, add)
	if def.Status != StatusDeleted { // Its names no longer get into generated code.
		validateNames(def, add)
	}
	// An alias call links two user IDs and carries nothing else, so its wrapper would drop them.
	if def.Type == TypeAlias && len(def.Properties) > 0 {
		add("properties", "an alias event has no properties")
	}

	validateProviderOverrides(def, add)

	return errs
}

// validateChoices checks the fields that take one of a few values.
func validateChoices(def *EventDef, add func(field, msg string)) {
	switch def.Status {
	case StatusDraft, StatusActive, StatusDeprecated, StatusDeleted, "":
	default:
		add("status", fmt.Sprintf("invalid value %q; must be one of: draft, active, deprecated, deleted", def.Status))
	}

	switch def.Type {
	case TypeTrack, TypePage, TypeIdentify, TypeGroup, TypeAlias, "":
	default:
		add("type", fmt.Sprintf("invalid value %q; must be one of: track, page, identify, group, alias", def.Type))
	}

	validPropTypes := map[PropertyType]bool{
		PropertyTypeString:  true,
		PropertyTypeNumber:  true,
		PropertyTypeInteger: true,
		PropertyTypeBoolean: true,
		PropertyTypeObject:  true,
		PropertyTypeArray:   true,
	}
	for propName, prop := range def.Properties {
		if !validPropTypes[prop.Type] {
			add(
				fmt.Sprintf("properties.%s.type", propName),
				fmt.Sprintf("invalid value %q; must be one of: string, number, integer, boolean, object, array", prop.Type),
			)
		}
	}

	if sampling := def.SamplingPolicy(); sampling != nil {
		switch sampling.Strategy {
		case SamplingUserIDHash, SamplingRandom, SamplingNone:
		default:
			add("hooks.sampling.strategy", fmt.Sprintf("invalid value %q; must be one of: user_id_hash, random, none", sampling.Strategy))
		}
		if sampling.Rate < 0 || sampling.Rate > 1 {
			add("hooks.sampling.rate", fmt.Sprintf("must be between 0.0 and 1.0, got %g", sampling.Rate))
		}
	}
	if def.Hooks != nil && def.Hooks.Validation != nil {
		switch def.Hooks.Validation.Mode {
		case ValidationStrict, ValidationWarn:
		default:
			add("hooks.validation.mode", fmt.Sprintf("invalid value %q; must be one of: strict, warn", def.Hooks.Validation.Mode))
		}
	}

	if def.PropertyPriority != "" {
		switch def.PropertyPriority {
		case PriorityEventWins, PriorityContextWins, PriorityMerge:
		default:
			add("property_priority", fmt.Sprintf("invalid value %q; must be one of: event_wins, context_wins, merge", def.PropertyPriority))
		}
	}
}

// validateProviderOverrides checks that each override renames only what the event sends and
// that no two of its properties end up under one name.
func validateProviderOverrides(def *EventDef, add func(field, msg string)) {
	for _, key := range sortedKeys(def.ProviderOverrides) {
		o := def.ProviderOverrides[key]
		field := "provider_overrides." + key
		if strings.TrimSpace(key) == "" {
			add("provider_overrides", "a key must name a destination or a provider")
		}
		if o.EventName != "" && def.Type != TypeTrack && def.Type != "" {
			add(field+".event_name", fmt.Sprintf("only a track event has an event name to override; this is a %s event", def.Type))
		}
		if len(o.PropertyMap) > 0 && def.Type == TypeAlias {
			add(field+".property_map", "an alias event has no properties to rename")
			continue
		}
		// The names the provider gets: each property's, after the renames, then each field a
		// dotted path moves out of an object property.
		owner := map[string]string{}
		var paths []string
		for _, from := range sortedKeys(o.PropertyMap) {
			if strings.Contains(from, ".") {
				paths = append(paths, from)
				checkPropertyPath(def, field+".property_map."+from, from, add)
				continue
			}
			if _, ok := def.Properties[from]; !ok {
				add(field+".property_map."+from, "is not a property of this event")
			}
		}
		for _, prop := range sortedKeys(def.Properties) {
			to := prop
			if renamed, ok := o.PropertyMap[prop]; ok {
				if strings.TrimSpace(renamed) == "" {
					add(field+".property_map."+prop, "must name the property the provider gets")
					continue
				}
				to = renamed
			}
			if other, taken := owner[to]; taken {
				add(field+".property_map", fmt.Sprintf("properties %q and %q would both be sent as %q", other, prop, to))
				continue
			}
			owner[to] = prop
		}
		for _, path := range paths {
			to := o.PropertyMap[path]
			if strings.TrimSpace(to) == "" {
				add(field+".property_map."+path, "must name the property the provider gets")
				continue
			}
			if other, taken := owner[to]; taken {
				add(field+".property_map", fmt.Sprintf("%q and %q would both be sent as %q", other, path, to))
				continue
			}
			owner[to] = path
		}
	}
}

// checkPropertyPath checks a property_map key with a dot: a path into an object property,
// such as shipping_address.city. Its first segment must be a declared object property; the
// fields inside it can't be checked, since object properties don't declare them.
func checkPropertyPath(def *EventDef, field, path string, add func(field, msg string)) {
	segments := strings.Split(path, ".")
	for _, seg := range segments {
		if seg == "" {
			add(field, "a path needs a name between each pair of dots, as in shipping_address.city")
			return
		}
	}
	prop, ok := def.Properties[segments[0]]
	switch {
	case !ok:
		add(field, fmt.Sprintf("%q is not a property of this event", segments[0]))
	case prop.Type != PropertyTypeObject:
		add(field, fmt.Sprintf("a path goes into an object property; %q is a %s", segments[0], prop.Type))
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// BuildJSONSchema converts an EventDef's properties into a JSON Schema Draft-07
// document suitable for runtime payload validation.
func BuildJSONSchema(def *EventDef) map[string]any {
	properties := make(map[string]any, len(def.Properties))
	var required []string

	for name, prop := range def.Properties {
		properties[name] = buildPropertySchema(prop)
		if prop.Required {
			required = append(required, name)
		}
	}

	schema := map[string]any{
		"$schema":              "http://json-schema.org/draft-07/schema#",
		"title":                def.EventName,
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": true,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

// ValidateEventPayload validates an event properties map against the spec's
// JSON Schema Draft-07 definition. Returns nil when the payload is valid.
func ValidateEventPayload(def *EventDef, properties map[string]any) []ValidationError {
	compiled, err := compileSchema(def)
	if err != nil {
		return []ValidationError{{File: def.SourcePath, Field: "schema", Message: "failed to compile schema: " + err.Error()}}
	}

	// jsonschema/v5 requires a JSON-decoded value; marshal+unmarshal normalises Go types.
	raw, err := json.Marshal(properties)
	if err != nil {
		return []ValidationError{{File: def.SourcePath, Field: "properties", Message: "failed to marshal properties: " + err.Error()}}
	}
	var instance any
	if err := json.Unmarshal(raw, &instance); err != nil {
		return []ValidationError{{File: def.SourcePath, Field: "properties", Message: "failed to unmarshal properties: " + err.Error()}}
	}

	if err := compiled.Validate(instance); err != nil {
		var verr *jsonschema.ValidationError
		if errors.As(err, &verr) {
			return flattenValidationErrors(verr, def.SourcePath)
		}
		return []ValidationError{{File: def.SourcePath, Field: "properties", Message: err.Error()}}
	}
	return nil
}

// compileSchema builds and compiles a jsonschema.Schema from the EventDef.
func compileSchema(def *EventDef) (*jsonschema.Schema, error) {
	doc := BuildJSONSchema(def)
	b, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.Draft = jsonschema.Draft7
	if err := c.AddResource("schema.json", strings.NewReader(string(b))); err != nil {
		return nil, err
	}
	return c.Compile("schema.json")
}

// flattenValidationErrors recursively collects leaf-level validation errors.
func flattenValidationErrors(verr *jsonschema.ValidationError, file string) []ValidationError {
	if len(verr.Causes) == 0 {
		return []ValidationError{{
			File:    file,
			Field:   verr.InstanceLocation,
			Message: verr.Message,
		}}
	}
	var out []ValidationError
	for _, cause := range verr.Causes {
		out = append(out, flattenValidationErrors(cause, file)...)
	}
	return out
}

// ValidateWorkspaceConfig checks that a WorkspaceConfig is structurally valid.
func ValidateWorkspaceConfig(cfg *WorkspaceConfig, path string) []ValidationError {
	var errs []ValidationError
	add := func(field, msg string) {
		errs = append(errs, ValidationError{File: path, Field: field, Message: msg})
	}
	errs = append(errs, unknownFieldErrors(path, cfg.UnknownFields, nil)...)
	validateSchemaURL(cfg.Schema, "workspace", add)

	if cfg.Version == 0 {
		add("version", "required; must be >= 1")
	}
	if cfg.Workspace == "" {
		add("workspace", "required")
	}

	switch cfg.Registry.Mode {
	case RegistryModeLocal, RegistryModeGit, RegistryModeServer, "":
		// empty defaults to local — valid
	default:
		add("registry.mode", fmt.Sprintf("invalid value %q; must be one of: local, git, server", cfg.Registry.Mode))
	}
	if cfg.Registry.Mode == RegistryModeGit && cfg.Registry.Remote == "" {
		add("registry.remote", `required when registry.mode is "git"`)
	}
	for _, v := range []struct {
		field, value string
		check        func(string) []string
	}{
		{"registry.remote", cfg.Registry.Remote, gitref.CheckRemote},
		{"registry.branch", cfg.Registry.Branch, gitref.CheckBranch},
		{"registry.ref", cfg.Registry.Ref, gitref.CheckRef},
	} {
		if why := v.check(v.value); why != nil {
			add(v.field, fmt.Sprintf("invalid value %q; %s", gitref.Redact(v.value), strings.Join(why, " ")))
		}
	}
	if cfg.Registry.Mode == RegistryModeServer && cfg.Registry.URL == "" {
		add("registry.url", `required when registry.mode is "server"`)
	}

	validateAuditConfig(cfg.Audit, add)

	if cfg.Docs.Format != "" {
		switch cfg.Docs.Format {
		case "html", "markdown":
		default:
			add("docs.format", fmt.Sprintf("invalid value %q; must be one of: html, markdown", cfg.Docs.Format))
		}
	}

	if cfg.Validate.Format != "" {
		switch cfg.Validate.Format {
		case "text", "json":
		default:
			add("validate.format", fmt.Sprintf("invalid value %q; must be one of: text, json", cfg.Validate.Format))
		}
	}

	return errs
}

// ValidateSourceDef checks that a SourceDef is structurally valid.
func ValidateSourceDef(def *SourceDef) []ValidationError {
	var errs []ValidationError
	add := func(field, msg string) {
		errs = append(errs, ValidationError{File: def.SourcePath, Field: field, Message: msg})
	}
	errs = append(errs, unknownFieldErrors(def.SourcePath, def.UnknownFields, nil)...)
	validateSchemaURL(def.Schema, "source", add)
	validateAuditConfig(def.Audit, add)

	if def.Name == "" {
		add("name", "required")
	}
	if def.Language == "" {
		add("language", "required")
	} else {
		valid := map[string]bool{
			"go": true, "typescript": true, "swift": true, "kotlin": true,
			"python": true, "java": true, "rust": true, "dart": true, "dotnet": true,
		}
		if !valid[def.Language] {
			add("language", fmt.Sprintf(
				"unknown value %q; supported: go, typescript, swift, kotlin, python, java, rust, dart, dotnet",
				def.Language,
			))
		}
	}
	return errs
}

// ValidateDestinationDef checks that a DestinationDef is structurally valid.
func ValidateDestinationDef(def *DestinationDef) []ValidationError {
	var errs []ValidationError
	add := func(field, msg string) {
		errs = append(errs, ValidationError{File: def.SourcePath, Field: field, Message: msg})
	}
	errs = append(errs, unknownFieldErrors(def.SourcePath, def.UnknownFields, destinationFieldHints)...)
	validateSchemaURL(def.Schema, "destination", add)

	if def.Name == "" {
		add("name", "required")
	}
	if def.Provider == "" {
		add("provider", "required")
	}
	checkProviderConfig(def, add)

	return errs
}

func buildPropertySchema(prop PropertyDef) map[string]any {
	s := map[string]any{"type": string(prop.Type)}
	if prop.Description != "" {
		s["description"] = prop.Description
	}
	if len(prop.Enum) > 0 {
		s["enum"] = prop.Enum
	}
	if prop.Pattern != "" {
		s["pattern"] = prop.Pattern
	}
	if prop.Minimum != nil {
		s["minimum"] = *prop.Minimum
	}
	if prop.Maximum != nil {
		s["maximum"] = *prop.Maximum
	}
	if prop.Default != nil {
		s["default"] = prop.Default
	}
	return s
}

// validateAuditConfig checks an audit block, from the workspace file or a source.
func validateAuditConfig(a AuditConfig, add func(field, msg string)) {
	if a.Report != "" {
		switch a.Report {
		case "json", "text", "html":
		default:
			add("audit.report", fmt.Sprintf("invalid value %q; must be one of: json, text, html", a.Report))
		}
	}
	if a.CoverageMin < 0 || a.CoverageMin > 100 {
		add("audit.coverage_min", fmt.Sprintf("must be between 0 and 100, got %g", a.CoverageMin))
	}
}

// validateSchemaURL checks a file's optional $schema key names the JSON Schema of its kind.
func validateSchemaURL(url, kind string, add func(field, msg string)) {
	if url != "" && url != SchemaURL(kind) {
		add("$schema", fmt.Sprintf("invalid value %q; a %s file's schema is %s", url, kind, SchemaURL(kind)))
	}
}
