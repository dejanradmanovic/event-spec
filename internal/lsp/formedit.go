package lsp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type formEditParams struct {
	URI     string       `json:"uri"`
	Changes []formChange `json:"changes"`
}

// formChange sets the value at Path; a null Value removes the key or list item.
type formChange struct {
	Path  []any `json:"path"`
	Value any   `json:"value"`
}

type textEdit struct {
	Range   lspRange `json:"range"`
	NewText string   `json:"newText"`
}

type workspaceEdit struct {
	Changes map[string][]textEdit `json:"changes"`
}

var varReference = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*\}$`)

// formEdit makes changes to a document's text, each one replacing only what it changes, and
// returns the edit that turns the document as it is into the result, for the client to
// apply. Changes apply in order, so a later one sees an earlier one's result.
func (s *Server) formEdit(p formEditParams) (any, error) {
	d, err := s.formDocument(p.URI)
	if err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	if pub, reason := s.isPublished(d); pub {
		return nil, &rpcError{Code: codeInvalidParams, Message: reason}
	}
	text := d.text
	for _, c := range p.Changes {
		path, err := normalizePath(c.Path)
		if err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
		}
		if readOnlyField(d.kind, path) {
			return nil, &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf("%s can't be changed in a form", dotted(path))}
		}
		if isSecret(d.kind, path) {
			if str, ok := c.Value.(string); c.Value != nil && (!ok || !varReference.MatchString(str)) {
				return nil, &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf(
					`%s is a secret: set it to a "${VAR}" reference, and the variable in the environment`, dotted(path))}
			}
		}
		if text, err = applyFormChange(text, path, c.Value); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf("%s: %v", dotted(path), err)}
		}
	}
	edits := []textEdit{}
	if text != d.text {
		edits = append(edits, minimalEdit(d.text, text))
	}
	return workspaceEdit{Changes: map[string][]textEdit{p.URI: edits}}, nil
}

// normalizePath turns JSON's numbers into list indexes.
func normalizePath(path []any) ([]any, error) {
	if len(path) == 0 {
		return nil, fmt.Errorf("a change needs a path")
	}
	out := make([]any, len(path))
	for i, seg := range path {
		switch v := seg.(type) {
		case string:
			out[i] = v
		case float64:
			if v < 0 || v != float64(int(v)) {
				return nil, fmt.Errorf("%v isn't a list index", v)
			}
			out[i] = int(v)
		case int:
			out[i] = v
		default:
			return nil, fmt.Errorf("%v isn't a key or a list index", seg)
		}
	}
	return out, nil
}

// minimalEdit is one edit that turns before into after: the span between their common prefix
// and suffix.
func minimalEdit(before, after string) textEdit {
	start := 0
	for start < len(before) && start < len(after) && before[start] == after[start] {
		start++
	}
	endB, endA := len(before), len(after)
	for endB > start && endA > start && before[endB-1] == after[endA-1] {
		endB--
		endA--
	}
	return textEdit{
		Range:   lspRange{Start: positionAt(before, start), End: positionAt(before, endB)},
		NewText: after[start:endA],
	}
}

func positionAt(text string, offset int) position {
	line := strings.Count(text[:offset], "\n")
	lineStart := strings.LastIndex(text[:offset], "\n") + 1
	return position{Line: line, Character: utf16Len(text[lineStart:offset])}
}

// applyFormChange sets, or with a nil value removes, the value at path in text. A file with
// CRLF line breaks keeps them.
func applyFormChange(text string, path []any, value any) (string, error) {
	if strings.Contains(text, "\r\n") {
		out, err := applyFormChangeLF(strings.ReplaceAll(text, "\r\n", "\n"), path, value)
		return strings.ReplaceAll(out, "\n", "\r\n"), err
	}
	return applyFormChangeLF(text, path, value)
}

func applyFormChangeLF(text string, path []any, value any) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return "", err
	}
	lines := strings.SplitAfter(text, "\n")
	var root *yaml.Node
	if len(doc.Content) == 1 && doc.Content[0].Kind == yaml.MappingNode {
		root = doc.Content[0]
	}
	if root == nil {
		if value == nil {
			return text, nil
		}
		// An empty document: write the setting at the top.
		return strings.TrimRight(text, "\n") + prefixNewline(text) + block(path, value, 0), nil
	}

	// The deepest node on the path that exists, and the rest of the path below it.
	parent, keyNode, valueNode := root, (*yaml.Node)(nil), (*yaml.Node)(nil)
	depth := 0
	for depth < len(path) {
		var k, v *yaml.Node
		switch seg := path[depth].(type) {
		case string:
			k, v = mappingEntry(parent, seg)
		case int:
			if parent.Kind == yaml.SequenceNode && seg < len(parent.Content) {
				v = parent.Content[seg]
			}
		}
		if v == nil {
			break
		}
		keyNode, valueNode = k, v
		depth++
		if depth < len(path) {
			if v.Kind != yaml.MappingNode && v.Kind != yaml.SequenceNode {
				break
			}
			parent = v
		}
	}

	switch {
	case depth == len(path) && value == nil:
		return removeEntry(lines, parent, keyNode, valueNode), nil
	case depth == len(path):
		return replaceValue(lines, keyNode, valueNode, value)
	case value == nil:
		return text, nil // nothing to remove
	}

	// path[depth:] doesn't exist yet. Add it to parent, when parent is the block mapping or
	// list that should hold it.
	rest := path[depth:]
	holder := parent
	if depth > 0 && valueNode != nil && depth < len(path) && valueNode != parent {
		holder = valueNode // a scalar, null or flow value in the way
	}
	if holder.Kind == yaml.MappingNode && holder.Style&yaml.FlowStyle == 0 && len(holder.Content) > 0 {
		if _, isKey := rest[0].(string); isKey {
			return insertIntoMapping(lines, holder, rest, value), nil
		}
	}
	if holder.Kind == yaml.SequenceNode && holder.Style&yaml.FlowStyle == 0 && len(holder.Content) > 0 {
		if idx, ok := rest[0].(int); ok && idx == len(holder.Content) {
			return insertIntoSequence(lines, holder, rest[1:], value), nil
		}
		return "", fmt.Errorf("list index %v is past the end", rest[0])
	}
	// The holder is empty, null, a scalar or in flow style: write its whole value again.
	var current any
	if holder != root || depth > 0 {
		_ = holder.Decode(&current)
	}
	merged, err := setIn(current, rest, value)
	if err != nil {
		return "", err
	}
	if depth == 0 {
		return strings.TrimRight(text, "\n") + "\n" + block(rest, value, 0), nil
	}
	return replaceValue(lines, keyNodeFor(root, path[:depth]), holder, merged)
}

func prefixNewline(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return "\n"
}

// keyNodeFor is the key node of the mapping entry at path, or nil for a list item.
func keyNodeFor(root *yaml.Node, path []any) *yaml.Node {
	n := root
	var key *yaml.Node
	for _, seg := range path {
		switch s := seg.(type) {
		case string:
			key, n = mappingEntry(n, s)
		case int:
			key = nil
			if n != nil && n.Kind == yaml.SequenceNode && s < len(n.Content) {
				n = n.Content[s]
			} else {
				n = nil
			}
		}
		if n == nil {
			return nil
		}
	}
	return key
}

// setIn is v with value set at path, making the maps and lists on the way.
func setIn(v any, path []any, value any) (any, error) {
	if len(path) == 0 {
		return value, nil
	}
	switch seg := path[0].(type) {
	case string:
		m, _ := v.(map[string]any)
		if m == nil {
			m = map[string]any{}
		}
		child, err := setIn(m[seg], path[1:], value)
		if err != nil {
			return nil, err
		}
		m[seg] = child
		return m, nil
	case int:
		l, _ := v.([]any)
		if seg > len(l) {
			return nil, fmt.Errorf("list index %d is past the end", seg)
		}
		if seg == len(l) {
			l = append(l, nil)
		}
		child, err := setIn(l[seg], path[1:], value)
		if err != nil {
			return nil, err
		}
		l[seg] = child
		return l, nil
	}
	return nil, fmt.Errorf("bad path segment %v", path[0])
}

// replaceValue writes value in place of valueNode. A scalar replaced by a scalar keeps its
// quoting style and the rest of its line, comments included.
func replaceValue(lines []string, keyNode, valueNode *yaml.Node, value any) (string, error) {
	start := offsetOfNode(lines, valueNode)
	if keyNode != nil && isScalar(value) && valueNode.Kind == yaml.ScalarNode && valueNode.Tag == "!!null" && valueNode.Value == "" {
		// key: with nothing after it.
		text := strings.Join(lines, "")
		pos := lineEndBeforeComment(lines, keyNode.Line-1)
		return text[:pos] + " " + scalarText(value, 0) + text[pos:], nil
	}
	if isScalar(value) && valueNode.Kind == yaml.ScalarNode && valueNode.Style&(yaml.LiteralStyle|yaml.FoldedStyle) == 0 {
		end := scalarEnd(lines, valueNode, start)
		text := strings.Join(lines, "")
		return text[:start] + scalarText(value, valueNode.Style) + text[end:], nil
	}
	// A flow collection stays one: [a, b] is written again as one. An empty one, {} or [],
	// that gets content becomes a block, as a form adds an entry and then fills it in.
	if valueNode.Style&yaml.FlowStyle != 0 && len(valueNode.Content) > 0 && !isScalar(value) {
		text := strings.Join(lines, "")
		return text[:start] + flowText(value) + text[flowEnd(text, start):], nil
	}
	// A container, or a scalar becoming one: rewrite the value's lines.
	text := strings.Join(lines, "")
	if keyNode != nil {
		from := keyNode.Line - 1
		indent := keyNode.Column - 1
		to := blockEnd(lines, from, indent, false)
		// What is before the key on its line: its indent, or "- " for a list item's first key.
		lead := lines[from][:byteOffsetOfColumn(lines[from], keyNode.Column)]
		keyText := text[offsetOfNode(lines, keyNode):lineEndOfKey(lines, keyNode)]
		return text[:lineStart(lines, from)] + lead + keyText + valueText(value, indent) + "\n" + text[lineStart(lines, to):], nil
	}
	// A list item: "- value".
	from := valueNode.Line - 1
	dash := dashColumn(lines, valueNode)
	to := blockEnd(lines, from, dash, true)
	return text[:lineStart(lines, from)] + lines[from][:dash] + "-" + itemText(value, dash) + "\n" + text[lineStart(lines, to):], nil
}

// removeEntry removes the key (and its value) or the list item at the end of a path.
func removeEntry(lines []string, parent, keyNode, valueNode *yaml.Node) string {
	text := strings.Join(lines, "")
	if parent.Style&yaml.FlowStyle != 0 {
		// A flow collection: write it again without the entry.
		var v any
		_ = parent.Decode(&v)
		switch c := v.(type) {
		case map[string]any:
			delete(c, keyNode.Value)
		case []any:
			for i, item := range parent.Content {
				if item == valueNode {
					c = append(c[:i], c[i+1:]...)
					break
				}
			}
			v = c
		}
		start := offsetOfNode(lines, parent)
		end := flowEnd(text, start)
		return text[:start] + flowText(v) + text[end:]
	}
	first := valueNode
	var indent int
	isItem := keyNode == nil
	if keyNode != nil {
		first = keyNode
		indent = keyNode.Column - 1
		lead := lines[keyNode.Line-1][:byteOffsetOfColumn(lines[keyNode.Line-1], keyNode.Column)]
		if strings.Contains(lead, "-") {
			// The first key of a list item, after its "- ": write the item again without it.
			var v map[string]any
			_ = parent.Decode(&v)
			delete(v, keyNode.Value)
			out, _ := replaceValue(lines, nil, parent, v)
			return out
		}
	} else {
		indent = dashColumn(lines, valueNode)
	}
	from := first.Line - 1
	to := blockEnd(lines, from, indent, isItem)
	return text[:lineStart(lines, from)] + text[lineStart(lines, to):]
}

// insertIntoMapping adds rest, which starts with a key the block mapping m doesn't have, after
// m's last entry.
func insertIntoMapping(lines []string, m *yaml.Node, rest []any, value any) string {
	text := strings.Join(lines, "")
	firstKey := m.Content[0]
	indent := firstKey.Column - 1
	// $schema goes first, where editors and the scaffolding put it.
	if key, _ := rest[0].(string); key == "$schema" && indent == 0 {
		at := lineStart(lines, firstKey.Line-1)
		return text[:at] + block(rest, value, indent) + text[at:]
	}
	lastKey := m.Content[len(m.Content)-2]
	to := blockEnd(lines, lastKey.Line-1, lastKey.Column-1, false)
	at := lineStart(lines, to)
	prefix := ""
	if at > 0 && text[at-1] != '\n' {
		prefix = "\n"
	}
	return text[:at] + prefix + block(rest, value, indent) + text[at:]
}

// insertIntoSequence appends an item, value at rest within it, to the block list l.
func insertIntoSequence(lines []string, l *yaml.Node, rest []any, value any) string {
	text := strings.Join(lines, "")
	last := l.Content[len(l.Content)-1]
	dash := dashColumn(lines, last)
	to := blockEnd(lines, last.Line-1, dash, true)
	at := lineStart(lines, to)
	item, _ := setIn(nil, rest, value)
	prefix := ""
	if at > 0 && text[at-1] != '\n' {
		prefix = "\n"
	}
	return text[:at] + prefix + strings.Repeat(" ", dash) + "-" + itemText(item, dash) + "\n" + text[at:]
}

// block is the YAML for value at path, nested under the path's keys, at indent.
func block(path []any, value any, indent int) string {
	key, _ := path[0].(string)
	if len(path) > 1 {
		if _, nextIsIndex := path[1].(int); nextIsIndex {
			v, _ := setIn(nil, path[1:], value)
			return strings.Repeat(" ", indent) + yamlKey(key) + ":" + valueText(v, indent) + "\n"
		}
		return strings.Repeat(" ", indent) + yamlKey(key) + ":\n" + block(path[1:], value, indent+2)
	}
	return strings.Repeat(" ", indent) + yamlKey(key) + ":" + valueText(value, indent) + "\n"
}

// valueText is what follows "key:" or "-" for value: " scalar", or a newline and the
// container's lines indented under indent. It has no final newline.
func valueText(value any, indent int) string {
	if isScalar(value) {
		return " " + scalarText(value, 0)
	}
	if isEmpty(value) {
		return " " + flowText(value)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	_ = enc.Encode(value)
	_ = enc.Close()
	pad := strings.Repeat(" ", indent+2)
	out := strings.TrimRight(buf.String(), "\n")
	return "\n" + pad + strings.ReplaceAll(out, "\n", "\n"+pad)
}

// dashColumn is the byte offset, in its line, of the "-" before a list item.
func dashColumn(lines []string, item *yaml.Node) int {
	line := lines[item.Line-1]
	col := byteOffsetOfColumn(line, item.Column)
	if dash := strings.LastIndex(line[:col], "-"); dash >= 0 {
		return dash
	}
	return col
}

// itemText is what follows a list item's "-" at column dash: a mapping or list starts on the
// dash's line, as "- name: x".
func itemText(value any, dash int) string {
	if isScalar(value) || isEmpty(value) {
		return valueText(value, dash)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	_ = enc.Encode(value)
	_ = enc.Close()
	out := strings.TrimRight(buf.String(), "\n")
	if _, isList := value.([]any); isList {
		// A list in a list: "- - a" reads badly; write it under the dash.
		return valueText(value, dash)
	}
	return " " + strings.ReplaceAll(out, "\n", "\n"+strings.Repeat(" ", dash+2))
}

func isScalar(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return false
	}
	return true
}

func isEmpty(v any) bool {
	switch c := v.(type) {
	case map[string]any:
		return len(c) == 0
	case []any:
		return len(c) == 0
	}
	return false
}

// scalarText is value as YAML, in style when it was quoted that way and value is a string.
func scalarText(value any, style yaml.Style) string {
	if str, ok := value.(string); ok {
		switch {
		case style&yaml.DoubleQuotedStyle != 0:
			b, _ := json.Marshal(str)
			return string(b)
		case style&yaml.SingleQuotedStyle != 0:
			return "'" + strings.ReplaceAll(str, "'", "''") + "'"
		}
	}
	if f, ok := value.(float64); ok && f == float64(int64(f)) {
		value = int64(f)
	}
	return flowText(value)
}

// flowText is value as one line of YAML.
func flowText(value any) string {
	var buf bytes.Buffer
	n := &yaml.Node{}
	_ = n.Encode(value)
	setFlow(n)
	enc := yaml.NewEncoder(&buf)
	_ = enc.Encode(n)
	_ = enc.Close()
	return strings.TrimSuffix(buf.String(), "\n")
}

func setFlow(n *yaml.Node) {
	if n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode {
		n.Style |= yaml.FlowStyle
	}
	for _, c := range n.Content {
		setFlow(c)
	}
}

func yamlKey(key string) string {
	t := scalarText(key, 0)
	if t != key {
		return t
	}
	return key
}

// offsetOfNode is the byte offset where node starts.
func offsetOfNode(lines []string, node *yaml.Node) int {
	return lineStart(lines, node.Line-1) + byteOffsetOfColumn(lines[node.Line-1], node.Column)
}

// byteOffsetOfColumn: yaml.v3 counts columns in runes, 1-based.
func byteOffsetOfColumn(line string, column int) int {
	n := 0
	for i := range line {
		if n == column-1 {
			return i
		}
		n++
	}
	return len(line)
}

func lineStart(lines []string, line int) int {
	off := 0
	for i := 0; i < line && i < len(lines); i++ {
		off += len(lines[i])
	}
	return off
}

// lineEndOfKey is the offset just past a key and its colon.
func lineEndOfKey(lines []string, keyNode *yaml.Node) int {
	start := offsetOfNode(lines, keyNode)
	line := lines[keyNode.Line-1]
	rel := start - lineStart(lines, keyNode.Line-1)
	rest := line[rel:]
	inQuote := byte(0)
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		switch {
		case inQuote != 0:
			if c == inQuote {
				inQuote = 0
			}
		case c == '"' || c == '\'':
			inQuote = c
		case c == ':':
			return start + i + 1
		}
	}
	return start + len(strings.TrimRight(rest, "\r\n"))
}

// lineEndBeforeComment is the offset at the end of a line's content, before a comment and the
// line break.
func lineEndBeforeComment(lines []string, line int) int {
	l := strings.TrimRight(lines[line], "\r\n")
	if i := strings.Index(l, " #"); i >= 0 {
		l = l[:i]
	}
	return lineStart(lines, line) + len(strings.TrimRight(l, " \t"))
}

// scalarEnd is the offset just past a one-line plain or quoted scalar that starts at start.
func scalarEnd(lines []string, node *yaml.Node, start int) int {
	line := lines[node.Line-1]
	rel := start - lineStart(lines, node.Line-1)
	rest := strings.TrimRight(line[rel:], "\r\n")
	switch {
	case node.Style&yaml.DoubleQuotedStyle != 0:
		for i := 1; i < len(rest); i++ {
			if rest[i] == '\\' {
				i++
				continue
			}
			if rest[i] == '"' {
				return start + i + 1
			}
		}
	case node.Style&yaml.SingleQuotedStyle != 0:
		for i := 1; i < len(rest); i++ {
			if rest[i] == '\'' {
				if i+1 < len(rest) && rest[i+1] == '\'' {
					i++
					continue
				}
				return start + i + 1
			}
		}
	default:
		end := len(rest)
		if i := strings.Index(rest, " #"); i >= 0 {
			end = i
		}
		// Inside a flow collection the scalar ends at , ] or }.
		if i := strings.IndexAny(rest[:end], ",]}"); i >= 0 && strings.ContainsAny(line[:rel], "[{") {
			end = i
		}
		return start + len(strings.TrimRight(rest[:end], " \t"))
	}
	return start + len(rest)
}

// blockEnd is the line after the block that starts at line from, at indent: the lines below
// it that are blank, comments, or indented deeper (or, for a list item or a key's list, a
// sibling's dash at the same indent is the end).
func blockEnd(lines []string, from, indent int, isItem bool) int {
	last := from
	for i := from + 1; i < len(lines); i++ {
		l := strings.TrimRight(lines[i], "\r\n")
		trimmed := strings.TrimLeft(l, " ")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		ind := len(l) - len(trimmed)
		if ind > indent || (!isItem && ind == indent && strings.HasPrefix(trimmed, "- ") || !isItem && ind == indent && trimmed == "-") {
			last = i
			continue
		}
		break
	}
	return last + 1
}

// flowEnd is the offset just past the flow collection that starts at start.
func flowEnd(text string, start int) int {
	depth := 0
	inQuote := byte(0)
	for i := start; i < len(text); i++ {
		c := text[i]
		switch {
		case inQuote != 0:
			if c == '\\' && inQuote == '"' {
				i++
			} else if c == inQuote {
				inQuote = 0
			}
		case c == '"' || c == '\'':
			inQuote = c
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(text)
}
