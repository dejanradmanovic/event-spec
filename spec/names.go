package spec

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Names become identifiers and file names in generated code, so they have to work as such in
// every language.
var (
	eventNamePattern    = regexp.MustCompile(`^_*[A-Za-z][A-Za-z0-9_-]*$`)
	propertyNamePattern = regexp.MustCompile(`^_*[A-Za-z][A-Za-z0-9_ -]*$`)
)

// CheckGenerated reports what in an event spec can't get into generated code: names that make no
// identifier, text on more than one line where a line is expected, and values that aren't among
// those a field allows. [ValidateEventDef] reports them too, with everything else that is wrong.
//
// The code generator checks this itself, since specs can come from a registry that somebody else
// looks after. A deleted event has no generated code, so its names can be anything.
func CheckGenerated(def *EventDef) []ValidationError {
	var errs []ValidationError
	add := func(field, msg string) {
		errs = append(errs, ValidationError{File: def.SourcePath, Field: field, Message: msg})
	}
	if def.Version != "" {
		if _, err := ParseSchemaVer(def.Version); err != nil {
			add("version", err.Error())
		}
	}
	validateChoices(def, add)
	if def.Status != StatusDeleted {
		validateNames(def, add)
	}
	return errs
}

func validateNames(def *EventDef, add func(field, msg string)) {
	if def.Name != "" && !eventNamePattern.MatchString(def.Name) {
		add("name", fmt.Sprintf("invalid value %q; use letters, digits, underscores and hyphens, starting with a letter, as in product_viewed", def.Name))
	}
	if !oneLine(def.EventName) {
		add("event_name", fmt.Sprintf("invalid value %q; it can't have line breaks or control characters", def.EventName))
	}
	for _, name := range sortedKeys(def.Properties) {
		if !propertyNamePattern.MatchString(name) {
			add("properties."+name, fmt.Sprintf("invalid property name %q; use letters, digits, underscores, hyphens and spaces, starting with a letter; "+
				"provider_overrides can give a provider another name", name))
		}
		for i, value := range def.Properties[name].Enum {
			if !oneLine(value) {
				add(fmt.Sprintf("properties.%s.enum[%d]", name, i), fmt.Sprintf("invalid value %q; it can't have line breaks or control characters", value))
			}
		}
	}
}

func oneLine(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp)
	})
}
