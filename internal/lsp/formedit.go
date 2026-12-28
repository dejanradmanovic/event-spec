package lsp

import (
	"fmt"
	"strings"

	"github.com/dejanradmanovic/event-spec/form"
)

type formEditParams struct {
	URI     string        `json:"uri"`
	Changes []form.Change `json:"changes"`
}

type textEdit struct {
	Range   lspRange `json:"range"`
	NewText string   `json:"newText"`
}

type workspaceEdit struct {
	Changes map[string][]textEdit `json:"changes"`
}

// formEdit makes changes to a document's text, each one replacing only what it changes, and
// returns the edit that turns the document as it is into the result, for the client to
// apply. Changes apply in order, so a later one sees an earlier one's result.
func (s *Server) formEdit(p formEditParams) (any, error) {
	d, err := s.formDocument(p.URI)
	if err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	if pub, reason := s.isPublished(d); pub {
		return nil, &rpcError{Code: codeInvalidParams, Message: reason}
	}
	if _, err := d.describe(); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	for _, c := range p.Changes {
		if form.IsIdentity(d.kind, c.Path) {
			return nil, &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf("%s can't be changed in a form", form.Dotted(c.Path))}
		}
	}
	text, err := form.Apply(d.kind, d.text, p.Changes)
	if err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	edits := []textEdit{}
	if text != d.text {
		edits = append(edits, minimalEdit(d.text, text))
	}
	return workspaceEdit{Changes: map[string][]textEdit{p.URI: edits}}, nil
}

// minimalEdit is one edit that turns before into after: the span between their common prefix
// and suffix.
func minimalEdit(before, after string) textEdit {
	start := 0
	for start < len(before) && start < len(after) && before[start] == after[start] {
		start++
	}
	endB, endA := len(before), len(after)
	for endB > start && endA > start && before[endB-1] == after[endA-1] {
		endB--
		endA--
	}
	return textEdit{
		Range:   lspRange{Start: positionAt(before, start), End: positionAt(before, endB)},
		NewText: after[start:endA],
	}
}

func positionAt(text string, offset int) position {
	line := strings.Count(text[:offset], "\n")
	lineStart := strings.LastIndex(text[:offset], "\n") + 1
	return position{Line: line, Character: utf16Len(text[lineStart:offset])}
}
