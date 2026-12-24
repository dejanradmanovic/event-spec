package analytics

import (
	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/provider"
)

// trackOptions holds resolved per-invocation overrides.
type trackOptions struct {
	contextOverride *AnalyticsContext
	hints           hooks.HookHints
	noop            bool
	status          string
	hooks           []hooks.Hook
}

// ClientOption configures a Client at construction time.
type ClientOption func(*Client)

// TrackOption configures a single Track/Identify/Group/Page/Alias call.
type TrackOption func(*trackOptions)

// WithProviders adds providers to a new Client.
func WithProviders(p ...provider.Provider) ClientOption {
	return func(c *Client) {
		c.providers = append(c.providers, p...)
	}
}

// WithContext sets the client-level AnalyticsContext on a new Client.
func WithContext(ac AnalyticsContext) ClientOption {
	return func(c *Client) {
		c.clientCtx = ac
	}
}

// WithHooks registers hooks on a new Client. They run after global api-hooks
// and before provider-hooks in the governance-first chain.
func WithHooks(h ...hooks.Hook) ClientOption {
	return func(c *Client) {
		c.hooks = append(c.hooks, h...)
	}
}

// WithContextOverride overrides the AnalyticsContext for a single invocation (level 4, highest).
func WithContextOverride(ac AnalyticsContext) TrackOption {
	return func(o *trackOptions) {
		o.contextOverride = &ac
	}
}

// WithInvocationHooks adds hooks for a single call. They run after the client's hooks and
// before provider hooks, and in reverse order for After, Error and Complete. Generated code
// uses it to validate events when a source sets client_validation.
func WithInvocationHooks(h ...hooks.Hook) TrackOption {
	return func(o *trackOptions) {
		o.hooks = append(o.hooks, h...)
	}
}

// WithNoop prevents real delivery for this call — the event is silently dropped after
// Before hooks run. Used in generated wrappers for draft events.
func WithNoop() TrackOption {
	return func(o *trackOptions) {
		o.noop = true
	}
}

// WithStatus sets the event's lifecycle status for a call that has no Event to carry it:
// Identify, Group, Page and Alias. A draft call is dropped unless the client has
// WithDraftDispatch(true), as a draft Track is. Generated wrappers for draft identify,
// group, page and alias events pass WithStatus(EventStatusDraft). Track takes the
// status from Event.Status instead.
func WithStatus(status string) TrackOption {
	return func(o *trackOptions) {
		o.status = status
	}
}

// WithDraftDispatch allows draft events to reach real providers on this client.
// Useful in dev/staging environments to preview draft events in analytics tools.
func WithDraftDispatch(allow bool) ClientOption {
	return func(c *Client) {
		c.allowDraft = allow
	}
}

func resolveOptions(opts []TrackOption) *trackOptions {
	to := &trackOptions{}
	for _, opt := range opts {
		opt(to)
	}
	return to
}
