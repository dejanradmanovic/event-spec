package spec_test

import (
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/spec"
)

func publishDef(version string, status spec.EventStatus, propType string) *spec.EventDef {
	return &spec.EventDef{
		Name: "item_viewed", Namespace: "shop", Version: version, Status: status,
		Type: spec.TypeTrack, EventName: "Item Viewed",
		Properties: map[string]spec.PropertyDef{"sku": {Type: spec.PropertyType(propType), Required: true}},
	}
}

func TestCheckPublish(t *testing.T) {
	v1 := publishDef("1-0-0", spec.StatusActive, "string")
	draft := publishDef("1-0-0", spec.StatusDraft, "string")

	tests := []struct {
		name             string
		existing, latest *spec.EventDef
		ev               *spec.EventDef
		wantErr          string // substring; empty means no error
	}{
		{name: "first version", ev: v1},
		{name: "unchanged republish", existing: v1, latest: v1, ev: publishDef("1-0-0", spec.StatusActive, "string")},
		{
			name: "wording edit in place", existing: v1, latest: v1,
			ev: func() *spec.EventDef {
				e := publishDef("1-0-0", spec.StatusActive, "string")
				e.Description = "new"
				return e
			}(),
			wantErr: "already published and can't be changed; publish the change as a new version (suggested: 1-0-1)",
		},
		{
			name: "status edit in place", existing: v1, latest: v1, ev: publishDef("1-0-0", spec.StatusDeprecated, "string"),
			wantErr: "(suggested: 1-1-0)",
		},
		{
			name: "draft edited in place", existing: draft, latest: draft, ev: publishDef("1-0-0", spec.StatusDraft, "integer"),
			wantErr: "(suggested: 2-0-0)",
		},
		{name: "correct major bump", latest: v1, ev: publishDef("2-0-0", spec.StatusActive, "integer")},
		{
			name: "bump too small", latest: v1, ev: publishDef("1-1-0", spec.StatusActive, "integer"),
			wantErr: "suggested version 2-0-0",
		},
		{
			name: "older than latest", latest: publishDef("2-0-0", spec.StatusActive, "string"), ev: publishDef("1-0-1", spec.StatusActive, "string"),
			wantErr: "a new version must be newer than the latest, 2-0-0 (suggested: 2-0-1)",
		},
		{
			name: "deleted needs a major version", latest: v1, ev: publishDef("1-1-0", spec.StatusDeleted, "string"),
			wantErr: "suggested version 2-0-0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := spec.CheckPublish(tt.existing, tt.latest, tt.ev)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}
