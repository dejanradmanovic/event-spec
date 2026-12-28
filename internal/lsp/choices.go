package lsp

import "github.com/dejanradmanovic/event-spec/internal/specschema"

// MethodChoices is a request, with no params, for the values the scaffolding commands take,
// so a client can offer them in a picker.
const MethodChoices = "event-spec/choices"

// Choices are the values the scaffolding commands' arguments take, from the JSON Schemas.
type Choices struct {
	// RegistryModes are event-spec.init's registry values.
	RegistryModes []string `json:"registryModes"`
	// Languages are event-spec.new.source's language values.
	Languages []string `json:"languages"`
	// Providers are event-spec.new.destination's provider values: the built-in providers.
	Providers []string `json:"providers"`
	// EventTypes and Statuses are event-spec.new.event's type and status values.
	EventTypes []string `json:"eventTypes"`
	Statuses   []string `json:"statuses"`
	// Bumps are event-spec.new.version's bump values.
	Bumps []string `json:"bumps"`
}

func (s *Server) choices() Choices {
	at := func(kind string, path ...string) []string {
		sch := specschema.All()[kind]
		for _, seg := range path {
			sch = specschema.Child(sch, seg)
		}
		out := specschema.Values(sch)
		if out == nil {
			out = []string{}
		}
		return out
	}
	providers := []string{}
	for _, p := range at("destination", "provider") {
		if p != "custom" { // a custom provider is set up in code, not scaffolded
			providers = append(providers, p)
		}
	}
	return Choices{
		RegistryModes: at("workspace", "registry", "mode"),
		Languages:     at("source", "language"),
		Providers:     providers,
		EventTypes:    at("event", "type"),
		Statuses:      at("event", "status"),
		Bumps:         []string{"major", "minor", "patch"},
	}
}
