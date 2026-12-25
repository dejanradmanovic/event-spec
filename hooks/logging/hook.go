// Package logging provides a hook that writes structured log lines through [log/slog] for
// every analytics call and for each provider's outcome.
//
// One call produces one line when it is dispatched and one line per provider: delivered or
// dropped at the configured level, failed at error level. Every line of a call carries the
// same trace_id, so the lines can be joined.
//
// Property values are not logged unless [WithPropertyValues] is set, because analytics
// properties often carry personal data; by default only the property names are logged.
package logging

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/dejanradmanovic/event-spec/hooks"
)

// metadataKey is the EventEnvelope.Metadata key under which Before leaves the call's
// state for After and Error.
const metadataKey = "event-spec.logging"

// Log field names. They are the same in every event-spec SDK.
const (
	fieldEvent       = "event"
	fieldOperation   = "operation"
	fieldUserID      = "user_id"
	fieldAnonymousID = "anonymous_id"
	fieldProperties  = "properties"
	fieldProvider    = "provider"
	fieldOutcome     = "outcome"
	fieldLatencyMS   = "latency_ms"
	fieldTraceID     = "trace_id"
	fieldError       = "error"
	fieldDropReason  = "drop_reason"
)

// callState is what Before records for the provider lines of the same call. It is not
// modified after Before returns, so the per-provider stages may read it concurrently.
type callState struct {
	traceID string
	start   time.Time
}

// Option configures a [Hook].
type Option func(*Hook)

// WithLevel sets the level of the dispatch, delivered and dropped lines. The default is
// [slog.LevelInfo]. Failed lines are always logged at [slog.LevelError].
func WithLevel(level slog.Level) Option {
	return func(h *Hook) { h.level = level }
}

// WithPropertyValues logs property names and values instead of names only. Only set it
// where the logs may hold the personal data that analytics properties can carry.
func WithPropertyValues() Option {
	return func(h *Hook) { h.propertyValues = true }
}

// WithTraceID sets how the trace ID of a call is read from its context, for example from
// the active OpenTelemetry span:
//
//	logging.WithTraceID(func(ctx context.Context) string {
//		if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
//			return sc.TraceID().String()
//		}
//		return ""
//	})
//
// When fn is nil or returns "", the hook generates a random W3C-format trace ID per call.
func WithTraceID(fn func(context.Context) string) Option {
	return func(h *Hook) { h.traceID = fn }
}

// Hook logs every analytics call and each provider's outcome. Create it with [New].
type Hook struct {
	hooks.UnimplementedHook
	logger         *slog.Logger
	level          slog.Level
	propertyValues bool
	traceID        func(context.Context) string
}

var _ hooks.CompleteHook = (*Hook)(nil)

// New returns a Hook that logs to logger, or to [slog.Default] when logger is nil.
//
// Register it after hooks that drop events, such as sampling, to log only the events that
// are sent: a hook that cancels an event before this one runs leaves no log line, and one
// that cancels it after leaves only the dispatch line.
func New(logger *slog.Logger, opts ...Option) *Hook {
	if logger == nil {
		logger = slog.Default()
	}
	h := &Hook{logger: logger, level: slog.LevelInfo}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// Before logs the call and records its trace ID and start time in the envelope's metadata
// for the provider lines. The event itself is passed on unchanged.
func (h *Hook) Before(ctx context.Context, hc hooks.HookContext, _ hooks.HookHints) (*hooks.EventEnvelope, error) {
	state := &callState{traceID: h.resolveTraceID(ctx), start: time.Now()}
	env, _ := hc.Message.(*hooks.EventEnvelope)

	if h.logger.Enabled(ctx, h.level) {
		attrs := []slog.Attr{
			slog.String(fieldEvent, hc.EventName),
			slog.String(fieldOperation, hc.Operation),
			slog.String(fieldUserID, hc.Context.UserID),
			slog.String(fieldAnonymousID, hc.Context.AnonymousID),
		}
		if env != nil && len(env.Properties) > 0 {
			attrs = append(attrs, h.propertiesAttr(env.Properties))
		}
		attrs = append(attrs, slog.String(fieldTraceID, state.traceID))
		h.logger.LogAttrs(ctx, h.level, "analytics event", attrs...)
	}

	if env == nil {
		// Not an envelope the hook can carry state in; the provider lines go without it.
		return nil, nil
	}
	// A copy, so the metadata map of the envelope the hook was given is never written to.
	out := *env
	out.Metadata = make(map[string]any, len(env.Metadata)+1)
	maps.Copy(out.Metadata, env.Metadata)
	out.Metadata[metadataKey] = state
	return &out, nil
}

// After logs a provider's delivered or dropped outcome.
func (h *Hook) After(ctx context.Context, hc hooks.HookContext, result hooks.HookResult, _ hooks.HookHints) error {
	if !h.logger.Enabled(ctx, h.level) {
		return nil
	}
	msg, outcome := "analytics event delivered", "delivered"
	if result.Dropped {
		msg, outcome = "analytics event dropped", "dropped"
	}
	h.logger.LogAttrs(ctx, h.level, msg, h.outcomeAttrs(ctx, hc, outcome)...)
	return nil
}

// Complete logs a call a hook dropped (an error matching hooks.ErrDropped, such as sampling),
// with the hook's reason. Other calls are already logged per provider, and an error that
// cancelled the call reaches the caller.
func (h *Hook) Complete(ctx context.Context, hc hooks.HookContext, err error) {
	reason, dropped := hooks.DropReason(err)
	if !dropped || !h.logger.Enabled(ctx, h.level) {
		return
	}
	attrs := []slog.Attr{
		slog.String(fieldEvent, hc.EventName),
		slog.String(fieldOperation, hc.Operation),
		slog.String(fieldOutcome, "dropped"),
	}
	if reason != "" {
		attrs = append(attrs, slog.String(fieldDropReason, reason))
	}
	state := stateOf(hc)
	if id := h.traceIDFor(ctx, state); id != "" {
		attrs = append(attrs, slog.String(fieldTraceID, id))
	}
	h.logger.LogAttrs(ctx, h.level, "analytics event dropped", attrs...)
}

// Error logs a provider's failure at error level.
func (h *Hook) Error(ctx context.Context, hc hooks.HookContext, err error, _ hooks.HookHints) {
	if !h.logger.Enabled(ctx, slog.LevelError) {
		return
	}
	attrs := append(h.outcomeAttrs(ctx, hc, "failed"), slog.Any(fieldError, err))
	h.logger.LogAttrs(ctx, slog.LevelError, "analytics event failed", attrs...)
}

func (h *Hook) outcomeAttrs(ctx context.Context, hc hooks.HookContext, outcome string) []slog.Attr {
	attrs := []slog.Attr{
		slog.String(fieldEvent, hc.EventName),
		slog.String(fieldOperation, hc.Operation),
		slog.String(fieldProvider, hc.Provider),
		slog.String(fieldOutcome, outcome),
	}
	state := stateOf(hc)
	if state != nil {
		ms := float64(time.Since(state.start).Microseconds()) / 1000
		attrs = append(attrs, slog.Float64(fieldLatencyMS, ms))
	}
	if id := h.traceIDFor(ctx, state); id != "" {
		attrs = append(attrs, slog.String(fieldTraceID, id))
	}
	return attrs
}

func (h *Hook) propertiesAttr(props map[string]any) slog.Attr {
	if h.propertyValues {
		return slog.Any(fieldProperties, props)
	}
	return slog.Any(fieldProperties, slices.Sorted(maps.Keys(props)))
}

// resolveTraceID returns the context's trace ID if WithTraceID finds one, otherwise a new
// random one.
func (h *Hook) resolveTraceID(ctx context.Context) string {
	if h.traceID != nil {
		if id := h.traceID(ctx); id != "" {
			return id
		}
	}
	return newTraceID()
}

// traceIDFor returns the trace ID recorded by Before. Without one (a later hook replaced
// the envelope and dropped its metadata) it falls back to the context's, if any, and never
// generates one, which would match no other line.
func (h *Hook) traceIDFor(ctx context.Context, state *callState) string {
	if state != nil {
		return state.traceID
	}
	if h.traceID != nil {
		return h.traceID(ctx)
	}
	return ""
}

func stateOf(hc hooks.HookContext) *callState {
	env, ok := hc.Message.(*hooks.EventEnvelope)
	if !ok || env == nil {
		return nil
	}
	state, _ := env.Metadata[metadataKey].(*callState)
	return state
}

// newTraceID returns 16 random bytes as 32 lowercase hex characters, the W3C trace-id format.
func newTraceID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error.
	return hex.EncodeToString(b[:])
}
