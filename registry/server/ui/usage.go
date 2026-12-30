package ui

import (
	"github.com/dejanradmanovic/event-spec/registry"
	"github.com/dejanradmanovic/event-spec/spec"
)

// eventUsage is what the sources' audit reports say about one event.
type eventUsage struct {
	Used   []sourceUsage
	Unused []registry.AuditReport // checked, and not found
}

// sourceUsage is where a source uses an event.
type sourceUsage struct {
	registry.AuditReport
	Calls    []registry.AuditLocation // of the wrapper
	RawCalls []registry.AuditLocation // raw track calls with the event's name
}

func usageOf(ev spec.EventDef, reports []registry.AuditReport) eventUsage {
	key := ev.Namespace + "/" + ev.Name
	sentAs := ev.EventName
	if sentAs == "" {
		sentAs = ev.Name
	}
	var usage eventUsage
	for _, report := range reports {
		one := sourceUsage{AuditReport: report}
		checked := false
		for _, used := range report.Used {
			if used.Event == key {
				one.Calls = append(one.Calls, used.Locations...)
			}
		}
		for _, rogue := range report.Rogue {
			if rogue.EventName == sentAs {
				one.RawCalls = append(one.RawCalls, rogue.Locations...)
			}
		}
		for _, unused := range report.Unused {
			checked = checked || unused.Event == key
		}
		switch {
		case len(one.Calls)+len(one.RawCalls) > 0:
			usage.Used = append(usage.Used, one)
		case checked:
			usage.Unused = append(usage.Unused, report)
		}
	}
	return usage
}
