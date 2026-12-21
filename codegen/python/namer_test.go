package python

import (
	"testing"

	"github.com/dejanradmanovic/event-spec/spec"
)

func TestSnakeCaseNamer(t *testing.T) {
	n := SnakeCaseNamer{}
	tests := []struct{ raw, method, typeName, field string }{
		{"product_viewed", "product_viewed", "ProductViewed", "product_viewed"},
		{"product-viewed", "product_viewed", "ProductViewed", "product_viewed"},
		{"return", "return_", "Return", "return_"},
		{"class", "class_", "Class", "class_"},
		{"from", "from_", "From", "from_"},
		{"lambda", "lambda_", "Lambda", "lambda_"},
		{"none", "none", "None", "none"},
		{"match", "match", "Match", "match"}, // soft keyword: a valid identifier
		{"type", "type", "Type", "type"},
	}
	for _, tt := range tests {
		if got := n.MethodName(tt.raw); got != tt.method {
			t.Errorf("MethodName(%q) = %q, want %q", tt.raw, got, tt.method)
		}
		if got := n.TypeName(tt.raw); got != tt.typeName {
			t.Errorf("TypeName(%q) = %q, want %q", tt.raw, got, tt.typeName)
		}
		if got := n.FieldName(tt.raw); got != tt.field {
			t.Errorf("FieldName(%q) = %q, want %q", tt.raw, got, tt.field)
		}
	}
}

func TestPythonTypeMapper(t *testing.T) {
	m := PythonTypeMapper{}
	tests := []struct {
		t    spec.PropertyType
		want string
	}{
		{spec.PropertyTypeString, "str"},
		{spec.PropertyTypeNumber, "float"},
		{spec.PropertyTypeInteger, "int"},
		{spec.PropertyTypeBoolean, "bool"},
		{spec.PropertyTypeObject, "dict[str, object]"},
		{spec.PropertyTypeArray, "list[object]"},
		{spec.PropertyType("unknown"), "object"},
	}
	for _, tt := range tests {
		if got := m.NativeType(spec.PropertyDef{Type: tt.t}); got != tt.want {
			t.Errorf("NativeType(%q) = %q, want %q", tt.t, got, tt.want)
		}
	}
	if got := m.OptionalType("str"); got != "NotRequired[str]" {
		t.Errorf("OptionalType(str) = %q", got)
	}
}

func TestPyStr(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Product Viewed", `"Product Viewed"`},
		{`first "class"`, `'first "class"'`},
		{`it's "x"`, `"it's \"x\""`},
		{"it's", `"it's"`},
		{"line\nbreak", `"line\nbreak"`},
		{`back\slash`, `"back\\slash"`},
	}
	for _, tt := range tests {
		if got := pyStr(tt.in); got != tt.want {
			t.Errorf("pyStr(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestLiteral(t *testing.T) {
	if got := literal([]string{"only"}); got != `"only"` {
		t.Errorf("one value: %q", got)
	}
	if got, want := literal([]string{"a", "b"}), "\n    \"a\",\n    \"b\",\n"; got != want {
		t.Errorf("two values: %q, want %q", got, want)
	}
}
