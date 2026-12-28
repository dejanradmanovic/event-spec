package codegen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Text from a spec gets into generated code only through these functions, strconv.Quote for Go
// and the Python engine's pyStr, so that it stays text whatever it says. Names are identifiers
// already: Run refuses any others.

// JSString quotes s as a JavaScript or TypeScript string literal.
func JSString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return strings.TrimSuffix(b.String(), "\n")
}

// KotlinString quotes s as a Kotlin string literal. An unescaped '$' would start a template.
func KotlinString(s string) string {
	return quoteWith(s, "$", func(r rune) string {
		var b strings.Builder
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&b, `\u%04x`, unit)
		}
		return b.String()
	})
}

// SwiftString quotes s as a Swift string literal. An interpolation starts with a backslash,
// which is escaped.
func SwiftString(s string) string {
	return quoteWith(s, "", func(r rune) string { return fmt.Sprintf(`\u{%x}`, r) })
}

// quoteWith double-quotes s, with a backslash before quotes, backslashes and the characters in
// special, and each character that isn't visible written by escape.
func quoteWith(s, special string, escape func(rune) string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\' || strings.ContainsRune(special, r):
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case !unicode.IsPrint(r):
			b.WriteString(escape(r))
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// CommentText makes s fit into a comment: on one line, without what ends a block comment or
// starts one inside it.
func CommentText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.In(r, unicode.Zl, unicode.Zp) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	return strings.NewReplacer("*/", "* /", "/*", "/ *").Replace(s)
}

// ValueName turns an enum value, which can be any text, into words that a naming function makes
// an identifier of. A value without letters and digits is named after its characters.
func ValueName(value string) string {
	if len(SplitWords(value)) > 0 {
		return value
	}
	if value == "" {
		return "empty"
	}
	var b strings.Builder
	for _, r := range value {
		fmt.Fprintf(&b, "u%04x", r)
	}
	return b.String()
}

// NotStartingWithDigit puts an underscore before an identifier that starts with a digit.
func NotStartingWithDigit(identifier string) string {
	if identifier != "" && unicode.IsDigit([]rune(identifier)[0]) {
		return "_" + identifier
	}
	return identifier
}
