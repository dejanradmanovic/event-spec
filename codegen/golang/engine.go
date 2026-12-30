package golang

import (
	_ "embed"
	"fmt"
	"go/format"
	"path/filepath"
	"strconv"
	"text/template"

	"github.com/dejanradmanovic/event-spec/codegen"
)

//go:embed templates/event.go.tmpl
var eventTmpl string

//go:embed templates/eventspec.go.tmpl
var eventSpecTmpl string

//go:embed templates/call.go.tmpl
var callTmpl string

var samples = codegen.SampleLiterals{String: strconv.Quote, True: "true", Object: "map[string]any{}", Array: "[]any{}"}

var funcMap = template.FuncMap{
	"sample":     samples.SampleLiteral,
	"valueName":  func(value string) string { return codegen.ToPascalCase(codegen.ValueName(value)) },
	"comment":    codegen.CommentText,
	"stringList": codegen.StringList,
	"goStr":      strconv.Quote,
}

func init() {
	codegen.Register(
		codegen.LangConfig{
			ID:         "go",
			Namer:      GoNamer{},
			TypeMapper: GoTypeMapper{},
			FileExt:    ".go",
		},
		&Engine{},
	)
}

// Engine generates Go source files from TemplateData.
type Engine struct{}

// ExampleCall implements [codegen.Caller].
func (e *Engine) ExampleCall(ev codegen.EventTemplateData) (string, error) {
	call, err := codegen.RenderCall(callTmpl, funcMap, ev)
	if err != nil {
		return "", err
	}
	formatted, err := format.Source([]byte(call))
	return string(formatted), err
}

// Generate writes one .go file per event plus eventspec.go into outDir.
func (e *Engine) Generate(td codegen.TemplateData, outDir string) error {
	evtTmpl, err := template.New("event").Funcs(funcMap).Parse(eventTmpl)
	if err != nil {
		return fmt.Errorf("parse go event template: %w", err)
	}

	for _, ev := range td.Events {
		if err := codegen.RenderGoFile(evtTmpl, ev, filepath.Join(outDir, ev.NameRaw+".go")); err != nil {
			return fmt.Errorf("render go event %s: %w", ev.NameRaw, err)
		}
	}

	specTmpl, err := template.New("eventspec").Funcs(funcMap).Parse(eventSpecTmpl)
	if err != nil {
		return fmt.Errorf("parse go eventspec template: %w", err)
	}
	return codegen.RenderGoFile(specTmpl, td, filepath.Join(outDir, "eventspec.go"))
}
