// Package specschema reads the JSON Schemas of event-spec's files, for code that describes a
// file's settings: the form package and the language server.
package specschema

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/dejanradmanovic/event-spec/spec"
)

// Schema is a decoded JSON Schema, or a part of one.
type Schema = map[string]any

// All is the schema of each kind of file. It is shared, so don't change it.
var All = sync.OnceValue(loadSchemas)

func loadSchemas() map[string]Schema {
	out := map[string]Schema{}
	for _, kind := range spec.SchemaKinds {
		data, ok := spec.JSONSchema(kind)
		if !ok {
			continue
		}
		var s Schema
		if json.Unmarshal(data, &s) != nil {
			continue
		}
		// JSON is YAML: its node tree keeps the key order a map loses.
		var node yaml.Node
		if yaml.Unmarshal(data, &node) == nil && len(node.Content) == 1 {
			annotateOrder(node.Content[0], s)
		}
		out[kind] = s
	}
	return out
}

// orderKey holds, in a schema with properties, their names in the order the schema lists them.
const orderKey = "x-order"

// annotateOrder records the order of every properties object in v, the decoded form of node.
func annotateOrder(node *yaml.Node, v any) {
	switch val := v.(type) {
	case map[string]any:
		if node.Kind != yaml.MappingNode {
			return
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, child := node.Content[i].Value, node.Content[i+1]
			if key == "properties" && child.Kind == yaml.MappingNode {
				order := make([]any, 0, len(child.Content)/2)
				for j := 0; j < len(child.Content); j += 2 {
					order = append(order, child.Content[j].Value)
				}
				val[orderKey] = order
				// Its keys are names, not schema keywords: an event has a setting named properties.
				named, _ := val[key].(map[string]any)
				for j := 0; j+1 < len(child.Content); j += 2 {
					annotateOrder(child.Content[j+1], named[child.Content[j].Value])
				}
				continue
			}
			annotateOrder(child, val[key])
		}
	case []any:
		if node.Kind != yaml.SequenceNode {
			return
		}
		for i, item := range val {
			if i < len(node.Content) {
				annotateOrder(node.Content[i], item)
			}
		}
	}
}

// PropertyOrder is s's property names in the schema's order; any without a recorded place,
// sorted, after them.
func PropertyOrder(s Schema) []string {
	props, _ := s["properties"].(map[string]any)
	seen := map[string]bool{}
	var out []string
	if order, ok := s[orderKey].([]any); ok {
		for _, k := range order {
			if name, ok := k.(string); ok && props[name] != nil && !seen[name] {
				out = append(out, name)
				seen[name] = true
			}
		}
	}
	var rest []string
	for name := range props {
		if !seen[name] {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

var topLevel = regexp.MustCompile(`^([^\s#'"-][^:]*|"[^"]*"|'[^']*'):(?:\s+(.*))?$`)

// TopScalars are a document's top-level keys and their scalar values, as written.
func TopScalars(lines []string) map[string]string {
	out := map[string]string{}
	for _, l := range lines {
		m := topLevel.FindStringSubmatch(strings.TrimRight(l, "\r"))
		if m == nil {
			continue
		}
		out[Unquote(m[1])] = Unquote(stripComment(m[2]))
	}
	return out
}

func stripComment(v string) string {
	if i := strings.Index(v, " #"); i >= 0 && !strings.HasPrefix(strings.TrimSpace(v), `"`) {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

// Unquote is a YAML scalar without its quotes.
func Unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}

// Root is a kind's schema with the then branch of each if/then whose condition the
// document's top-level values meet merged in: a destination's provider-specific config.
func Root(kind string, top map[string]string) Schema {
	root := All()[kind]
	all, _ := root["allOf"].([]any)
	for _, a := range all {
		branch, _ := a.(map[string]any)
		cond, _ := branch["if"].(map[string]any)
		props, _ := cond["properties"].(map[string]any)
		if len(props) == 0 {
			continue
		}
		met := true
		for key, p := range props {
			want, _ := p.(map[string]any)["const"].(string)
			if top[key] != want {
				met = false
			}
		}
		if then, ok := branch["then"].(map[string]any); ok && met {
			root = merge(root, then)
		}
	}
	return root
}

func merge(a, b Schema) Schema {
	out := Schema{}
	for k, v := range a {
		out[k] = v
	}
	if req := unionRequired(a, b); len(req) > 0 {
		out["required"] = req
	}
	bp, _ := b["properties"].(map[string]any)
	if len(bp) == 0 {
		return out
	}
	ap, _ := a["properties"].(map[string]any)
	props := map[string]any{}
	for k, v := range ap {
		props[k] = v
	}
	for k, v := range bp {
		as, aok := props[k].(map[string]any)
		bs, bok := v.(map[string]any)
		if aok && bok {
			props[k] = merge(as, bs)
		} else {
			props[k] = v
		}
	}
	out["properties"] = props
	order := append([]any{}, toAnySlice(PropertyOrder(a))...)
	for _, k := range PropertyOrder(b) {
		if _, inA := ap[k]; !inA {
			order = append(order, k)
		}
	}
	out[orderKey] = order
	return out
}

// unionRequired is the keys either schema requires, a's first.
func unionRequired(a, b Schema) []any {
	var out []any
	seen := map[any]bool{}
	for _, s := range []Schema{a, b} {
		req, _ := s["required"].([]any)
		for _, r := range req {
			if !seen[r] {
				seen[r] = true
				out = append(out, r)
			}
		}
	}
	return out
}

func toAnySlice(names []string) []any {
	out := make([]any, len(names))
	for i, n := range names {
		out[i] = n
	}
	return out
}

// Child is the schema of a key, or "[]" for a list's items, of an object or list schema.
func Child(s Schema, seg string) Schema {
	if s == nil {
		return nil
	}
	if seg == "[]" {
		items, _ := s["items"].(map[string]any)
		return items
	}
	if props, ok := s["properties"].(map[string]any); ok {
		if p, ok := props[seg].(map[string]any); ok {
			return p
		}
	}
	extra, _ := s["additionalProperties"].(map[string]any)
	return extra
}

// Resolve is the schema at path below root, or nil when there is none.
func Resolve(root Schema, path []string) Schema {
	s := root
	for _, seg := range path {
		if s = Child(s, seg); s == nil {
			return nil
		}
	}
	return s
}

// Values are the values a schema allows, when it names them: its enum, the enums of its
// anyOf branches, or true and false.
func Values(s Schema) []string {
	if s == nil {
		return nil
	}
	var out []string
	add := func(list any) {
		items, _ := list.([]any)
		for _, v := range items {
			out = append(out, fmt.Sprint(v))
		}
	}
	add(s["enum"])
	if anyOf, ok := s["anyOf"].([]any); ok {
		for _, a := range anyOf {
			if m, ok := a.(map[string]any); ok {
				add(m["enum"])
			}
		}
	}
	if len(out) == 0 && strings.Contains(TypeOf(s), "boolean") {
		out = []string{"true", "false"}
	}
	return out
}

// TypeOf is the type a schema allows, or its types joined with "or".
func TypeOf(s Schema) string {
	switch t := s["type"].(type) {
	case string:
		return t
	case []any:
		parts := make([]string, 0, len(t))
		for _, v := range t {
			parts = append(parts, fmt.Sprint(v))
		}
		return strings.Join(parts, " or ")
	}
	return ""
}
