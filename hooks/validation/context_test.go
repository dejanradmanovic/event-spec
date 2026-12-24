package validation_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/hooks/validation"
	"github.com/dejanradmanovic/event-spec/spec"
)

func sessionDef(mode spec.ValidationMode) *spec.EventDef {
	return &spec.EventDef{
		Name: "session_started", EventName: "Session Started", Version: "1-0-0",
		Status: spec.StatusActive, Type: spec.TypeTrack,
		ContextProperties: []string{"user_id", "session_id"},
		Hooks:             &spec.HookConfig{Validation: &spec.ValidationConfig{Mode: mode}},
	}
}

func contextHC(ctx hooks.AnalyticsContext) hooks.HookContext {
	hc := trackHC("Session Started", map[string]any{})
	hc.Context = ctx
	return hc
}

func TestValidationHook_contextProperties_missingIsAViolation(t *testing.T) {
	h := validation.New(lookupFor(sessionDef(spec.ValidationStrict)), nil)
	_, err := h.Before(context.Background(), contextHC(hooks.AnalyticsContext{
		Attributes: map[string]any{"session_id": nil, "locale": "en"},
	}), nil)
	var verr *validation.ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("want a ValidationError, got %v", err)
	}
	if len(verr.Violations) != 2 ||
		verr.Violations[0].Field != "context.user_id" || verr.Violations[1].Field != "context.session_id" {
		t.Errorf("violations = %+v, want context.user_id and context.session_id", verr.Violations)
	}
}

func TestValidationHook_contextProperties_presentPasses(t *testing.T) {
	h := validation.New(lookupFor(sessionDef(spec.ValidationStrict)), nil)
	if _, err := h.Before(context.Background(), contextHC(hooks.AnalyticsContext{
		UserID:     "u1",
		Attributes: map[string]any{"session_id": "s1"},
	}), nil); err != nil {
		t.Fatalf("want no error, got %v", err)
	}
}

func TestValidationHook_contextProperties_warnModeLogsAndSends(t *testing.T) {
	var buf bytes.Buffer
	h := validation.New(lookupFor(sessionDef(spec.ValidationWarn)), slog.New(slog.NewTextHandler(&buf, nil)))
	if _, err := h.Before(context.Background(), contextHC(hooks.AnalyticsContext{UserID: "u1"}), nil); err != nil {
		t.Fatalf("want no error in warn mode, got %v", err)
	}
	if !strings.Contains(buf.String(), "context.session_id") {
		t.Errorf("want the missing context property logged, got %q", buf.String())
	}
}

// An event with no properties is still checked for its context properties.
func TestValidationHook_contextProperties_checkedWithoutProperties(t *testing.T) {
	h := validation.New(lookupFor(sessionDef(spec.ValidationStrict)), nil)
	hc := contextHC(hooks.AnalyticsContext{})
	hc.Message = nil
	if _, err := h.Before(context.Background(), hc, nil); err == nil {
		t.Fatal("want a violation for the missing context properties")
	}
}
