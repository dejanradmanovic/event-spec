package analytics

import (
	"log/slog"
	"time"

	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/provider"
)

// trackOptions holds resolved per-invocation overrides.
type trackOptions struct {
	contextOverride *AnalyticsContext
	hints           hooks.HookHints
	noop            bool
	status          string
	timestamp       time.Time       // zero: when the call is made
	messageID       string          // "": a new one for each provider
	destinations    map[string]bool // nil: every provider
	contextProps    map[string]bool // nil: every context attribute
	priority        string          // property_priority; "" means event_wins
	overrides       map[string]ProviderOverride
}

// ClientOption configures a Client at construction time.
type ClientOption func(*Client)

// TrackOption configures a single Track/Identify/Group/Page/Alias call.
type TrackOption func(*trackOptions)

// WithLogger sets the logger the client warns through, for example about an event's
// destination that no provider is registered under. Without it, the client uses
// slog.Default().
func WithLogger(l *slog.Logger) ClientOption {
	return func(c *Client) { c.logger = l }
}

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

// WithTimestamp sets when the event happened, for a call made later than that, such as one
// that relays an event another program sent. A zero time means now, as without the option.
func WithTimestamp(at time.Time) TrackOption {
	return func(o *trackOptions) {
		o.timestamp = at
	}
}

// WithMessageID gives the call's message this ID, for a call that relays an event another
// program sent. Every provider gets the same one, so a destination that knows message IDs can
// count an event once that was sent twice. "" means a new ID for each provider, as without the
// option.
func WithMessageID(id string) TrackOption {
	return func(o *trackOptions) {
		o.messageID = id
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

// Property priorities: which value providers get when an event property and a context
// attribute share a name.
const (
	PropertyPriorityEventWins   = "event_wins"   // the event's value (the default)
	PropertyPriorityContextWins = "context_wins" // the context's value
	// PropertyPriorityMerge merges two objects key by key, recursively, the event's values
	// winning on conflicts. When either value isn't an object, the event's value wins.
	PropertyPriorityMerge = "merge"
)

// WithPropertyPriority sets how a property that is also a context attribute is resolved,
// to one of the PropertyPriority constants. The resolved value is in the properties every
// provider gets; hooks see the event's own properties. "" or an unknown value means
// event_wins. Generated wrappers pass the event spec's property_priority.
func WithPropertyPriority(priority string) TrackOption {
	return func(o *trackOptions) {
		o.priority = priority
	}
}

// ProviderOverride renames what one destination gets for a call. EventName, when set,
// replaces a track call's event name. PropertyMap renames the properties (or traits) the
// provider gets, from the name the event spec declares to the provider's name; a property it
// doesn't list keeps its name.
type ProviderOverride struct {
	EventName   string
	PropertyMap map[string]string
}

// WithProviderOverrides renames the event name and properties per destination, keyed by
// destination name or by provider type name, Metadata().Name. A provider takes the override
// under its destination name when there is one, else the one under its type name; with
// neither it gets the call unchanged. Hooks see the spec's own names. Nil or empty: no
// overrides. Generated wrappers pass the event spec's provider_overrides.
func WithProviderOverrides(overrides map[string]ProviderOverride) TrackOption {
	return func(o *trackOptions) {
		if len(overrides) == 0 {
			o.overrides = nil
			return
		}
		o.overrides = overrides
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
