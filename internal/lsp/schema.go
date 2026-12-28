package lsp

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dejanradmanovic/event-spec/internal/specschema"
	"github.com/dejanradmanovic/event-spec/spec"
)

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
	return specschema.Unquote(key), true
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

func (s *Server) context(uri string, pos position) (kind string, root specschema.Schema, c cursor, lines []string, ok bool) {
	path, text, found := s.document(uri)
	if !found {
		return "", nil, cursor{}, nil, false
	}
	lines = strings.Split(text, "\n")
	if pos.Line < 0 || pos.Line >= len(lines) {
		return "", nil, cursor{}, nil, false
	}
	top := specschema.TopScalars(lines)
	kind = s.kindOf(path, top)
	if kind == "" {
		return "", nil, cursor{}, nil, false
	}
	return kind, specschema.Root(kind, top), cursorAt(lines, pos.Line, pos.Character), lines, true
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
		target := specschema.Resolve(root, c.path)
		if c.key != "" {
			target = specschema.Child(target, c.key)
		}
		for _, v := range specschema.Values(target) {
			list.Items = append(list.Items, completionItem{Label: v, Kind: kindEnumMember, Detail: specschema.TypeOf(target)})
		}
		return list
	}
	obj := specschema.Resolve(root, c.path)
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
		item := completionItem{Label: name, Kind: kindProperty, Detail: specschema.TypeOf(ps), InsertText: name + ": "}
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
	target := specschema.Child(specschema.Resolve(root, c.path), key)
	if target == nil {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**%s**", key)
	if t := specschema.TypeOf(target); t != "" {
		fmt.Fprintf(&b, " · %s", t)
	}
	if d, _ := target["description"].(string); d != "" {
		b.WriteString("\n\n" + d)
	}
	if vs := specschema.Values(target); len(vs) > 0 && len(vs) <= 20 {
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
