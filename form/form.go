// Package form describes an event spec, source, destination or event-spec.yaml as a form, and
// makes a form's changes to its text without touching the rest of it, comments included. The
// language server's forms are built on it, and so can others be, such as one on a web page.
package form

import (
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/dejanradmanovic/event-spec/internal/specschema"
	"github.com/dejanradmanovic/event-spec/spec"
)

// Describe is the settings a file of a kind, one of [spec.SchemaKinds], can have, with the
// values that text sets. It fails when text isn't a YAML mapping.
func Describe(kind, text string) ([]Field, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, fmt.Errorf("doesn't parse: %w", err)
	}
	var top *yaml.Node // nil for an empty document
	if len(doc.Content) == 1 {
		switch n := doc.Content[0]; {
		case n.Kind == yaml.MappingNode:
			top = n
		case n.Kind != yaml.ScalarNode || n.Tag != "!!null":
			return nil, fmt.Errorf("isn't a mapping")
		}
	}
	root := specschema.Root(kind, specschema.TopScalars(strings.Split(text, "\n")))
	return fields(kind, root, top, nil), nil
}

// Attach puts each finding on the field it is about, and returns those that aren't about one.
func Attach(fields []Field, findings []spec.Finding) []Finding {
	byPath, byLine := map[string]*Field{}, map[int]*Field{}
	var index func(fields []Field)
	index = func(fields []Field) {
		for i := range fields {
			fld := &fields[i]
			byPath[Dotted(fld.Path)] = fld
			if fld.Line > 0 {
				byLine[fld.Line] = fld
			}
			index(fld.Fields)
			index(fld.Items)
			index(fld.Entries)
		}
	}
	index(fields)
	rest := []Finding{}
	for _, finding := range findings {
		f := Finding{Severity: string(finding.Severity), Message: finding.Message, Line: finding.Line}
		target := byPath[finding.Field]
		if target == nil {
			target = byPath[strings.TrimSuffix(finding.Field, "."+lastSegment(finding.Field))]
		}
		if target == nil {
			target = byLine[finding.Line]
		}
		if target == nil {
			rest = append(rest, f)
			continue
		}
		target.Findings = append(target.Findings, f)
	}
	return rest
}

// Field is one setting.
type Field struct {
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
	Fields  []Field `json:"fields,omitempty"`
	Items   []Field `json:"items,omitempty"`
	Entries []Field `json:"entries,omitempty"`
	// Template describes a new list item or map entry.
	Template *Field `json:"template,omitempty"`
	// Keys are the keys a map's new entry is offered; it takes others too.
	Keys     []string  `json:"keys,omitempty"`
	Findings []Finding `json:"findings,omitempty"`

	// Line is where the setting is, 1-based; 0 when it isn't set.
	Line int `json:"-"`
}

// Finding is a finding validate reports.
type Finding struct {
	Severity string `json:"severity"`
	Message  string `json:"message"`
	// Line is 1-based.
	Line int `json:"line,omitempty"`
}

// secretKeys are the keys whose values are secrets: they must be "${VAR}" references.
var secretKeys = map[string]bool{
	"api_key": true, "secret": true, "client_secret": true, "refresh_token": true,
	"password": true, "token": true, "access_token": true,
}

func lastSegment(dottedPath string) string {
	if i := strings.LastIndex(dottedPath, "."); i >= 0 {
		return dottedPath[i+1:]
	}
	return dottedPath
}

// Dotted is a path as findings write it, such as properties.currency.type.
func Dotted(path []any) string {
	parts := make([]string, len(path))
	for i, p := range path {
		parts[i] = fmt.Sprint(p)
	}
	return strings.Join(parts, ".")
}

// fields are the settings of a mapping: the schema's properties in its order, then the keys
// the document has that the schema doesn't describe.
func fields(kind string, sch specschema.Schema, node *yaml.Node, path []any) []Field {
	out := []Field{}
	required := map[string]bool{}
	if req, ok := sch["required"].([]any); ok {
		for _, r := range req {
			required[fmt.Sprint(r)] = true
		}
	}
	props, _ := sch["properties"].(map[string]any)
	for _, key := range specschema.PropertyOrder(sch) {
		child, _ := props[key].(map[string]any)
		keyNode, valueNode := mappingEntry(node, key)
		out = append(out, describe(kind, key, child, keyNode, valueNode, appendPath(path, key), required[key]))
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
		fld := describe(kind, key, extra, node.Content[i], node.Content[i+1], appendPath(path, key), false)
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
func describe(kind, key string, sch specschema.Schema, keyNode, valueNode *yaml.Node, path []any, required bool) Field {
	fld := Field{Path: path, Key: key, Label: label(key), Required: required, Set: valueNode != nil}
	if sch != nil {
		fld.Description, _ = sch["description"].(string)
	}
	if keyNode != nil {
		fld.Line = keyNode.Line
	} else if valueNode != nil {
		fld.Line = valueNode.Line
	}
	fld.Type, fld.Enum, fld.AllowOther = formType(sch, valueNode)
	if fld.Type == "boolean" || fld.Type == "number" {
		fld.Reference = schemaTypes(sch)["string"]
	}
	fld.Secret = IsSecret(kind, path)
	fld.ReadOnly = IsIdentity(kind, path)

	switch fld.Type {
	case "object":
		fld.Fields = fields(kind, sch, mappingOrNil(valueNode), path)
	case "list":
		items, _ := sch["items"].(map[string]any)
		fld.Items = []Field{}
		if valueNode != nil && valueNode.Kind == yaml.SequenceNode {
			for i, item := range valueNode.Content {
				it := describe(kind, "", items, nil, item, appendPath(path, i), false)
				it.Label = strconv.Itoa(i + 1)
				fld.Items = append(fld.Items, it)
			}
		}
		t := describe(kind, "", items, nil, nil, nil, false)
		fld.Template = &t
	case "map":
		extra, _ := sch["additionalProperties"].(map[string]any)
		fld.Entries = []Field{}
		if m := mappingOrNil(valueNode); m != nil {
			for i := 0; i+1 < len(m.Content); i += 2 {
				k := m.Content[i].Value
				fld.Entries = append(fld.Entries, describe(kind, k, extra, m.Content[i], m.Content[i+1], appendPath(path, k), false))
			}
		}
		t := describe(kind, "", extra, nil, nil, nil, false)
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
func formType(sch specschema.Schema, node *yaml.Node) (typ string, enum []string, allowOther bool) {
	types := schemaTypes(sch)
	if anyOf, ok := sch["anyOf"].([]any); ok {
		for _, a := range anyOf {
			if m, ok := a.(map[string]any); ok && m["enum"] == nil {
				allowOther = true
			}
		}
	}
	vals := specschema.Values(sch)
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
func schemaTypes(sch specschema.Schema) map[string]bool {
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

// IsSecret reports whether a setting holds a secret, which a file only names: a provider's
// credentials in a destination's config, and a server registry's API key in event-spec.yaml.
func IsSecret(kind string, path []any) bool {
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

// IsIdentity reports whether a setting says which file this is: an event's namespace, name and
// version. An editor of files doesn't change them, since a new version is a new file.
func IsIdentity(kind string, path []any) bool {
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

func mappingOrNil(node *yaml.Node) *yaml.Node {
	if node != nil && node.Kind == yaml.MappingNode {
		return node
	}
	return nil
}
