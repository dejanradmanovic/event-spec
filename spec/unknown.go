package spec

import (
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// UnknownField is a key in a YAML file that the target type has no field for.
// The loaders ignore such keys, so the validators report them: a typo or a key
// from outdated docs would otherwise drop a setting without a word.
type UnknownField struct {
	Path string // dotted path, such as "properties.price.requried"
	Line int
}

// unknownFields returns the keys in data that typ (a struct type) does not
// declare, at any depth. Keys under a map field (such as properties or a
// destination's config) are names, not fields, so only the values under them
// are checked. Unparseable input yields nil; the loader reports that error.
func unknownFields(data []byte, typ reflect.Type) []UnknownField {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || len(doc.Content) == 0 {
		return nil
	}
	var out []UnknownField
	walkUnknown(doc.Content[0], typ, "", &out)
	return out
}

func walkUnknown(node *yaml.Node, typ reflect.Type, path string, out *[]UnknownField) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	switch typ.Kind() {
	case reflect.Struct:
		if node.Kind != yaml.MappingNode {
			return
		}
		fields := yamlFields(typ)
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			field, ok := fields[key.Value]
			if !ok {
				*out = append(*out, UnknownField{Path: joinPath(path, key.Value), Line: key.Line})
				continue
			}
			walkUnknown(value, field, joinPath(path, key.Value), out)
		}
	case reflect.Map:
		if node.Kind != yaml.MappingNode {
			return
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			walkUnknown(node.Content[i+1], typ.Elem(), joinPath(path, node.Content[i].Value), out)
		}
	case reflect.Slice, reflect.Array:
		if node.Kind != yaml.SequenceNode {
			return
		}
		for i, item := range node.Content {
			walkUnknown(item, typ.Elem(), fmt.Sprintf("%s[%d]", path, i), out)
		}
	default:
		// Scalars and interfaces (such as a property's default) have no fields.
	}
}

// yamlFields maps each YAML key a struct type reads to its field type.
func yamlFields(typ reflect.Type) map[string]reflect.Type {
	fields := map[string]reflect.Type{}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if !f.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = strings.ToLower(f.Name)
		}
		fields[name] = f.Type
	}
	return fields
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// eventFieldHints names where an event spec key that moved now belongs.
var eventFieldHints = map[string]string{
	"sampling":   "sampling goes under hooks: hooks.sampling",
	"validation": "validation goes under hooks: hooks.validation",
}

// destinationFieldHints names the key a destination uses instead.
var destinationFieldHints = map[string]string{
	"type": "name the provider with provider:",
}

func unknownFieldErrors(file string, fields []UnknownField, hints map[string]string) []ValidationError {
	errs := make([]ValidationError, 0, len(fields))
	for _, f := range fields {
		msg := fmt.Sprintf("unknown field (line %d)", f.Line)
		if hint, ok := hints[f.Path]; ok {
			msg += "; " + hint
		}
		errs = append(errs, ValidationError{File: file, Field: f.Path, Message: msg})
	}
	return errs
}
