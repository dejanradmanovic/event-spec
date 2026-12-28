package codegen

import (
	"bytes"
	"fmt"
	"go/format"
	"os"
	"strconv"
	"strings"
	"text/template"
)

// JoinQuoted formats ss as `"a" | "b" | "c"`, a TypeScript union of string literals.
func JoinQuoted(ss []string) string {
	quoted := make([]string, len(ss))
	for i, s := range ss {
		quoted[i] = JSString(s)
	}
	return strings.Join(quoted, " | ")
}

// StringList formats ss as `"a", "b"`: double-quoted string literals, separated by commas.
// The escapes are valid in Go and Python; the other languages have their own.
func StringList(ss []string) string { return listOf(ss, strconv.Quote) }

// JSStringList is StringList for JavaScript and TypeScript.
func JSStringList(ss []string) string { return listOf(ss, JSString) }

// KotlinStringList is StringList for Kotlin.
func KotlinStringList(ss []string) string { return listOf(ss, KotlinString) }

// SwiftStringList is StringList for Swift.
func SwiftStringList(ss []string) string { return listOf(ss, SwiftString) }

func listOf(ss []string, quote func(string) string) string {
	quoted := make([]string, len(ss))
	for i, s := range ss {
		quoted[i] = quote(s)
	}
	return strings.Join(quoted, ", ")
}

// RenderFile executes tmpl with data and writes the result to path.
func RenderFile(tmpl *template.Template, data any, path string) error {
	return renderFormatted(tmpl, data, path, false)
}

// RenderGoFile executes tmpl with data, formats the result with gofmt, and writes it to path.
func RenderGoFile(tmpl *template.Template, data any, path string) error {
	return renderFormatted(tmpl, data, path, true)
}

func renderFormatted(tmpl *template.Template, data any, path string, gofmt bool) error {
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return fmt.Errorf("execute template: %w", err)
	}
	src := buf.Bytes()
	if gofmt {
		formatted, err := format.Source(src)
		if err != nil {
			return fmt.Errorf("format %s: %w\n--- source ---\n%s", path, err, src)
		}
		src = formatted
	}
	if err := os.WriteFile(path, src, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// FormatFloat formats f as a floating-point literal that always has a decimal point or an
// exponent, such as "0.5", "100.0" or "1e-05", so it reads as a float in every target
// language (Kotlin needs "100.0" for a Double).
func FormatFloat(f float64) string {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eEn") {
		s += ".0"
	}
	return s
}

// Deref returns the value p points to; templates call it after checking p is not nil.
func Deref(p *float64) float64 { return *p }
