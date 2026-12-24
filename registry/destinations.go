package registry

import (
	"context"

	"github.com/dejanradmanovic/event-spec/spec"
)

// DestinationReader is the part of a store that lists its sources and destination names.
type DestinationReader interface {
	ListSources(ctx context.Context) ([]spec.SourceDef, error)
	ListDestinations(ctx context.Context) ([]string, error)
}

// CheckSourceDestinations checks a source's destinations against the destinations r has, as
// validate does.
func CheckSourceDestinations(ctx context.Context, r DestinationReader, src *spec.SourceDef) ([]spec.ValidationError, error) {
	if len(src.Destinations) == 0 {
		return nil, nil
	}
	names, err := destinationNames(ctx, r)
	if err != nil {
		return nil, err
	}
	return spec.CheckSourceDestinations(src, names), nil
}

// CheckEventDestinations checks an event's destinations against the sources and destinations
// r has, as validate does.
func CheckEventDestinations(ctx context.Context, r DestinationReader, ev *spec.EventDef) ([]spec.ValidationError, error) {
	if len(ev.Destinations) == 0 {
		return nil, nil
	}
	list, err := r.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	sources := make([]*spec.SourceDef, len(list))
	for i := range list {
		sources[i] = &list[i]
	}
	names, err := destinationNames(ctx, r)
	if err != nil {
		return nil, err
	}
	return spec.CheckEventDestinations(ev, sources, names), nil
}

func destinationNames(ctx context.Context, r DestinationReader) (map[string]bool, error) {
	list, err := r.ListDestinations(ctx)
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(list))
	for _, n := range list {
		names[n] = true
	}
	return names, nil
}
