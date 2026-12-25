package spec

import "embed"

// The JSON Schemas for the files a workspace holds, published at https://event-spec.io/schemas/
// so that editors with a YAML language server can complete and check them. The language
// server, event-spec lsp, uses the same files for completion and hover.
//
//go:embed schemas/*.json
var schemaFiles embed.FS

// SchemaKinds lists the files a schema describes: event specs, sources, destinations and the
// workspace config, event-spec.yaml.
var SchemaKinds = []string{"event", "source", "destination", "workspace"}

// SchemaURL is where the JSON Schema for kind is published. An event spec names it in its
// $schema key.
func SchemaURL(kind string) string { return "https://event-spec.io/schemas/" + kind + "/v1" }

// JSONSchema returns the JSON Schema (draft-07) for kind, one of SchemaKinds, and whether
// there is one.
func JSONSchema(kind string) ([]byte, bool) {
	data, err := schemaFiles.ReadFile("schemas/" + kind + ".v1.json")
	if err != nil {
		return nil, false
	}
	return data, true
}
