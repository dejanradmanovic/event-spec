// Package audit scans a codebase for calls to generated event wrappers and reports
// coverage against the specs. Go is parsed with go/parser; the other languages are
// tokenized, so comments and strings are skipped, and their calls matched by shape.
package audit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// Location identifies a specific point in source code.
type Location struct {
	File string
	Line int
}

// Matcher scans a single source file and returns method usages found.
type Matcher interface {
	// Language identifies the language this matcher handles.
	Language() string
	// FileExtensions returns the file suffixes to scan (e.g. ".go", ".ts").
	FileExtensions() []string
	// FindUsages parses content and returns a map of method name → locations
	// where EventSpec methods were called, and a separate map of raw event
	// names extracted from untyped Track calls (rogue candidates).
	FindUsages(path string, content []byte) (methodCalls, rawTrackCalls map[string][]Location, err error)
}

// NewGoMatcher returns a Matcher for Go source files.
// It uses go/parser to detect SelectorExpr calls (typed EventSpec method calls)
// and also finds raw analytics.Event{Name: "..."} rogue calls.
func NewGoMatcher() Matcher { return &goMatcher{} }

// NewTypeScriptMatcher returns a Matcher for TypeScript/JavaScript source files.
func NewTypeScriptMatcher() Matcher { return &tsMatcher{} }

// NewSwiftMatcher returns a Matcher for Swift source files.
func NewSwiftMatcher() Matcher { return &swiftMatcher{} }

// NewKotlinMatcher returns a Matcher for Kotlin source and script files.
func NewKotlinMatcher() Matcher { return &kotlinMatcher{} }

// NewPythonMatcher returns a Matcher for Python source files.
func NewPythonMatcher() Matcher { return &pythonMatcher{} }

// ─── Go matcher ──────────────────────────────────────────────────────────────

type goMatcher struct{}

func (goMatcher) Language() string         { return "go" }
func (goMatcher) FileExtensions() []string { return []string{".go"} }

func (goMatcher) FindUsages(path string, content []byte) (methodCalls, rawTrackCalls map[string][]Location, err error) {
	fset := token.NewFileSet()
	f, parseErr := parser.ParseFile(fset, path, content, 0)
	if parseErr != nil {
		// Skip files that do not compile (e.g. build-tag excluded files).
		return nil, nil, nil //nolint:nilerr // intentional: parse errors in user code are non-fatal
	}

	methods := make(map[string][]Location)
	rawTracks := make(map[string][]Location)

	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		methodName := sel.Sel.Name
		pos := fset.Position(sel.Pos())
		loc := Location{File: path, Line: pos.Line}

		if methodName == "Track" {
			// Look for analytics.Event{Name: "<literal>"} in the args.
			for _, arg := range call.Args {
				if evName, ok := extractGoEventName(arg); ok {
					rawTracks[evName] = append(rawTracks[evName], loc)
				}
			}
			return true
		}

		methods[methodName] = append(methods[methodName], loc)
		return true
	})

	return methods, rawTracks, nil
}

// extractGoEventName attempts to extract the Name field from an analytics.Event
// composite literal, e.g. analytics.Event{Name: "Product Viewed"}.
func extractGoEventName(expr ast.Expr) (string, bool) {
	comp, ok := expr.(*ast.CompositeLit)
	if !ok {
		return "", false
	}
	for _, elt := range comp.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		ident, ok := kv.Key.(*ast.Ident)
		if !ok || ident.Name != "Name" {
			continue
		}
		lit, ok := kv.Value.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			continue
		}
		name := strings.Trim(lit.Value, `"`+"`")
		return name, true
	}
	return "", false
}

// ─── TypeScript matcher ───────────────────────────────────────────────────────

type tsMatcher struct{}

func (tsMatcher) Language() string         { return "typescript" }
func (tsMatcher) FileExtensions() []string { return []string{".ts", ".tsx", ".js", ".jsx"} }

func (tsMatcher) FindUsages(path string, content []byte) (methodCalls, rawTrackCalls map[string][]Location, err error) {
	methodCalls, rawTrackCalls = findCalls(path, tokenize(content, typeScriptSyntax))
	return methodCalls, rawTrackCalls, nil
}

// ─── Swift matcher ────────────────────────────────────────────────────────────

type swiftMatcher struct{}

func (swiftMatcher) Language() string         { return "swift" }
func (swiftMatcher) FileExtensions() []string { return []string{".swift"} }

func (swiftMatcher) FindUsages(path string, content []byte) (methodCalls, rawTrackCalls map[string][]Location, err error) {
	methodCalls, rawTrackCalls = findCalls(path, tokenize(content, swiftSyntax))
	return methodCalls, rawTrackCalls, nil
}

// ─── Kotlin matcher ───────────────────────────────────────────────────────────

type kotlinMatcher struct{}

func (kotlinMatcher) Language() string         { return "kotlin" }
func (kotlinMatcher) FileExtensions() []string { return []string{".kt", ".kts"} }

func (kotlinMatcher) FindUsages(path string, content []byte) (methodCalls, rawTrackCalls map[string][]Location, err error) {
	methodCalls, rawTrackCalls = findCalls(path, tokenize(content, kotlinSyntax))
	return methodCalls, rawTrackCalls, nil
}

// ─── Python matcher ───────────────────────────────────────────────────────────

type pythonMatcher struct{}

func (pythonMatcher) Language() string         { return "python" }
func (pythonMatcher) FileExtensions() []string { return []string{".py"} }

func (pythonMatcher) FindUsages(path string, content []byte) (methodCalls, rawTrackCalls map[string][]Location, err error) {
	methodCalls, rawTrackCalls = findPythonCalls(path, tokenizePython(content))
	return methodCalls, rawTrackCalls, nil
}
