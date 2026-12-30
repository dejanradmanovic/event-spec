package typescript

import (
	_ "embed"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"

	"github.com/dejanradmanovic/event-spec/codegen"
)

//go:embed templates/event.ts.tmpl
var eventTmpl string

//go:embed templates/index.ts.tmpl
var indexTmpl string

//go:embed templates/catalog.ts.tmpl
var catalogTmpl string

//go:embed templates/call.ts.tmpl
var callTmpl string

var samples = codegen.SampleLiterals{String: codegen.JSString, True: "true", Object: "{}", Array: "[]"}

var funcMap = template.FuncMap{
	"sample":     samples.SampleLiteral,
	"joinQuoted": codegen.JoinQuoted,
	"stringList": codegen.JSStringList,
	"js":         codegen.JSString,
	"jsKey":      jsKey,
	"jsQuote":    jsQuote,
	"comment":    codegen.CommentText,
	"float":      codegen.FormatFloat,
	"deref":      codegen.Deref,
}

var plainKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// jsKey writes an object key, in quotes if it needs them.
func jsKey(s string) string {
	if plainKey.MatchString(s) {
		return s
	}
	return codegen.JSString(s)
}

// jsQuote is codegen.JSString with single quotes.
func jsQuote(s string) string {
	double := codegen.JSString(s)
	inner := strings.ReplaceAll(double[1:len(double)-1], `\"`, `"`)
	return "'" + strings.ReplaceAll(inner, "'", `\'`) + "'"
}

func init() {
	codegen.Register(
		codegen.LangConfig{
			ID:         "typescript",
			Namer:      CamelCaseNamer{},
			TypeMapper: TSTypeMapper{},
			FileExt:    ".ts",
		},
		&Engine{},
	)
}

// Engine generates TypeScript source files from TemplateData.
type Engine struct{}

// ExampleCall implements [codegen.Caller].
func (e *Engine) ExampleCall(ev codegen.EventTemplateData) (string, error) {
	return codegen.RenderCall(callTmpl, funcMap, ev)
}

// Generate writes one .ts file per event plus index.ts into outDir.
func (e *Engine) Generate(td codegen.TemplateData, outDir string) error {
	evtTmpl, err := template.New("event").Funcs(funcMap).Parse(eventTmpl)
	if err != nil {
		return fmt.Errorf("parse ts event template: %w", err)
	}

	for _, ev := range td.Events {
		if err := codegen.RenderFile(evtTmpl, ev, filepath.Join(outDir, ev.NameRaw+".ts")); err != nil {
			return fmt.Errorf("render ts event %s: %w", ev.NameRaw, err)
		}
	}

	catTmpl, err := template.New("catalog").Funcs(funcMap).Parse(catalogTmpl)
	if err != nil {
		return fmt.Errorf("parse ts catalog template: %w", err)
	}
	if err := codegen.RenderFile(catTmpl, td, filepath.Join(outDir, "catalog.ts")); err != nil {
		return fmt.Errorf("render ts catalog: %w", err)
	}

	idxTmpl, err := template.New("index").Funcs(funcMap).Parse(indexTmpl)
	if err != nil {
		return fmt.Errorf("parse ts index template: %w", err)
	}
	return codegen.RenderFile(idxTmpl, td, filepath.Join(outDir, "index.ts"))
}
