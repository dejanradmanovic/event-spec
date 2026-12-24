package registry

import (
	"context"
	"errors"
	"fmt"

	"github.com/dejanradmanovic/event-spec/spec"
)

// EventReader is the part of a registry or store that CheckPublish reads.
type EventReader interface {
	ListEvents(ctx context.Context, filter ListFilter) ([]spec.EventDef, error)
	GetEvent(ctx context.Context, namespace, name, version string) (*spec.EventDef, error)
}

// PublishCheck is the result of CheckPublish.
type PublishCheck struct {
	// Existing is the registry's copy of the version being published, nil when it has none.
	Existing *spec.EventDef
	// Latest is the registry's highest version of the event, nil when it has none.
	Latest *spec.EventDef
	// Changes are the changes from Existing, or from Latest for a new version.
	Changes []spec.Change
	// Unchanged reports that the version is already published exactly as given.
	Unchanged bool
	// Err is set when the publish breaks the versioning rule (see spec.CheckPublish).
	Err error
}

// CheckPublish looks up what r holds for ev's event and applies spec.CheckPublish to it.
// The returned error is a failed lookup; a rule violation is in PublishCheck.Err.
func CheckPublish(ctx context.Context, r EventReader, ev *spec.EventDef) (PublishCheck, error) {
	var pc PublishCheck
	existing, err := r.GetEvent(ctx, ev.Namespace, ev.Name, ev.Version)
	switch {
	case err == nil:
		pc.Existing = existing
	case !errors.Is(err, ErrNotFound):
		return pc, fmt.Errorf("get %s/%s@%s: %w", ev.Namespace, ev.Name, ev.Version, err)
	}
	events, err := r.ListEvents(ctx, ListFilter{Namespace: ev.Namespace})
	if err != nil {
		return pc, fmt.Errorf("list events in %s: %w", ev.Namespace, err)
	}
	for i := range events {
		if events[i].Name == ev.Name {
			pc.Latest = &events[i]
			break
		}
	}
	pc.Changes, pc.Err = spec.CheckPublish(pc.Existing, pc.Latest, ev)
	pc.Unchanged = pc.Existing != nil && pc.Err == nil
	return pc, nil
}
