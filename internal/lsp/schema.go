package lsp

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/dejanradmanovic/event-spec/spec"
)

type schema = map[string]any

func loadSchemas() map[string]schema {
	out := map[string]schema{}
	for _, kind := range spec.SchemaKinds {
		data, ok := spec.JSONSchema(kind)
		if !ok {
			continue
		}
		var s schema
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

// propertyOrder is s's property names in the schema's order; any without a recorded place,
// sorted, after them.
func propertyOrder(s schema) []string {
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

// topScalars are a document's top-level keys and their scalar values, as written.
func topScalars(lines []string) map[string]string {
	out := map[string]string{}
	for _, l := range lines {
		m := topLevel.FindStringSubmatch(strings.TrimRight(l, "\r"))
		if m == nil {
			continue
		}
		out[unquote(m[1])] = unquote(stripComment(m[2]))
	}
	return out
}

func stripComment(v string) string {
	if i := strings.Index(v, " #"); i >= 0 && !strings.HasPrefix(strings.TrimSpace(v), `"`) {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}

// kindOf is which schema describes a document: the one its $schema names, or else the one
// for where it is in the workspace; "" for a file that isn't a workspace file.
func (s *Server) kindOf(path string, top map[string]string) string {
	if url := top["$schema"]; url != "" {
		for _, kind := range spec.SchemaKinds {
			if url == spec.SchemaURL(kind) {
				return kind
			}
		}
		return ""
	}
	s.mu.Lock()
	opts := s.opts
	s.mu.Unlock()
	switch {
	case opts.ConfigPath != "" && cleanPath(opts.ConfigPath) == path,
		opts.ConfigPath == "" && filepath.Base(path) == "event-spec.yaml":
		return "workspace"
	case within(opts.SourcesDir, path):
		return "source"
	case within(opts.DestinationsDir, path):
		return "destination"
	}
	// An event spec must have $schema, so a file in the specs directory without it is none.
	return ""
}

func within(dir, path string) bool {
	if dir == "" {
		return false
	}
	rel, err := filepath.Rel(cleanPath(dir), path)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..")
}

// rootSchema is a kind's schema with the then branch of each if/then whose condition the
// document's top-level values meet merged in: a destination's provider-specific config.
func (s *Server) rootSchema(kind string, top map[string]string) schema {
	root := s.schemas[kind]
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

func merge(a, b schema) schema {
	out := schema{}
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
	order := append([]any{}, toAnySlice(propertyOrder(a))...)
	for _, k := range propertyOrder(b) {
		if _, inA := ap[k]; !inA {
			order = append(order, k)
		}
	}
	out[orderKey] = order
	return out
}

// unionRequired is the keys either schema requires, a's first.
func unionRequired(a, b schema) []any {
	var out []any
	seen := map[any]bool{}
	for _, s := range []schema{a, b} {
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

// child is the schema of a key, or "[]" for a list's items, of an object or list schema.
func child(s schema, seg string) schema {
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

func resolve(root schema, path []string) schema {
	s := root
	for _, seg := range path {
		if s = child(s, seg); s == nil {
			return nil
		}
	}
	return s
}

// cursor is where in the YAML structure a position is.
type cursor struct {
	path      []string // the keys of the mappings that hold it, from the top; "[]" for a list item
	key       string   // the key whose value it is in, when inValue
	inValue   bool
	keyIndent int
	siblings  map[string]bool // keys already in the mapping, at key position
	prefix    string          // what is typed before the cursor
}

// lineShape splits a line into its indentation, whether it is a list item, and the rest.
func lineShape(line string) (indent int, item bool, contentIndent int, rest string) {
	indent = len(line) - len(strings.TrimLeft(line, " "))
	rest = line[indent:]
	contentIndent = indent
	if rest == "-" || strings.HasPrefix(rest, "- ") {
		item = true
		after := strings.TrimPrefix(rest, "-")
		trimmed := strings.TrimLeft(after, " ")
		contentIndent = indent + 1 + len(after) - len(trimmed)
		rest = trimmed
	}
	return indent, item, contentIndent, rest
}

// keyOf is the key a line's content (after any "- ") starts with, and whether it has one.
func keyOf(rest string) (string, bool) {
	i := strings.Index(rest, ":")
	if i <= 0 || (i+1 < len(rest) && rest[i+1] != ' ' && rest[i+1] != '\t') {
		return "", false
	}
	key := strings.TrimSpace(rest[:i])
	if strings.HasPrefix(key, "#") {
		return "", false
	}
	return unquote(key), true
}

func blank(line string) bool {
	t := strings.TrimSpace(line)
	return t == "" || strings.HasPrefix(t, "#")
}

func cursorAt(lines []string, line, char int) cursor {
	text := strings.TrimRight(lines[line], "\r")
	before := text[:byteOffset(text, char)]
	indent, item, contentIndent, rest := lineShape(before)
	if strings.TrimSpace(before) == "" {
		indent, item, contentIndent, rest = len(before), false, len(before), ""
	}

	c := cursor{keyIndent: contentIndent}
	if key, ok := keyOf(rest); ok {
		c.inValue, c.key = true, key
		c.prefix = strings.TrimSpace(rest[strings.Index(rest, ":")+1:])
	} else if item {
		c.inValue = true // a list item's scalar value
		c.prefix = strings.TrimSpace(rest)
	} else {
		c.prefix = strings.TrimSpace(rest)
	}

	// The keys of the mappings that hold the cursor, nearest first.
	var parents []string
	target, needList := contentIndent, false
	if item {
		parents = append(parents, "[]")
		target, needList = indent, true
	}
	for i := line - 1; i >= 0 && (target > 0 || needList); i-- {
		l := strings.TrimRight(lines[i], "\r")
		if blank(l) {
			continue
		}
		ind, isItem, ci, r := lineShape(l)
		key, hasKey := keyOf(r)
		switch {
		case needList && isItem && ind == target:
			continue // another item of the same list
		case needList && !isItem && hasKey && ind <= target:
			parents = append(parents, key)
			target, needList = ind, false
		case !needList && isItem && ci == target && ind < target:
			parents = append(parents, "[]") // the cursor's key is in this item's mapping
			target, needList = ind, true
		case !needList && hasKey && ci < target:
			parents = append(parents, key)
			if isItem {
				parents = append(parents, "[]") // a key inside a list item's mapping
				target, needList = ind, true
			} else {
				target = ci
			}
		}
	}
	for i := len(parents) - 1; i >= 0; i-- {
		c.path = append(c.path, parents[i])
	}

	if !c.inValue {
		c.siblings = siblings(lines, line, contentIndent)
	}
	return c
}

// siblings are the keys of the mapping a line is in, other than its own.
func siblings(lines []string, line, indent int) map[string]bool {
	out := map[string]bool{}
	scan := func(i int, up bool) bool {
		l := strings.TrimRight(lines[i], "\r")
		if blank(l) {
			return true
		}
		ind, isItem, ci, r := lineShape(l)
		key, hasKey := keyOf(r)
		if isItem && ci == indent {
			if up && hasKey {
				out[key] = true // the first key of the item the line is in
			}
			return false
		}
		if ind < indent {
			return false
		}
		if ind == indent && hasKey {
			out[key] = true
		}
		return true
	}
	for i := line - 1; i >= 0 && scan(i, true); i-- {
	}
	for i := line + 1; i < len(lines) && scan(i, false); i++ {
	}
	return out
}

func (s *Server) context(uri string, pos position) (kind string, root schema, c cursor, lines []string, ok bool) {
	path, text, found := s.document(uri)
	if !found {
		return "", nil, cursor{}, nil, false
	}
	lines = strings.Split(text, "\n")
	if pos.Line < 0 || pos.Line >= len(lines) {
		return "", nil, cursor{}, nil, false
	}
	top := topScalars(lines)
	kind = s.kindOf(path, top)
	if kind == "" {
		return "", nil, cursor{}, nil, false
	}
	return kind, s.rootSchema(kind, top), cursorAt(lines, pos.Line, pos.Character), lines, true
}

func (s *Server) completion(p textDocumentPositionParams) completionList {
	list := completionList{Items: []completionItem{}}
	kind, root, c, lines, ok := s.context(p.TextDocument.URI, p.Position)
	if !ok {
		return list
	}
	// The workspace's events, versions, destinations and properties, where the file names them.
	if names, keys := s.workspaceCompletions(kind, c, lines); len(names) > 0 {
		for _, n := range names {
			item := completionItem{Label: n, Kind: kindValue}
			if keys {
				item.Kind, item.InsertText = kindProperty, n+": "
			}
			list.Items = append(list.Items, item)
		}
		return list
	}
	if c.inValue {
		target := resolve(root, c.path)
		if c.key != "" {
			target = child(target, c.key)
		}
		for _, v := range values(target) {
			list.Items = append(list.Items, completionItem{Label: v, Kind: kindEnumMember, Detail: typeOf(target)})
		}
		return list
	}
	obj := resolve(root, c.path)
	props, _ := obj["properties"].(map[string]any)
	names := make([]string, 0, len(props))
	for name := range props {
		if !c.siblings[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		ps, _ := props[name].(map[string]any)
		item := completionItem{Label: name, Kind: kindProperty, Detail: typeOf(ps), InsertText: name + ": "}
		if d, _ := ps["description"].(string); d != "" {
			item.Documentation = &markupContent{Kind: "markdown", Value: d}
		}
		list.Items = append(list.Items, item)
	}
	return list
}

func (s *Server) hover(p textDocumentPositionParams) *hover {
	_, root, _, lines, ok := s.context(p.TextDocument.URI, p.Position)
	if !ok {
		return nil
	}
	text := strings.TrimRight(lines[p.Position.Line], "\r")
	_, _, contentIndent, rest := lineShape(text)
	key, hasKey := keyOf(rest)
	if !hasKey {
		return nil
	}
	// The key's own position: the path is what holds it.
	start := contentIndent
	c := cursorAt(lines, p.Position.Line, utf16Len(text[:start]))
	target := child(resolve(root, c.path), key)
	if target == nil {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**%s**", key)
	if t := typeOf(target); t != "" {
		fmt.Fprintf(&b, " · %s", t)
	}
	if d, _ := target["description"].(string); d != "" {
		b.WriteString("\n\n" + d)
	}
	if vs := values(target); len(vs) > 0 && len(vs) <= 20 {
		b.WriteString("\n\nOne of: `" + strings.Join(vs, "`, `") + "`")
	}
	keyEnd := start + strings.Index(rest, ":")
	return &hover{
		Contents: markupContent{Kind: "markdown", Value: b.String()},
		Range: &lspRange{
			Start: position{Line: p.Position.Line, Character: utf16Len(text[:start])},
			End:   position{Line: p.Position.Line, Character: utf16Len(text[:keyEnd])},
		},
	}
}

// values are the values a schema allows, when it names them: its enum, the enums of its
// anyOf branches, or true and false.
func values(s schema) []string {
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
	if len(out) == 0 && strings.Contains(typeOf(s), "boolean") {
		out = []string{"true", "false"}
	}
	return out
}

func typeOf(s schema) string {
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
