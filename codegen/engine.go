// Package codegen transforms event specs into typed language wrappers using text/template.
package codegen

import (
	"fmt"
	"os"

	"github.com/dejanradmanovic/event-spec/spec"
)

// Engine renders TemplateData into language-specific source files.
type Engine interface {
	Generate(td TemplateData, outDir string) error
}

// Option configures what Run generates.
type Option func(*options)

type options struct {
	clientValidation bool
}

// WithClientValidation makes generated track calls validate each event against its spec
// before sending: the source's client_validation.
func WithClientValidation(on bool) Option {
	return func(o *options) { o.clientValidation = on }
}

// Run resolves the engine for lang, builds template data, and generates output files into outDir.
// workspace, source, and pkg are metadata embedded in generated file headers and import paths.
func Run(events []*spec.EventDef, lang, outDir, workspace, source, pkg string, opts ...Option) error {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	entry, ok := registry[lang]
	if !ok {
		return fmt.Errorf("unsupported language: %q", lang)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}
	td := buildTemplateData(events, entry.config, workspace, source, pkg, o)
	return entry.engine.Generate(td, outDir)
}
