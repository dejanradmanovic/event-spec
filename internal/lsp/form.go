package lsp

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dejanradmanovic/event-spec/form"
	"github.com/dejanradmanovic/event-spec/internal/specschema"
	"github.com/dejanradmanovic/event-spec/spec"
)

// The form methods, for editors that edit workspace files in a form.
const (
	// MethodForm is a request, with params {"uri"}, for the Form of an event spec, source,
	// destination or event-spec.yaml.
	MethodForm = "event-spec/form"
	// MethodFormEdit is a request, with params {"uri", "changes"}, for the WorkspaceEdit that
	// makes the changes to the document. The client applies it.
	MethodFormEdit = "event-spec/formEdit"
)

// Form describes a document as a tree of fields, from its JSON Schema and its current text.
type Form struct {
	URI  string `json:"uri"`
	Kind string `json:"kind"`
	// ReadOnly is set for a published event spec version: its changes go in a new version.
	ReadOnly       bool   `json:"readOnly"`
	ReadOnlyReason string `json:"readOnlyReason,omitempty"`
	// Actions are commands the form offers, such as making the next version.
	Actions []FormAction `json:"actions"`
	Fields  []form.Field `json:"fields"`
	// Findings are the document's findings that aren't about one field.
	Findings []form.Finding `json:"findings"`
}

// FormAction is a command the client can run from the form, with workspace/executeCommand.
type FormAction struct {
	Title     string `json:"title"`
	Command   string `json:"command"`
	Arguments []any  `json:"arguments"`
}

type formParams struct {
	URI string `json:"uri"`
}

// formDocument is a document the form methods work on.
type formDocument struct {
	path, text string
	kind       string
	version    string // the version it says it has
}

func (s *Server) formDocument(uri string) (*formDocument, error) {
	path, ok := uriToPath(uri)
	if !ok {
		return nil, fmt.Errorf("not a file URI: %s", uri)
	}
	_, text, open := s.document(uri)
	if !open {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		text = string(data)
	}
	top := specschema.TopScalars(strings.Split(text, "\n"))
	kind := s.kindOf(path, top)
	if kind == "" {
		return nil, fmt.Errorf("%s isn't an event spec, source, destination or event-spec.yaml", filepath.Base(path))
	}
	return &formDocument{path: path, text: text, kind: kind, version: top["version"]}, nil
}

// describe is d's fields, or why it can't be edited in a form.
func (d *formDocument) describe() ([]form.Field, error) {
	fields, err := form.Describe(d.kind, d.text)
	if err != nil {
		return nil, fmt.Errorf("%s %w", filepath.Base(d.path), err)
	}
	return fields, nil
}

// published reports whether d is a published event spec version, which a form doesn't edit.
func (s *Server) isPublished(d *formDocument) (published bool, reason string) {
	if d.kind != "event" || s.cfg.Published == nil {
		return false, ""
	}
	ok, err := s.cfg.Published(d.path, []byte(d.text))
	if err != nil || !ok {
		return false, ""
	}
	return true, fmt.Sprintf("%s is published: a change to it goes in a new version", cmp.Or(d.version, "This version"))
}

func (s *Server) form(p formParams) (any, error) {
	d, err := s.formDocument(p.URI)
	if err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	fields, err := d.describe()
	if err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	f := Form{URI: p.URI, Kind: d.kind, Actions: []FormAction{}, Fields: fields}
	addChoices(d.kind, f.Fields, s.index())
	if d.kind == "event" && s.cfg.Scaffold != nil {
		f.Actions = append(f.Actions, FormAction{
			Title: "New version", Command: CommandNewVersion,
			Arguments: []any{map[string]any{"file": pathToURI(d.path)}},
		})
	}
	if pub, reason := s.isPublished(d); pub {
		f.ReadOnly, f.ReadOnlyReason = true, reason
	}

	// The findings validate reports on this file, on the field each is about.
	var findings []spec.Finding
	for _, finding := range s.report().Findings {
		if finding.Path != "" && cleanPath(filepath.FromSlash(finding.Path)) == cleanPath(d.path) {
			findings = append(findings, finding)
		}
	}
	f.Findings = form.Attach(f.Fields, findings)
	return f, nil
}
