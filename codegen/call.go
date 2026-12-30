package codegen

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"
	"text/template"

	"github.com/dejanradmanovic/event-spec/spec"
)

// Caller is an [Engine] that can write an example call of an event's wrapper.
type Caller interface {
	ExampleCall(ev EventTemplateData) (string, error)
}

// ExampleCall writes a call of the wrapper that [Run] generates for def in lang, with a sample
// value for each required property and the optional ones in a comment.
func ExampleCall(def *spec.EventDef, lang string) (string, error) {
	entry, ok := registry[lang]
	if !ok {
		_, err := LookupLang(lang)
		return "", err
	}
	caller, ok := entry.engine.(Caller)
	if !ok {
		return "", fmt.Errorf("no example calls for language %q", lang)
	}
	if def.Status == spec.StatusDeleted {
		return "", fmt.Errorf("event %q is deleted, so it has no wrapper", def.Name)
	}
	ev := buildEventData(def, entry.config)
	if err := checkGenerated([]*spec.EventDef{def}, []EventTemplateData{ev}); err != nil {
		return "", err
	}
	return caller.ExampleCall(ev)
}

// RenderCall executes an engine's template for [Caller].
func RenderCall(text string, funcs template.FuncMap, ev EventTemplateData) (string, error) {
	tmpl, err := template.New("call").Funcs(funcs).Parse(text)
	if err != nil {
		return "", fmt.Errorf("parse call template: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, ev); err != nil {
		return "", fmt.Errorf("render call: %w", err)
	}
	return strings.TrimSpace(buf.String()), nil
}

// SampleLiterals are what a language writes for the values that [SampleLiteral] has no digits for.
type SampleLiterals struct {
	String              func(string) string
	True, Object, Array string
}

// SampleLiteral is a literal with a sample value for p, which isn't an enum. A number is in the
// range that the spec allows.
func (l SampleLiterals) SampleLiteral(p PropTemplateData) string {
	switch spec.PropertyType(p.SchemaType) {
	case spec.PropertyTypeInteger:
		return strconv.FormatInt(int64(sampleNumber(p, math.Ceil, math.Floor)), 10)
	case spec.PropertyTypeNumber:
		same := func(f float64) float64 { return f }
		return FormatFloat(sampleNumber(p, same, same))
	case spec.PropertyTypeBoolean:
		return l.True
	case spec.PropertyTypeObject:
		return l.Object
	case spec.PropertyTypeArray:
		return l.Array
	default:
		return l.String("text")
	}
}

func sampleNumber(p PropTemplateData, up, down func(float64) float64) float64 {
	n := 1.0
	if p.Minimum != nil && n < *p.Minimum {
		n = up(*p.Minimum)
	}
	if p.Maximum != nil && n > *p.Maximum {
		n = down(*p.Maximum)
	}
	return n
}
