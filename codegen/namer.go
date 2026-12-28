package codegen

import (
	"strings"
	"unicode"
)

// Namer converts raw snake_case identifiers into language-idiomatic names.
type Namer interface {
	MethodName(raw string) string
	TypeName(raw string) string
	FieldName(raw string) string
}

// ToPascalCase converts a snake_case or kebab-case string to PascalCase.
func ToPascalCase(s string) string {
	words := SplitWords(s)
	for i, w := range words {
		if w == "" {
			continue
		}
		words[i] = capitalize(w)
	}
	return strings.Join(words, "")
}

// ToCamelCase converts a snake_case or kebab-case string to camelCase.
func ToCamelCase(s string) string {
	words := SplitWords(s)
	for i, w := range words {
		if w == "" {
			continue
		}
		if i == 0 {
			words[i] = strings.ToLower(w)
		} else {
			words[i] = capitalize(w)
		}
	}
	return strings.Join(words, "")
}

// ToSnakeCase converts a snake_case, kebab-case or space-separated string to
// lower snake_case.
func ToSnakeCase(s string) string {
	words := SplitWords(s)
	for i, w := range words {
		words[i] = strings.ToLower(w)
	}
	return strings.Join(words, "_")
}

func capitalize(word string) string {
	first := []rune(word)[:1]
	return strings.ToUpper(string(first)) + strings.ToLower(word[len(string(first)):])
}

// SplitWords splits s on everything that can't be in an identifier, and on underscores.
func SplitWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}
