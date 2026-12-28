package spec

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ChangeKind classifies the type of difference detected between two event versions.
type ChangeKind string

// Valid ChangeKind values and their SchemaVer impact (MAJOR, MINOR, or PATCH).
const (
	// Property-level — MAJOR
	ChangeAddRequiredProp ChangeKind = "add_required_prop"
	ChangeRemoveProp      ChangeKind = "remove_prop"
	ChangeRenameProp      ChangeKind = "rename_prop"
	ChangeTypeChanged     ChangeKind = "type_changed"
	ChangeMakeRequired    ChangeKind = "make_required"
	ChangeRemoveEnumValue ChangeKind = "remove_enum_value"
	// ChangeTightenConstraint: an enum, pattern, minimum or maximum now refuses values that
	// the property took before.
	ChangeTightenConstraint ChangeKind = "tighten_constraint"
	// Event-level — MAJOR
	ChangeRenameEvent      ChangeKind = "rename_event"       // event_name or name changed
	ChangeEventTypeChanged ChangeKind = "event_type_changed" // type field changed (track→page etc.)
	// Event-level — MINOR
	ChangeStatusChanged             ChangeKind = "status_changed"
	ChangeSamplingModified          ChangeKind = "sampling_modified"
	ChangeValidationModeChanged     ChangeKind = "validation_mode_changed"
	ChangeContextPropsModified      ChangeKind = "context_props_modified"
	ChangeProviderOverridesModified ChangeKind = "provider_overrides_modified"
	// Property-level — MINOR
	ChangeMakeOptional    ChangeKind = "make_optional"
	ChangeAddOptionalProp ChangeKind = "add_optional_prop"
	ChangeAddEnumValue    ChangeKind = "add_enum_value"
	// ChangeLoosenConstraint: an enum, pattern, minimum or maximum was removed or moved, and
	// refuses nothing that the property took before.
	ChangeLoosenConstraint ChangeKind = "loosen_constraint"
	ChangeDefaultChanged   ChangeKind = "default_changed"
	// Property-level — PATCH
	ChangeDescriptionOnly ChangeKind = "description_only"
	ChangeAliasesModified ChangeKind = "aliases_modified"
	// Event-level — PATCH
	ChangeMetadataOnly            ChangeKind = "metadata_only" // description, display_name, owner, tags, required
	ChangeDestinationsModified    ChangeKind = "destinations_modified"
	ChangePropertyPriorityChanged ChangeKind = "property_priority_changed"
)

// Change describes a single detected difference between two event spec versions.
type Change struct {
	Kind       ChangeKind
	Property   string
	Breaking   bool
	From, To   string
	Suggestion string // suggested new SchemaVer consistent with the detected change
}

// Diff compares two EventDef versions and returns all detected changes.
// from is the older version; to is the newer candidate.
func Diff(from, to *EventDef) []Change {
	var changes []Change

	// Event rename: internal name or canonical event_name changed.
	if from.Name != to.Name || from.EventName != to.EventName {
		changes = append(changes, Change{
			Kind:     ChangeRenameEvent,
			Property: "event_name",
			Breaking: true,
			From:     from.EventName,
			To:       to.EventName,
		})
	}

	// Analytics call type changed (track → page etc.) — breaking.
	if from.Type != to.Type {
		changes = append(changes, Change{
			Kind:     ChangeEventTypeChanged,
			Property: "type",
			Breaking: true,
			From:     string(from.Type),
			To:       string(to.Type),
		})
	}

	// Status changed. Transitioning to deprecated or deleted is breaking.
	if from.Status != to.Status {
		breaking := to.Status == StatusDeleted
		changes = append(changes, Change{
			Kind:     ChangeStatusChanged,
			Property: "status",
			Breaking: breaking,
			From:     string(from.Status),
			To:       string(to.Status),
		})
	}

	// Sampling config added, removed, or modified.
	if !samplingEqual(from.SamplingPolicy(), to.SamplingPolicy()) {
		changes = append(changes, Change{
			Kind:     ChangeSamplingModified,
			Property: "hooks.sampling",
			Breaking: false,
			From:     samplingStr(from.SamplingPolicy()),
			To:       samplingStr(to.SamplingPolicy()),
		})
	}

	// Validation mode changed (an unset mode is strict).
	if from.ValidationPolicy() != to.ValidationPolicy() {
		changes = append(changes, Change{
			Kind:     ChangeValidationModeChanged,
			Property: "hooks.validation.mode",
			Breaking: false,
			From:     string(from.ValidationPolicy()),
			To:       string(to.ValidationPolicy()),
		})
	}

	// Context properties changed.
	if !strSliceEqual(from.ContextProperties, to.ContextProperties) {
		changes = append(changes, Change{
			Kind:     ChangeContextPropsModified,
			Property: "context_properties",
			Breaking: false,
			From:     strings.Join(from.ContextProperties, ", "),
			To:       strings.Join(to.ContextProperties, ", "),
		})
	}

	// Destinations changed.
	if !strSliceEqual(from.Destinations, to.Destinations) {
		changes = append(changes, Change{
			Kind:     ChangeDestinationsModified,
			Property: "destinations",
			Breaking: false,
			From:     strings.Join(from.Destinations, ", "),
			To:       strings.Join(to.Destinations, ", "),
		})
	}

	// Property priority changed.
	if from.PropertyPriority != to.PropertyPriority {
		changes = append(changes, Change{
			Kind:     ChangePropertyPriorityChanged,
			Property: "property_priority",
			Breaking: false,
			From:     string(from.PropertyPriority),
			To:       string(to.PropertyPriority),
		})
	}

	// Provider overrides changed.
	if !providerOverridesEqual(from.ProviderOverrides, to.ProviderOverrides) {
		changes = append(changes, Change{
			Kind:     ChangeProviderOverridesModified,
			Property: "provider_overrides",
			Breaking: false,
		})
	}

	// Metadata-only changes: description, display_name, owner, tags, required.
	// display_name is not checked separately when a rename is already detected,
	// since it typically changes together with event_name and is subsumed by it.
	hasRename := from.Name != to.Name || from.EventName != to.EventName
	if from.Description != to.Description ||
		(!hasRename && from.DisplayName != to.DisplayName) ||
		from.Owner != to.Owner || from.Required != to.Required || !strSliceEqual(from.Tags, to.Tags) {
		changes = append(changes, Change{
			Kind:     ChangeMetadataOnly,
			Property: "metadata",
			Breaking: false,
		})
	}

	fromProps := from.Properties
	if fromProps == nil {
		fromProps = map[string]PropertyDef{}
	}
	toProps := to.Properties
	if toProps == nil {
		toProps = map[string]PropertyDef{}
	}

	// Build sorted key lists for deterministic output.
	fromNames := sortedPropKeys(fromProps)
	toNames := sortedPropKeys(toProps)

	removedNames := sliceDiff(fromNames, toNames) // in from but not in to
	addedNames := sliceDiff(toNames, fromNames)   // in to but not in from

	// Rename detection: pair each removed property with the first unmatched added
	// property that shares the same type.
	renamedFrom := map[string]bool{}
	renamedTo := map[string]bool{}
	for _, remName := range removedNames {
		remProp := fromProps[remName]
		for _, addName := range addedNames {
			if renamedTo[addName] {
				continue
			}
			if fromProps[remName].Type == toProps[addName].Type {
				_ = remProp // used for type comparison above
				renamedFrom[remName] = true
				renamedTo[addName] = true
				changes = append(changes, Change{
					Kind:     ChangeRenameProp,
					Property: remName,
					Breaking: true,
					From:     remName,
					To:       addName,
				})
				break
			}
		}
	}

	// Removed properties not consumed by rename matching.
	for _, name := range removedNames {
		if renamedFrom[name] {
			continue
		}
		changes = append(changes, Change{
			Kind:     ChangeRemoveProp,
			Property: name,
			Breaking: true,
		})
	}

	// Added properties not consumed by rename matching.
	for _, name := range addedNames {
		if renamedTo[name] {
			continue
		}
		prop := toProps[name]
		if prop.Required {
			changes = append(changes, Change{
				Kind:     ChangeAddRequiredProp,
				Property: name,
				Breaking: true,
			})
		} else {
			changes = append(changes, Change{
				Kind:     ChangeAddOptionalProp,
				Property: name,
				Breaking: false,
			})
		}
	}

	// Per-property changes for properties present in both from and to.
	for _, name := range fromNames {
		if _, inTo := toProps[name]; !inTo {
			continue // handled above
		}
		changes = append(changes, diffProp(name, fromProps[name], toProps[name])...)
	}

	return changes
}

// diffProp returns every change between two versions of the same-named property. A type
// change stands for all of them, and a description change is reported only on its own.
func diffProp(name string, from, to PropertyDef) []Change {
	if from.Type != to.Type {
		return []Change{{
			Kind:     ChangeTypeChanged,
			Property: name,
			Breaking: true,
			From:     string(from.Type),
			To:       string(to.Type),
		}}
	}

	var changes []Change
	add := func(kind ChangeKind, breaking bool, was, is string) {
		changes = append(changes, Change{Kind: kind, Property: name, Breaking: breaking, From: was, To: is})
	}
	constraint := func(tighter bool, was, is string) {
		if tighter {
			add(ChangeTightenConstraint, true, was, is)
		} else {
			add(ChangeLoosenConstraint, false, was, is)
		}
	}

	if !from.Required && to.Required {
		add(ChangeMakeRequired, true, "", "")
	}
	if from.Required && !to.Required {
		add(ChangeMakeOptional, false, "", "")
	}

	// Without an enum, any value is allowed.
	switch {
	case len(from.Enum) == 0 && len(to.Enum) == 0:
	case len(from.Enum) == 0:
		constraint(true, "", "enum "+strings.Join(to.Enum, ","))
	case len(to.Enum) == 0:
		constraint(false, "enum "+strings.Join(from.Enum, ","), "")
	default:
		if removed := enumDiff(from.Enum, to.Enum); len(removed) > 0 {
			add(ChangeRemoveEnumValue, true, strings.Join(removed, ","), "")
		}
		if added := enumDiff(to.Enum, from.Enum); len(added) > 0 {
			add(ChangeAddEnumValue, false, "", strings.Join(added, ","))
		}
	}

	// Whether one pattern allows all that another does can't be told, so a new one may not.
	if from.Pattern != to.Pattern {
		constraint(to.Pattern != "", named("pattern", from.Pattern), named("pattern", to.Pattern))
	}
	if !floatEqual(from.Minimum, to.Minimum) {
		constraint(to.Minimum != nil && (from.Minimum == nil || *to.Minimum > *from.Minimum),
			named("minimum", number(from.Minimum)), named("minimum", number(to.Minimum)))
	}
	if !floatEqual(from.Maximum, to.Maximum) {
		constraint(to.Maximum != nil && (from.Maximum == nil || *to.Maximum < *from.Maximum),
			named("maximum", number(from.Maximum)), named("maximum", number(to.Maximum)))
	}

	if was, is := defaultStr(from.Default), defaultStr(to.Default); was != is {
		add(ChangeDefaultChanged, false, was, is)
	}
	if !strSliceEqual(from.Aliases, to.Aliases) {
		add(ChangeAliasesModified, false, strings.Join(from.Aliases, ", "), strings.Join(to.Aliases, ", "))
	}
	if len(changes) == 0 && from.Description != to.Description {
		add(ChangeDescriptionOnly, false, "", "")
	}
	return changes
}

// named is a constraint as a Change shows it, such as "minimum 1", or "" when there is none.
func named(what, value string) string {
	if value == "" {
		return ""
	}
	return what + " " + value
}

func number(f *float64) string {
	if f == nil {
		return ""
	}
	return strconv.FormatFloat(*f, 'g', -1, 64)
}

func floatEqual(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// defaultStr is a default as JSON, in which a value is the same whether it was read from YAML
// or JSON.
func defaultStr(v any) string {
	if v == nil {
		return ""
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}

// SuggestVersion returns the minimum valid SchemaVer for to given the
// detected changes and the from version. Returns from unchanged when
// changes is empty.
func SuggestVersion(from SchemaVer, changes []Change) SchemaVer {
	if len(changes) == 0 {
		// No semantic changes: a patch increment is the minimum valid bump.
		return SchemaVer{
			Major: from.Major, Minor: from.Minor, Patch: from.Patch + 1,
			Raw: fmt.Sprintf("%d-%d-%d", from.Major, from.Minor, from.Patch+1),
		}
	}
	maxLevel := 0
	for _, c := range changes {
		if l := changeBumpLevel(c); l > maxLevel {
			maxLevel = l
		}
	}
	switch maxLevel {
	case 2:
		return SchemaVer{Major: from.Major + 1, Raw: fmt.Sprintf("%d-0-0", from.Major+1)}
	case 1:
		return SchemaVer{Major: from.Major, Minor: from.Minor + 1, Raw: fmt.Sprintf("%d-%d-0", from.Major, from.Minor+1)}
	default:
		return SchemaVer{Major: from.Major, Minor: from.Minor, Patch: from.Patch + 1,
			Raw: fmt.Sprintf("%d-%d-%d", from.Major, from.Minor, from.Patch+1)}
	}
}

// ValidateVersionBump returns a non-nil error if the declared version jump is
// inconsistent with the detected changes.
//
// Rules:
//   - to.Version must be strictly greater than from.Version (no downgrade)
//   - declared bump level must be >= minimum required by changes:
//     any Breaking change     → requires MAJOR bump
//     any MINOR change only   → requires at least MINOR bump
//     only PATCH changes      → requires at least PATCH bump
//   - over-bumping (MAJOR declared when only MINOR changes exist) is allowed
func ValidateVersionBump(from, to *EventDef, changes []Change) error {
	fromVer, err := ParseSchemaVer(from.Version)
	if err != nil {
		return fmt.Errorf("invalid from version %q: %w", from.Version, err)
	}
	toVer, err := ParseSchemaVer(to.Version)
	if err != nil {
		return fmt.Errorf("invalid to version %q: %w", to.Version, err)
	}
	if CompareSchemaVer(toVer, fromVer) <= 0 {
		return fmt.Errorf("version must strictly increase: %s is not greater than %s", to.Version, from.Version)
	}
	if len(changes) == 0 {
		return nil
	}

	minLevel := 0
	for _, c := range changes {
		if l := changeBumpLevel(c); l > minLevel {
			minLevel = l
		}
	}

	var declaredLevel int
	switch {
	case toVer.Major > fromVer.Major:
		declaredLevel = 2
	case toVer.Minor > fromVer.Minor:
		declaredLevel = 1
	default:
		declaredLevel = 0
	}

	if declaredLevel < minLevel {
		levelNames := []string{"PATCH", "MINOR", "MAJOR"}
		suggested := SuggestVersion(fromVer, changes)
		return fmt.Errorf("declared %s bump insufficient: changes require at least %s; suggested version %s",
			levelNames[declaredLevel], levelNames[minLevel], suggested.Raw)
	}
	return nil
}

// changeBumpLevel returns the minimum SchemaVer bump level required by a change:
// 0 = PATCH, 1 = MINOR, 2 = MAJOR.
func changeBumpLevel(c Change) int {
	if c.Breaking {
		return 2
	}
	switch c.Kind {
	case ChangeDescriptionOnly, ChangeAliasesModified, ChangeMetadataOnly, ChangeDestinationsModified, ChangePropertyPriorityChanged:
		return 0
	default:
		return 1
	}
}

func strSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func samplingEqual(a, b *SamplingConfig) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Strategy == b.Strategy && a.Rate == b.Rate
}

func samplingStr(s *SamplingConfig) string {
	if s == nil {
		return ""
	}
	return fmt.Sprintf("%s @ %.4g", s.Strategy, s.Rate)
}

func providerOverridesEqual(a, b map[string]ProviderOverride) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok {
			return false
		}
		if av.EventName != bv.EventName {
			return false
		}
		if len(av.PropertyMap) != len(bv.PropertyMap) {
			return false
		}
		for pk, pv := range av.PropertyMap {
			if bv.PropertyMap[pk] != pv {
				return false
			}
		}
	}
	return true
}

// sortedPropKeys returns the keys of a property map in sorted order.
func sortedPropKeys(m map[string]PropertyDef) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// sliceDiff returns elements present in a but absent from b, preserving a's order.
func sliceDiff(a, b []string) []string {
	bSet := make(map[string]bool, len(b))
	for _, s := range b {
		bSet[s] = true
	}
	var out []string
	for _, s := range a {
		if !bSet[s] {
			out = append(out, s)
		}
	}
	return out
}

// enumDiff returns enum values present in a but absent from b.
func enumDiff(a, b []string) []string {
	bSet := make(map[string]bool, len(b))
	for _, s := range b {
		bSet[s] = true
	}
	var out []string
	for _, s := range a {
		if !bSet[s] {
			out = append(out, s)
		}
	}
	return out
}
