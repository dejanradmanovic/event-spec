package codegen

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/dejanradmanovic/event-spec/spec"
)

// buildTemplateData converts a slice of EventDef into template-ready data.
// Events are sorted by name for deterministic output.
func buildTemplateData(events []*spec.EventDef, lc LangConfig, workspace, source, pkg string) TemplateData {
	sorted := make([]*spec.EventDef, len(events))
	copy(sorted, events)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	td := TemplateData{
		Workspace: workspace,
		// Python has it in docstrings, which quotes and backslashes could end.
		Source:      strings.NewReplacer(`"`, "'", `\`, "/").Replace(CommentText(source)),
		Package:     pkg,
		GeneratedAt: time.Now().UTC(),
		Lang:        lc,
	}
	for _, def := range sorted {
		if def.Status == spec.StatusDeleted {
			continue
		}
		td.Events = append(td.Events, buildEventData(def, lc))
	}
	return td
}

func buildEventData(def *spec.EventDef, lc LangConfig) EventTemplateData {
	namer := lc.Namer
	className := namer.TypeName(def.Name)

	displayName := def.DisplayName
	if displayName == "" {
		displayName = def.Name
	}
	eventName := def.EventName
	if eventName == "" {
		eventName = def.Name
	}

	ev := EventTemplateData{
		NameRaw:        def.Name,
		NameDisplay:    displayName,
		EventName:      eventName,
		Version:        def.Version,
		Description:    def.Description,
		Status:         string(def.Status),
		Type:           eventType(def.Type),
		IsDeprecated:   def.Status == spec.StatusDeprecated,
		IsDraft:        def.Status == spec.StatusDraft,
		MethodName:     namer.MethodName(def.Name),
		ClassName:      className,
		ParamsTypeName: className + "Properties",
		Destinations:   def.Destinations,

		ContextProperties: def.ContextProperties,
	}
	if def.PropertyPriority != "" && def.PropertyPriority != spec.PriorityEventWins {
		ev.PropertyPriority = string(def.PropertyPriority)
	}
	ev.ProviderOverrides = buildProviderOverrides(def.ProviderOverrides)

	for name, prop := range def.Properties {
		pd := buildPropData(name, prop, className, lc)
		if prop.Required {
			ev.RequiredProps = append(ev.RequiredProps, pd)
		} else {
			ev.OptionalProps = append(ev.OptionalProps, pd)
		}
	}

	sort.Slice(ev.RequiredProps, func(i, j int) bool { return ev.RequiredProps[i].NameRaw < ev.RequiredProps[j].NameRaw })
	sort.Slice(ev.OptionalProps, func(i, j int) bool { return ev.OptionalProps[i].NameRaw < ev.OptionalProps[j].NameRaw })

	ev.HasProps = len(ev.RequiredProps)+len(ev.OptionalProps) > 0
	if sp := def.SamplingPolicy(); sp != nil {
		ev.HasSampling = true
		ev.SamplingStrategy = string(sp.Strategy)
		ev.SamplingRate = sp.Rate
	}
	ev.ValidationMode = string(def.ValidationPolicy())
	return ev
}

func buildPropData(name string, prop spec.PropertyDef, className string, lc LangConfig) PropTemplateData {
	namer := lc.Namer
	mapper := lc.TypeMapper
	isEnum := len(prop.Enum) > 0 && prop.Type == spec.PropertyTypeString
	enumTypeName := ""
	if isEnum {
		enumTypeName = className + namer.TypeName(name)
	}

	var nativeType string
	if isEnum {
		nativeType = enumTypeName
	} else {
		nativeType = mapper.NativeType(prop)
	}

	return PropTemplateData{
		NameRaw:      name,
		NameField:    namer.FieldName(name),
		TypeNative:   nativeType,
		TypeOptional: mapper.OptionalType(nativeType),
		Required:     prop.Required,
		Enum:         prop.Enum,
		IsEnum:       isEnum,
		EnumTypeName: enumTypeName,
		Description:  prop.Description,
		SchemaType:   string(prop.Type),
		Pattern:      prop.Pattern,
		Minimum:      prop.Minimum,
		Maximum:      prop.Maximum,
	}
}

// eventType is the spec's call type, with an empty type treated as track.
func eventType(t spec.EventType) string {
	if t == "" {
		return string(spec.TypeTrack)
	}
	return string(t)
}

// notInDestination keeps a destination's name, which is also in comments, from ending them.
func notInDestination(r rune) bool {
	return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" .:-_", r)
}

// buildDestinations returns the template data for a source's destinations, sorted by name.
// It fails on a name that makes no identifier, and on two names that make the same one.
func buildDestinations(names []string, namer Namer) ([]DestinationTemplateData, error) {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	out := make([]DestinationTemplateData, 0, len(sorted))
	seen := map[string]string{}
	for _, name := range sorted {
		if strings.ContainsFunc(name, notInDestination) {
			return nil, fmt.Errorf("destination %q: the name can have letters, digits, spaces, dots, colons, hyphens and underscores", name)
		}
		pascal := ToPascalCase(name)
		if pascal == "" || !unicode.IsLetter([]rune(pascal)[0]) {
			return nil, fmt.Errorf("destination %q: the name must start with a letter to make an identifier", name)
		}
		if other, ok := seen[pascal]; ok {
			if other == name {
				continue
			}
			return nil, fmt.Errorf("destinations %q and %q make the same identifier, %s", other, name, pascal)
		}
		seen[pascal] = name
		out = append(out, DestinationTemplateData{
			Name:       name,
			Field:      namer.FieldName(name),
			Pascal:     pascal,
			UpperSnake: strings.ToUpper(ToSnakeCase(name)),
		})
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// scopeToSource narrows each event's destinations to those the source lists, as the relay
// does: an event that lists destinations keeps those the source also lists, and one that
// lists none gets the source's. A source with no destinations changes nothing. An event
// none of whose destinations the source lists is an error, since it could reach no
// provider: validate reports it too.
func scopeToSource(events []EventTemplateData, sourceDests []string) error {
	if len(sourceDests) == 0 {
		return nil
	}
	listed := make(map[string]bool, len(sourceDests))
	for _, d := range sourceDests {
		listed[d] = true
	}
	for i := range events {
		ev := &events[i]
		if len(ev.Destinations) == 0 {
			ev.Destinations = append([]string(nil), sourceDests...)
			continue
		}
		var kept []string
		for _, d := range ev.Destinations {
			if listed[d] {
				kept = append(kept, d)
			}
		}
		if len(kept) == 0 {
			return fmt.Errorf("event %s: none of its destinations (%s) is a destination of the source (%s)",
				ev.NameRaw, strings.Join(ev.Destinations, ", "), strings.Join(sourceDests, ", "))
		}
		ev.Destinations = kept
	}
	return nil
}

// buildProviderOverrides returns the template data for an event's provider_overrides, sorted
// by key, each property_map sorted by the name it renames. An override that renames nothing
// is left out.
func buildProviderOverrides(overrides map[string]spec.ProviderOverride) []ProviderOverrideTemplateData {
	var out []ProviderOverrideTemplateData
	for key, o := range overrides {
		if o.EventName == "" && len(o.PropertyMap) == 0 {
			continue
		}
		od := ProviderOverrideTemplateData{Key: key, EventName: o.EventName}
		for from, to := range o.PropertyMap {
			od.PropertyMap = append(od.PropertyMap, PropertyRenameData{From: from, To: to})
		}
		sort.Slice(od.PropertyMap, func(i, j int) bool { return od.PropertyMap[i].From < od.PropertyMap[j].From })
		out = append(out, od)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}
