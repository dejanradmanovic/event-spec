package lsp

import (
	"testing"
)

func TestMinimalEdit(t *testing.T) {
	e := minimalEdit("a: 1\nb: héllo\n", "a: 1\nb: hallo\n")
	if e.Range.Start != (position{Line: 1, Character: 4}) || e.Range.End != (position{Line: 1, Character: 5}) || e.NewText != "a" {
		t.Errorf("edit = %+v", e)
	}
}
