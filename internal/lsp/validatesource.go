package lsp

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dejanradmanovic/event-spec/spec"
)

// sourceFindings are the findings of report that concern the source named name: those on its
// own file, on the event specs its events patterns include and on the destinations it sends
// to. The workspace is checked as a whole, since a source depends on what it names.
func (s *Server) sourceFindings(report spec.Report, name string) ([]spec.Finding, error) {
	s.mu.Lock()
	opts := s.opts
	s.mu.Unlock()
	sources, _ := spec.WalkSourceDefs(opts.SourcesDir)
	var src *spec.SourceDef
	for _, d := range sources {
		if d.Name == name {
			src = d
		}
	}
	if src == nil {
		return nil, fmt.Errorf("no source named %s", name)
	}
	files := map[string]bool{cleanPath(src.SourcePath): true}
	if dests, _ := spec.WalkDestinationDefs(opts.DestinationsDir); len(src.Destinations) > 0 {
		for _, d := range dests {
			for _, want := range src.Destinations {
				if d.Name == want {
					files[cleanPath(d.SourcePath)] = true
				}
			}
		}
	}

	// An event spec's file is <specs>/<namespace>/<name>/<version>.yaml.
	includes := func(path string) bool {
		if opts.SpecsDir == "" {
			return false
		}
		rel, err := filepath.Rel(cleanPath(opts.SpecsDir), path)
		if err != nil || strings.HasPrefix(rel, "..") {
			return false
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) != 3 {
			return false
		}
		if len(src.Events) == 0 {
			return true // a source without events includes every event
		}
		for _, pattern := range src.Events {
			if spec.MatchesEventPattern(pattern, parts[0], parts[1]) {
				return true
			}
		}
		return false
	}

	out := []spec.Finding{}
	for _, f := range report.Findings {
		if f.Path == "" {
			continue
		}
		path := cleanPath(filepath.FromSlash(f.Path))
		if files[path] || includes(path) {
			out = append(out, f)
		}
	}
	return out, nil
}

// validateSource reports what concerns the source named name: a message with the counts, and
// each finding in the log.
func (s *Server) validateSource(report spec.Report, name string) (any, error) {
	findings, err := s.sourceFindings(report, name)
	if err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	errs, warns, notes := 0, 0, 0
	for _, f := range findings {
		switch f.Severity {
		case spec.SeverityError:
			errs++
		case spec.SeverityWarning:
			warns++
		case spec.SeverityNote:
			notes++
		}
		_ = s.out.notify("window/logMessage", showMessageParams{Type: messageInfo, Message: string(f.Severity) + ": " + f.String()})
	}
	msgType := messageInfo
	if errs > 0 {
		msgType = messageError
	}
	_ = s.out.notify("window/showMessage", showMessageParams{
		Type:    msgType,
		Message: fmt.Sprintf("event-spec validate %s: %s", name, countText(errs, warns)),
	})
	return map[string]any{"ok": errs == 0, "errors": errs, "warnings": warns, "notes": notes}, nil
}
