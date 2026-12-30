// Package swift provides the Swift codegen engine.
package swift

import (
	_ "embed"
	"fmt"
	"path/filepath"
	"text/template"

	"github.com/dejanradmanovic/event-spec/codegen"
)

//go:embed templates/event.swift.tmpl
var eventTmpl string

//go:embed templates/eventspec.swift.tmpl
var eventSpecTmpl string

//go:embed templates/catalog.swift.tmpl
var catalogTmpl string

// swiftCase converts an enum value to a camelCase Swift enum case name,
// backtick-escaping it when it collides with a reserved word. The raw spec
// value is kept as the case's String raw value by the template.
func swiftCase(s string) string {
	return escapeKeyword(codegen.NotStartingWithDigit(codegen.ToCamelCase(codegen.ValueName(s))))
}

//go:embed templates/call.swift.tmpl
var callTmpl string

var samples = codegen.SampleLiterals{String: codegen.SwiftString, True: "true", Object: "[:]", Array: "[]"}

var funcMap = template.FuncMap{
	"sample":      samples.SampleLiteral,
	"swiftCase":   swiftCase,
	"swiftStr":    codegen.SwiftString,
	"stringList":  codegen.SwiftStringList,
	"float":       codegen.FormatFloat,
	"deref":       codegen.Deref,
	"anySampling": codegen.AnySampling,
}

func init() {
	codegen.Register(
		codegen.LangConfig{
			ID:         "swift",
			Namer:      CamelCaseNamer{},
			TypeMapper: SwiftTypeMapper{},
			FileExt:    ".swift",
		},
		&Engine{},
	)
}

// Engine generates Swift source files from TemplateData.
type Engine struct{}

// ExampleCall implements [codegen.Caller].
func (e *Engine) ExampleCall(ev codegen.EventTemplateData) (string, error) {
	return codegen.RenderCall(callTmpl, funcMap, ev)
}

// Generate writes one .swift file per event plus EventSpec.swift into outDir.
func (e *Engine) Generate(td codegen.TemplateData, outDir string) error {
	evtTmpl, err := template.New("event").Funcs(funcMap).Parse(eventTmpl)
	if err != nil {
		return fmt.Errorf("parse swift event template: %w", err)
	}

	for _, ev := range td.Events {
		if err := codegen.RenderFile(evtTmpl, ev, filepath.Join(outDir, ev.ClassName+".swift")); err != nil {
			return fmt.Errorf("render swift event %s: %w", ev.NameRaw, err)
		}
	}

	catTmpl, err := template.New("catalog").Funcs(funcMap).Parse(catalogTmpl)
	if err != nil {
		return fmt.Errorf("parse swift catalog template: %w", err)
	}
	if err := codegen.RenderFile(catTmpl, td, filepath.Join(outDir, "EventCatalog.swift")); err != nil {
		return fmt.Errorf("render swift catalog: %w", err)
	}

	specTmpl, err := template.New("eventspec").Funcs(funcMap).Parse(eventSpecTmpl)
	if err != nil {
		return fmt.Errorf("parse swift eventspec template: %w", err)
	}
	return codegen.RenderFile(specTmpl, td, filepath.Join(outDir, "EventSpec.swift"))
}
