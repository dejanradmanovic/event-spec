// Package kotlin provides the Kotlin codegen engine.
package kotlin

import (
	_ "embed"
	"fmt"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/dejanradmanovic/event-spec/codegen"
)

//go:embed templates/event.kt.tmpl
var eventTmpl string

//go:embed templates/eventspec.kt.tmpl
var eventSpecTmpl string

//go:embed templates/catalog.kt.tmpl
var catalogTmpl string

// toUpperSnake converts a snake_case or space-separated value to UPPER_SNAKE_CASE
// for use as a Kotlin enum constant name.
func toUpperSnake(s string) string {
	words := codegen.SplitWords(codegen.ValueName(s))
	upper := make([]string, len(words))
	for i, w := range words {
		upper[i] = strings.ToUpper(w)
	}
	return codegen.NotStartingWithDigit(strings.Join(upper, "_"))
}

//go:embed templates/call.kt.tmpl
var callTmpl string

var samples = codegen.SampleLiterals{String: codegen.KotlinString, True: "true", Object: "emptyMap()", Array: "emptyList()"}

var funcMap = template.FuncMap{
	"sample":           samples.SampleLiteral,
	"kotlinStringList": codegen.KotlinStringList,
	"toUpperSnake":     toUpperSnake,
	"ktStr":            codegen.KotlinString,
	"upper":            strings.ToUpper,
	"float":            codegen.FormatFloat,
	"deref":            codegen.Deref,
}

func init() {
	codegen.Register(
		codegen.LangConfig{
			ID:         "kotlin",
			Namer:      CamelCaseNamer{},
			TypeMapper: KotlinTypeMapper{},
			FileExt:    ".kt",
		},
		&Engine{},
	)
}

// Engine generates Kotlin source files from TemplateData.
type Engine struct{}

// ExampleCall implements [codegen.Caller].
func (e *Engine) ExampleCall(ev codegen.EventTemplateData) (string, error) {
	return codegen.RenderCall(callTmpl, funcMap, ev)
}

// Generate writes one .kt file per event plus EventSpec.kt into outDir.
func (e *Engine) Generate(td codegen.TemplateData, outDir string) error {
	evtTmpl, err := template.New("event").Funcs(funcMap).Parse(eventTmpl)
	if err != nil {
		return fmt.Errorf("parse kotlin event template: %w", err)
	}

	for _, ev := range td.Events {
		if err := codegen.RenderFile(evtTmpl, ev, filepath.Join(outDir, ev.ClassName+".kt")); err != nil {
			return fmt.Errorf("render kotlin event %s: %w", ev.NameRaw, err)
		}
	}

	catTmpl, err := template.New("catalog").Funcs(funcMap).Parse(catalogTmpl)
	if err != nil {
		return fmt.Errorf("parse kotlin catalog template: %w", err)
	}
	if err := codegen.RenderFile(catTmpl, td, filepath.Join(outDir, "EventCatalog.kt")); err != nil {
		return fmt.Errorf("render kotlin catalog: %w", err)
	}

	specTmpl, err := template.New("eventspec").Funcs(funcMap).Parse(eventSpecTmpl)
	if err != nil {
		return fmt.Errorf("parse kotlin eventspec template: %w", err)
	}
	return codegen.RenderFile(specTmpl, td, filepath.Join(outDir, "EventSpec.kt"))
}
