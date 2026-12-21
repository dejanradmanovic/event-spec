package python

import "github.com/dejanradmanovic/event-spec/codegen"

// SnakeCaseNamer uses snake_case for functions, methods and fields and PascalCase for types
// (PEP 8). A function, module or field name that is a Python keyword gets a trailing
// underscore, as PEP 8 recommends.
//
// Type names are not escaped: the generated code never emits a bare event type name, only
// compounds such as ProductViewedProperties, which cannot be keywords.
type SnakeCaseNamer struct{}

// MethodName returns the snake_case function name for raw, which is also the event's module name.
func (SnakeCaseNamer) MethodName(raw string) string { return escapeKeyword(codegen.ToSnakeCase(raw)) }

// TypeName returns the PascalCase type name for raw.
func (SnakeCaseNamer) TypeName(raw string) string { return codegen.ToPascalCase(raw) }

// FieldName returns the snake_case field name for raw.
func (SnakeCaseNamer) FieldName(raw string) string { return escapeKeyword(codegen.ToSnakeCase(raw)) }

// pythonKeywords is keyword.kwlist for Python 3.11 and later. Soft keywords (match, case,
// type, _) are valid identifiers and are not escaped.
var pythonKeywords = map[string]bool{
	"False": true, "None": true, "True": true, "and": true, "as": true, "assert": true,
	"async": true, "await": true, "break": true, "class": true, "continue": true,
	"def": true, "del": true, "elif": true, "else": true, "except": true, "finally": true,
	"for": true, "from": true, "global": true, "if": true, "import": true, "in": true,
	"is": true, "lambda": true, "nonlocal": true, "not": true, "or": true, "pass": true,
	"raise": true, "return": true, "try": true, "while": true, "with": true, "yield": true,
}

func escapeKeyword(s string) string {
	if pythonKeywords[s] {
		return s + "_"
	}
	return s
}
