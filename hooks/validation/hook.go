package validation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/spec"
)

// ErrDeletedEvent is returned by Before when the event's spec status is deleted.
// Dispatch is blocked entirely to prevent silent data loss when a retired event
// is still being called at a call site.
var ErrDeletedEvent = errors.New("event is deleted and cannot be dispatched")

// LookupFunc resolves an event name to its spec definition.
// Return (nil, false) for events without a registered spec; those events skip validation.
type LookupFunc func(eventName string) (*spec.EventDef, bool)

// ValidationError is returned by Before when an event fails schema validation.
// It carries the full list of field-level violations so callers can surface
// exactly which properties failed and why.
type ValidationError struct {
	EventName  string
	Violations []spec.ValidationError
}

func (e *ValidationError) Error() string {
	msgs := make([]string, len(e.Violations))
	for i, v := range e.Violations {
		if v.Field != "" {
			msgs[i] = fmt.Sprintf("%s: %s", v.Field, v.Message)
		} else {
			msgs[i] = v.Message
		}
	}
	return fmt.Sprintf("event %q failed schema validation: %s", e.EventName, strings.Join(msgs, "; "))
}

// Hook validates event properties against the registered event spec JSON Schema
// in the Before stage. It also gates dispatch on the event's lifecycle status:
// deleted events are rejected with ErrDeletedEvent; deprecated events emit a
// structured warning log but proceed normally.
//
// Events with no registered spec (dynamic or migrated events) pass through
// unchanged, so this hook works alongside codegen compile-time safety rather
// than replacing it.
type Hook struct {
	hooks.UnimplementedHook
	lookup LookupFunc
	logger *slog.Logger
}

// New creates a Hook that resolves event specs via lookup.
// logger is optional; if nil, deprecation warnings are silently skipped.
func New(lookup LookupFunc, logger *slog.Logger) *Hook {
	return &Hook{lookup: lookup, logger: logger}
}

// Before gates dispatch on the event's lifecycle status and validates its
// properties against the registered JSON Schema.
//
// Status behaviour:
//   - deleted    → returns ErrDeletedEvent, blocking dispatch entirely
//   - deprecated → emits a structured warning log (if logger is set) and proceeds
//   - draft      → passes through (runtime draft behaviour handled separately)
//   - active     → normal schema validation
//
// Returns a *ValidationError (cancelling dispatch) on schema violations, unless
// the spec sets hooks.validation.mode to warn: then the violations are logged
// (if logger is set) and the event proceeds.
// A name in the spec's context_properties that the call's context doesn't carry is a
// violation too, handled the same way.
// Returns (nil, nil) when the event has no registered spec. Properties are checked only
// when the message carries extractable ones.
func (h *Hook) Before(_ context.Context, hc hooks.HookContext, _ hooks.HookHints) (*hooks.EventEnvelope, error) {
	def, ok := h.lookup(hc.EventName)
	if !ok {
		return nil, nil
	}

	if def.Status == spec.StatusDeleted {
		return nil, fmt.Errorf("event %q: %w", hc.EventName, ErrDeletedEvent)
	}

	if def.Status == spec.StatusDeprecated && h.logger != nil {
		h.logger.Warn("event is deprecated — update call sites", "event", hc.EventName)
	}

	var errs []spec.ValidationError
	if props := extractProperties(hc.Message); props != nil {
		errs = spec.ValidateEventPayload(def, props)
	}
	errs = append(errs, MissingContext(def.ContextProperties, hc.Context)...)
	if len(errs) == 0 {
		return nil, nil
	}
	verr := &ValidationError{EventName: hc.EventName, Violations: errs}
	if def.ValidationPolicy() == spec.ValidationWarn {
		// hooks.validation.mode: warn — report the violations and send the event.
		if h.logger != nil {
			h.logger.Warn("event failed schema validation; sending it anyway (validation mode warn)",
				"event", hc.EventName, "error", verr.Error())
		}
		return nil, nil
	}
	return nil, verr
}

// MissingContext returns a violation for each name in contextProperties, an event spec's
// context_properties, that ctx doesn't carry. user_id and anonymous_id are the context's
// identity fields; any other name is a key of its attributes.
func MissingContext(contextProperties []string, ctx hooks.AnalyticsContext) []spec.ValidationError {
	var errs []spec.ValidationError
	for _, name := range contextProperties {
		var present bool
		switch name {
		case "user_id":
			present = ctx.UserID != ""
		case "anonymous_id":
			present = ctx.AnonymousID != ""
		default:
			v, ok := ctx.Attributes[name]
			present = ok && v != nil
		}
		if !present {
			errs = append(errs, spec.ValidationError{Field: "context." + name, Message: "required context property is missing"})
		}
	}
	return errs
}

// extractProperties retrieves the properties map from the hook message.
// Supports *hooks.EventEnvelope and map[string]any.
func extractProperties(msg any) map[string]any {
	if msg == nil {
		return nil
	}
	switch v := msg.(type) {
	case *hooks.EventEnvelope:
		return v.Properties
	case map[string]any:
		return v
	default:
		return nil
	}
}
