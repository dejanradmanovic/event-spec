package audit

import (
	"strings"
	"testing"
)

// idents lists the identifiers and strings tokenize finds, as "name@line" and "'value'@line".
func idents(src string, syntax cSyntax) string {
	var out []string
	for _, t := range tokenize([]byte(src), syntax) {
		switch t.kind {
		case tokenIdent:
			out = append(out, t.text+"@"+itoa(t.line))
		case tokenString:
			out = append(out, "'"+t.text+"'@"+itoa(t.line))
		case tokenPunct:
		}
	}
	return strings.Join(out, " ")
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

func TestTokenize(t *testing.T) {
	for _, tc := range []struct {
		name   string
		syntax cSyntax
		src    string
		want   string
	}{
		{"line comment", typeScriptSyntax, "a // b c\nd", "a@1 d@2"},
		{"block comment", typeScriptSyntax, "a /* b\nc */ d", "a@1 d@2"},
		{"unnested block comment", typeScriptSyntax, "a /* /* b */ c */", "a@1 c@1"},
		{"nested block comment", swiftSyntax, "a /* /* b */ c */ d", "a@1 d@1"},
		{"strings", typeScriptSyntax, `a "x.y()" 'z' b`, "a@1 'x.y()'@1 'z'@1 b@1"},
		{"escapes", typeScriptSyntax, `"a\"b" c`, `'a"b'@1 c@1`},
		{"a string stops at a line break", typeScriptSyntax, "\"abc\nd", "'abc'@1 d@2"},
		{"template literal", typeScriptSyntax, "`a\n${b.c(\"d\")}e` f", "'a\ne'@1 b@2 c@2 'd'@2 f@2"},
		{"template literal braces", typeScriptSyntax, "`${ {x: 1}.y }` z", "''@1 x@1 y@1 z@1"},
		{"swift interpolation", swiftSyntax, `"a\(b.c())d" e`, "'ad'@1 b@1 c@1 e@1"},
		{"triple-quoted string", swiftSyntax, "\"\"\"\na.b()\n\"\"\" c", "'\na.b()\n'@1 c@3"},
		{"raw string", swiftSyntax, `#"a"b"# c`, `'a"b'@1 c@1`},
		{"unterminated comment", typeScriptSyntax, "a /* b", "a@1"},
		{"unterminated string", typeScriptSyntax, "a `b", "a@1 'b'@1"},
		{"numbers", typeScriptSyntax, "1.5e3 x", "x@1"},
	} {
		if got := idents(tc.src, tc.syntax); got != tc.want {
			t.Errorf("%s: %q\n got  %s\n want %s", tc.name, tc.src, got, tc.want)
		}
	}
}

func pyIdents(src string) string {
	var out []string
	for _, t := range tokenizePython([]byte(src)) {
		switch t.kind {
		case tokenIdent:
			out = append(out, t.text+"@"+itoa(t.line))
		case tokenString:
			out = append(out, "'"+t.text+"'@"+itoa(t.line))
		case tokenPunct:
		}
	}
	return strings.Join(out, " ")
}

func TestTokenizePython(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"comment", "a # b.c()\nd", "a@1 d@2"},
		{"strings", `a "b.c()" 'd' e`, "a@1 'b.c()'@1 'd'@1 e@1"},
		{"docstring", "\"\"\"\nx.y()\n\"\"\"\nz", "'\nx.y()\n'@1 z@4"},
		{"single-quoted triple", "'''a'''b", "'a'@1 b@1"},
		{"prefixes", `r"a\d" b"x" rb'y' z`, `'a\d'@1 'x'@1 'y'@1 z@1`},
		{"f-string field", `f"a{b.c(1)}d{{e}}" g`, "'ad{e}'@1 b@1 c@1 g@1"},
		{"a prefix-like name isn't a prefix", `rf = 1`, "rf@1"},
		{"a string stops at a line break", "'abc\nd", "'abc'@1 d@2"},
		{"unterminated docstring", `"""abc`, "'abc'@1"},
	} {
		if got := pyIdents(tc.src); got != tc.want {
			t.Errorf("%s: %q\n got  %s\n want %s", tc.name, tc.src, got, tc.want)
		}
	}
}
