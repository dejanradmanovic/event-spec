package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// The form methods, for editors that edit workspace files in a form.
const (
	// MethodForm is a request, with params {"uri"}, for the Form of an event spec, source,
	// destination or event-spec.yaml.
	MethodForm = "event-spec/form"
	// MethodFormEdit is a request, with params {"uri", "changes"}, for the WorkspaceEdit that
	// makes the changes to the document. The client applies it.
	MethodFormEdit = "event-spec/formEdit"
)

// Form describes a document as a tree of fields, from its JSON Schema and its current text.
type Form struct {
	URI  string `json:"uri"`
	Kind string `json:"kind"`
	// ReadOnly is set for a published event spec version: its changes go in a new version.
	ReadOnly       bool   `json:"readOnly"`
	ReadOnlyReason string `json:"readOnlyReason,omitempty"`
	// Actions are commands the form offers, such as making the next version.
	Actions []FormAction `json:"actions"`
	Fields  []FormField  `json:"fields"`
	// Findings are the document's findings that aren't about one field.
	Findings []FormFinding `json:"findings"`
}

// FormAction is a command the client can run from the form, with workspace/executeCommand.
type FormAction struct {
	Title     string `json:"title"`
	Command   string `json:"command"`
	Arguments []any  `json:"arguments"`
}

// FormField is one setting.
type FormField struct {
	// Path is the setting's place in the document: keys, and list indexes as numbers.
	Path  []any  `json:"path"`
	Key   string `json:"key"`
	Label string `json:"label"`
	// Type is text, enum, boolean, number, list, map or object.
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required"`
	// Enum is the values an enum allows; AllowOther, that it takes other values too.
	Enum       []string `json:"enum,omitempty"`
	AllowOther bool     `json:"allowOther,omitempty"`
	// Value is a scalar's current value, or a setting without a schema's whole value; null
	// when Set is false.
	Value any  `json:"value"`
	Set   bool `json:"set"`
	// Secret: the value must be a "${VAR}" reference, read from the environment.
	Secret bool `json:"secret,omitempty"`
	// Reference: a boolean or number that also takes a "${VAR}" reference.
	Reference bool `json:"reference,omitempty"`
	ReadOnly  bool `json:"readOnly,omitempty"`
	// Unknown: the schema doesn't describe this key.
	Unknown bool `json:"unknown,omitempty"`
	// Fields are an object's settings, Items a list's, and Entries a map's.
	Fields  []FormField `json:"fields,omitempty"`
	Items   []FormField `json:"items,omitempty"`
	Entries []FormField `json:"entries,omitempty"`
	// Template describes a new list item or map entry.
	Template *FormField `json:"template,omitempty"`
	// Keys are the keys a map's new entry is offered; it takes others too.
	Keys     []string      `json:"keys,omitempty"`
	Findings []FormFinding `json:"findings,omitempty"`

	line int
}

// FormFinding is a finding validate reports.
type FormFinding struct {
	Severity string `json:"severity"`
	Message  string `json:"message"`
	// Line is 1-based.
	Line int `json:"line,omitempty"`
}

type formParams struct {
	URI string `json:"uri"`
}

// secretKeys are the keys whose values are secrets: they must be "${VAR}" references.
var secretKeys = map[string]bool{
	"api_key": true, "secret": true, "client_secret": true, "refresh_token": true,
	"password": true, "token": true, "access_token": true,
}

// formDocument is a document the form methods work on.
type formDocument struct {
	path, text string
	kind       string
	root       schema
	node       *yaml.Node // the top-level mapping; nil for an empty document
}

func (s *Server) formDocument(uri string) (*formDocument, error) {
	path, ok := uriToPath(uri)
	if !ok {
		return nil, fmt.Errorf("not a file URI: %s", uri)
	}
	_, text, open := s.document(uri)
	if !open {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		text = string(data)
	}
	lines := strings.Split(text, "\n")
	top := topScalars(lines)
	kind := s.kindOf(path, top)
	if kind == "" {
		return nil, fmt.Errorf("%s isn't an event spec, source, destination or event-spec.yaml", filepath.Base(path))
	}
	d := &formDocument{path: path, text: text, kind: kind, root: s.rootSchema(kind, top)}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, fmt.Errorf("%s doesn't parse: %w", filepath.Base(path), err)
	}
	if len(doc.Content) == 1 {
		switch n := doc.Content[0]; n.Kind {
		case yaml.MappingNode:
			d.node = n
		case yaml.ScalarNode:
			if n.Tag != "!!null" {
				return nil, fmt.Errorf("%s isn't a mapping", filepath.Base(path))
			}
		default:
			return nil, fmt.Errorf("%s isn't a mapping", filepath.Base(path))
		}
	}
	return d, nil
}

// published reports whether d is a published event spec version, which a form doesn't edit.
func (s *Server) isPublished(d *formDocument) (published bool, reason string) {
	if d.kind != "event" || s.cfg.Published == nil {
		return false, ""
	}
	ok, err := s.cfg.Published(d.path, []byte(d.text))
	if err != nil || !ok {
		return false, ""
	}
	version := ""
	if d.node != nil {
		if v := mappingValue(d.node, "version"); v != nil {
			version = v.Value
		}
	}
	return true, fmt.Sprintf("%s is published: a change to it goes in a new version", cmpOr(version, "This version"))
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *Server) form(p formParams) (any, error) {
	d, err := s.formDocument(p.URI)
	if err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	f := Form{URI: p.URI, Kind: d.kind, Actions: []FormAction{}, Findings: []FormFinding{}}
	f.Fields = s.fields(d, d.root, d.node, nil)
	addChoices(d.kind, f.Fields, s.index())
	if d.kind == "event" && s.cfg.Scaffold != nil {
		f.Actions = append(f.Actions, FormAction{
			Title: "New version", Command: CommandNewVersion,
			Arguments: []any{map[string]any{"file": pathToURI(d.path)}},
		})
	}
	if pub, reason := s.isPublished(d); pub {
		f.ReadOnly, f.ReadOnlyReason = true, reason
	}

	// The findings validate reports on this file, on the field each is about.
	report := s.report()
	byPath, byLine := map[string]*FormField{}, map[int]*FormField{}
	var index func(fields []FormField)
	index = func(fields []FormField) {
		for i := range fields {
			fld := &fields[i]
			byPath[dotted(fld.Path)] = fld
			if fld.line > 0 {
				byLine[fld.line] = fld
			}
			index(fld.Fields)
			index(fld.Items)
			index(fld.Entries)
		}
	}
	index(f.Fields)
	for _, finding := range report.Findings {
		if finding.Path == "" || cleanPath(filepath.FromSlash(finding.Path)) != cleanPath(d.path) {
			continue
		}
		ff := FormFinding{Severity: string(finding.Severity), Message: finding.Message, Line: finding.Line}
		target := byPath[finding.Field]
		if target == nil {
			target = byPath[strings.TrimSuffix(finding.Field, "."+lastSegment(finding.Field))]
		}
		if target == nil {
			target = byLine[finding.Line]
		}
		if target == nil {
			f.Findings = append(f.Findings, ff)
			continue
		}
		target.Findings = append(target.Findings, ff)
	}
	return f, nil
}

func lastSegment(dottedPath string) string {
	if i := strings.LastIndex(dottedPath, "."); i >= 0 {
		return dottedPath[i+1:]
	}
	return dottedPath
}

func dotted(path []any) string {
	parts := make([]string, len(path))
	for i, p := range path {
		parts[i] = fmt.Sprint(p)
	}
	return strings.Join(parts, ".")
}

// fields are the settings of a mapping: the schema's properties in its order, then the keys
// the document has that the schema doesn't describe.
func (s *Server) fields(d *formDocument, sch schema, node *yaml.Node, path []any) []FormField {
	out := []FormField{}
	required := map[string]bool{}
	if req, ok := sch["required"].([]any); ok {
		for _, r := range req {
			required[fmt.Sprint(r)] = true
		}
	}
	props, _ := sch["properties"].(map[string]any)
	for _, key := range propertyOrder(sch) {
		child, _ := props[key].(map[string]any)
		keyNode, valueNode := mappingEntry(node, key)
		out = append(out, s.describe(d, key, child, keyNode, valueNode, appendPath(path, key), required[key]))
	}
	if node == nil {
		return out
	}
	extra, _ := sch["additionalProperties"].(map[string]any)
	if extra != nil && len(props) == 0 {
		return out // a map: its entries are described by its field
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i].Value
		if _, described := props[key]; described {
			continue
		}
		fld := s.describe(d, key, extra, node.Content[i], node.Content[i+1], appendPath(path, key), false)
		fld.Unknown = extra == nil
		out = append(out, fld)
	}
	return out
}

func appendPath(path []any, seg any) []any {
	return append(append([]any{}, path...), seg)
}

// describe is the field for key, described by sch, whose key and value are keyNode and
// valueNode in the document, or nil when it isn't set.
func (s *Server) describe(d *formDocument, key string, sch schema, keyNode, valueNode *yaml.Node, path []any, required bool) FormField {
	fld := FormField{Path: path, Key: key, Label: label(key), Required: required, Set: valueNode != nil}
	if sch != nil {
		fld.Description, _ = sch["description"].(string)
	}
	if keyNode != nil {
		fld.line = keyNode.Line
	} else if valueNode != nil {
		fld.line = valueNode.Line
	}
	fld.Type, fld.Enum, fld.AllowOther = formType(sch, valueNode)
	if fld.Type == "boolean" || fld.Type == "number" {
		fld.Reference = schemaTypes(sch)["string"]
	}
	fld.Secret = isSecret(d.kind, path)
	fld.ReadOnly = readOnlyField(d.kind, path)

	switch fld.Type {
	case "object":
		fld.Fields = s.fields(d, sch, mappingOrNil(valueNode), path)
	case "list":
		items, _ := sch["items"].(map[string]any)
		fld.Items = []FormField{}
		if valueNode != nil && valueNode.Kind == yaml.SequenceNode {
			for i, item := range valueNode.Content {
				it := s.describe(d, "", items, nil, item, appendPath(path, i), false)
				it.Label = strconv.Itoa(i + 1)
				fld.Items = append(fld.Items, it)
			}
		}
		t := s.describe(d, "", items, nil, nil, nil, false)
		fld.Template = &t
	case "map":
		extra, _ := sch["additionalProperties"].(map[string]any)
		fld.Entries = []FormField{}
		if m := mappingOrNil(valueNode); m != nil {
			for i := 0; i+1 < len(m.Content); i += 2 {
				k := m.Content[i].Value
				fld.Entries = append(fld.Entries, s.describe(d, k, extra, m.Content[i], m.Content[i+1], appendPath(path, k), false))
			}
		}
		t := s.describe(d, "", extra, nil, nil, nil, false)
		fld.Template = &t
	default:
		if valueNode != nil {
			var v any
			if valueNode.Decode(&v) == nil {
				fld.Value = v
			}
		}
	}
	if sch == nil && valueNode != nil && (fld.Type == "map" || fld.Type == "list") {
		var v any
		if valueNode.Decode(&v) == nil {
			fld.Value = v
		}
	}
	return fld
}

// formType is the control a schema's setting takes, the values an enum allows, and whether
// it allows others. Without a schema, the document's value decides.
func formType(sch schema, node *yaml.Node) (typ string, enum []string, allowOther bool) {
	types := schemaTypes(sch)
	if anyOf, ok := sch["anyOf"].([]any); ok {
		for _, a := range anyOf {
			if m, ok := a.(map[string]any); ok && m["enum"] == nil {
				allowOther = true
			}
		}
	}
	vals := values(sch)
	switch {
	case types["boolean"] && (len(types) == 1 || len(types) == 2 && types["string"]):
		return "boolean", nil, false
	case len(vals) > 0 && !types["boolean"]:
		return "enum", vals, allowOther
	case types["integer"] || types["number"]:
		return "number", nil, false
	case types["array"]:
		return "list", nil, false
	case types["object"]:
		if _, ok := sch["properties"].(map[string]any); ok {
			return "object", nil, false
		}
		return "map", nil, false
	case types["string"]:
		return "text", nil, false
	}
	if node != nil {
		switch node.Kind {
		case yaml.MappingNode:
			return "map", nil, false
		case yaml.SequenceNode:
			return "list", nil, false
		case yaml.DocumentNode, yaml.ScalarNode, yaml.AliasNode:
		}
	}
	return "text", nil, false
}

// schemaTypes is the set of types a schema allows.
func schemaTypes(sch schema) map[string]bool {
	types := map[string]bool{}
	switch t := sch["type"].(type) {
	case string:
		types[t] = true
	case []any:
		for _, v := range t {
			types[fmt.Sprint(v)] = true
		}
	}
	return types
}

// isSecret: a provider's credentials in a destination's config, and a server registry's API
// key in event-spec.yaml.
func isSecret(kind string, path []any) bool {
	if len(path) < 2 {
		return false
	}
	key, _ := path[len(path)-1].(string)
	if !secretKeys[key] {
		return false
	}
	switch kind {
	case "destination":
		return path[0] == "config"
	case "workspace":
		return path[0] == "registry"
	}
	return false
}

// readOnlyField: what a form doesn't change. $schema names the file's kind; an event's
// namespace, name and version are where its file is, and a new version is a new file.
func readOnlyField(kind string, path []any) bool {
	if len(path) != 1 {
		return false
	}
	// $schema can change, to move a file to another version of its schema; the form offers
	// the versions the schema lists.
	switch path[0] {
	case "namespace", "name", "version":
		return kind == "event"
	}
	return false
}

// acronyms are the words a label writes in capitals.
var acronyms = map[string]string{
	"api": "API", "id": "ID", "url": "URL", "http": "HTTP", "https": "HTTPS", "eu": "EU",
	"ip": "IP", "json": "JSON", "oauth": "OAuth", "ua": "UA", "sdk": "SDK", "ttl": "TTL",
}

// label turns a key such as api_key into "API key".
func label(key string) string {
	words := strings.FieldsFunc(strings.TrimPrefix(key, "$"), func(r rune) bool { return r == '_' || r == '-' })
	if len(words) == 0 {
		return key
	}
	for i, w := range words {
		if a, ok := acronyms[strings.ToLower(w)]; ok {
			words[i] = a
		} else if i == 0 {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

func mappingEntry(node *yaml.Node, key string) (keyNode, valueNode *yaml.Node) {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i], node.Content[i+1]
		}
	}
	return nil, nil
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	_, v := mappingEntry(node, key)
	return v
}

func mappingOrNil(node *yaml.Node) *yaml.Node {
	if node != nil && node.Kind == yaml.MappingNode {
		return node
	}
	return nil
}
