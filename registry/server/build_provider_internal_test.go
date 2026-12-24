package server

import (
	"testing"

	"github.com/dejanradmanovic/event-spec/spec"
)

// A destination's api_key written as "${VAR}" is read from the server's
// environment, as the destination reference documents.
func TestBuildProvider_APIKeyReference(t *testing.T) {
	dest := &spec.DestinationDef{
		Name:     "amplitude",
		Provider: "amplitude",
		Config:   map[string]any{"api_key": "${EVENT_SPEC_TEST_AMPLITUDE_KEY}"},
	}

	if _, err := buildProvider(dest); err == nil {
		t.Fatal("want an error while the variable is unset")
	}

	t.Setenv("EVENT_SPEC_TEST_AMPLITUDE_KEY", "key-from-env")
	if _, err := buildProvider(dest); err != nil {
		t.Fatalf("buildProvider: %v", err)
	}
}
