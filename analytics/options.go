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
	destinations    map[string]bool // nil: every provider
	contextProps    map[string]bool // nil: every context attribute
}

// ClientOption configures a Client at construction time.
type ClientOption func(*Client)

// TrackOption configures a single Track/Identify/Group/Page/Alias call.
type TrackOption func(*trackOptions)

// WithProviders adds providers to a new Client. Each is matched against an event's
// destinations by its type name, Metadata().Name.
func WithProviders(p ...provider.Provider) ClientOption {
	return func(c *Client) {
		c.addProviders("", p)
	}
}

// WithNamedProvider adds a provider to a new Client under a destination name; see
// Client.AddNamedProvider.
func WithNamedProvider(name string, p provider.Provider) ClientOption {
	return func(c *Client) {
		c.addProviders(name, []provider.Provider{p})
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

// WithDestinations sends the call only to the providers whose destination name is in
// names: the name given to AddNamedProvider or WithNamedProvider, or else the provider's
// type name. With no names, the call goes to every provider. Generated wrappers pass the
// event spec's destinations list.
func WithDestinations(names ...string) TrackOption {
	return func(o *trackOptions) {
		if len(names) == 0 {
			o.destinations = nil
			return
		}
		o.destinations = make(map[string]bool, len(names))
		for _, n := range names {
			o.destinations[n] = true
		}
	}
}

// WithContextProperties attaches only the named context attributes to the call: the
// merged context's other attributes are dropped before hooks and providers see it. The
// context's user_id and anonymous_id are always kept. With no names, every attribute is
// attached. Generated wrappers pass the event spec's context_properties.
func WithContextProperties(names ...string) TrackOption {
	return func(o *trackOptions) {
		if len(names) == 0 {
			o.contextProps = nil
			return
		}
		o.contextProps = make(map[string]bool, len(names))
		for _, n := range names {
			o.contextProps[n] = true
		}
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
