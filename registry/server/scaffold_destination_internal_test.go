package server

import (
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/dejanradmanovic/event-spec/spec"
)

// Every destination event-spec new destination writes is one the server can build a provider
// from, with its ${VAR} references standing in for the values.
func TestScaffoldedDestinationsPassTheServerCheck(t *testing.T) {
	for _, provider := range spec.DestinationProviders {
		content, err := spec.ScaffoldDestination("dest", provider)
		if err != nil {
			t.Fatalf("%s: %v", provider, err)
		}
		var dest spec.DestinationDef
		if err := yaml.Unmarshal(content, &dest); err != nil {
			t.Fatalf("%s: %v", provider, err)
		}
		if err := checkDestination(dest); err != nil {
			t.Errorf("%s: %v\n%s", provider, err, content)
		}
	}
}
