package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/hooks/sampling"
	"github.com/dejanradmanovic/event-spec/hooks/validation"
	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/amplitude"
	"github.com/dejanradmanovic/event-spec/provider/ga4"
	generichttp "github.com/dejanradmanovic/event-spec/provider/generic-http"
	"github.com/dejanradmanovic/event-spec/provider/mixpanel"
	"github.com/dejanradmanovic/event-spec/provider/noop"
	"github.com/dejanradmanovic/event-spec/provider/posthog"
	"github.com/dejanradmanovic/event-spec/provider/rudderstack"
	"github.com/dejanradmanovic/event-spec/provider/segment"
	"github.com/dejanradmanovic/event-spec/registry"
	"github.com/dejanradmanovic/event-spec/spec"
)

// clientForSource returns (or lazily builds) the analytics.Client for sourceName.
// The client is constructed from the source's destinations stored in the DB and cached until
// the source or one of its destinations changes (see relay_clients.go). The caller must call
// done once it has finished with the client, which is then free to shut down.
// Hooks (validation + per-event sampling) are always registered; the eventLookup
// function respects the hooksEnabled toggle so hook behaviour changes instantly
// without recreating cached clients.
func (s *Server) clientForSource(ctx context.Context, sourceName string) (c *analytics.Client, done func(), err error) {
	s.clientsMu.RLock()
	rc, ok := s.clients[sourceName]
	if ok {
		rc.inUse.Add(1)
	}
	s.clientsMu.RUnlock()
	if ok {
		return rc.Client, rc.inUse.Done, nil
	}

	// The lock is held while the definitions are read, so a change that commits meanwhile
	// drops this client right after it is cached.
	s.clientsMu.Lock()
	defer s.clientsMu.Unlock()
	rc, ok = s.clients[sourceName]
	if !ok {
		if rc, err = s.buildRelayClient(ctx, sourceName); err != nil {
			return nil, nil, err
		}
		s.clients[sourceName] = rc
	}
	rc.inUse.Add(1)
	return rc.Client, rc.inUse.Done, nil
}

// buildRelayClient builds the client of a source from its stored definition.
func (s *Server) buildRelayClient(ctx context.Context, sourceName string) (*relayClient, error) {
	src, err := s.st.GetSource(ctx, sourceName)
	if err != nil {
		return nil, err
	}

	var opts []analytics.ClientOption
	for _, destName := range src.Destinations {
		dest, err := s.st.GetDestination(ctx, destName)
		if err != nil {
			slog.WarnContext(ctx, "source destination not found; its events are not sent there",
				"source", sourceName, "destination", destName, "error", err)
			continue
		}
		p, err := buildProvider(dest)
		if err != nil {
			slog.WarnContext(ctx, "destination config is invalid; its events are not sent there",
				"source", sourceName, "destination", destName, "error", err)
			continue
		}
		// Named after the destination, so an event's destinations list selects it.
		opts = append(opts, analytics.WithNamedProvider(destName, p))
	}

	if len(opts) == 0 {
		opts = append(opts, analytics.WithProviders(noop.New()))
	}

	c := analytics.NewClient(append(opts,
		// An event that lists a destination this source doesn't have isn't sent there, by
		// design, and a missing source destination is logged above: no per-event warning.
		analytics.WithLogger(slog.New(slog.DiscardHandler)),
		analytics.WithHooks(
			validation.New(s.eventLookup, nil),
			sampling.New(s.eventLookup),
		),
	)...)
	return &relayClient{Client: c, destinations: src.Destinations}, nil
}

// eventLookup satisfies the hooks.LookupFunc signature used by validation.Hook and sampling.Hook.
// Returns (nil, false) when hooks are disabled, so both hooks pass every event through unchanged.
// Results are cached in s.eventsByName and invalidated whenever a new event is published.
func (s *Server) eventLookup(eventName string) (*spec.EventDef, bool) {
	if !s.hooksEnabled.Load() {
		return nil, false
	}
	return s.lookupEvent(eventName)
}

// specOptions returns the options a track event's spec sets: send it only to the
// destinations it lists, attach only the context attributes in its context_properties, and
// resolve a property that is also a context attribute by its property_priority, and rename
// the event and its properties per destination by its provider_overrides.
// With no spec, or a spec that lists none, the event goes to all of the source's
// destinations with every attribute. Unlike the hooks, they apply whether hooks are
// enabled or not.
func (s *Server) specOptions(eventName string) []analytics.TrackOption {
	def, _ := s.lookupEvent(eventName)
	if def == nil {
		return nil
	}
	return []analytics.TrackOption{
		analytics.WithDestinations(def.Destinations...),
		analytics.WithContextProperties(def.ContextProperties...),
		analytics.WithPropertyPriority(string(def.PropertyPriority)),
		analytics.WithProviderOverrides(providerOverrides(def.ProviderOverrides)),
	}
}

// providerOverrides converts a spec's provider_overrides to the client's.
func providerOverrides(in map[string]spec.ProviderOverride) map[string]analytics.ProviderOverride {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]analytics.ProviderOverride, len(in))
	for key, o := range in {
		out[key] = analytics.ProviderOverride{EventName: o.EventName, PropertyMap: o.PropertyMap}
	}
	return out
}

// lookupEvent returns the spec whose event_name is eventName, from a cache of the store's
// events. The cache is invalidated whenever a new event is published.
func (s *Server) lookupEvent(eventName string) (*spec.EventDef, bool) {
	s.eventCacheMu.RLock()
	def, ready, gen := s.eventsByName[eventName], s.eventCacheReady, s.eventCacheGen
	s.eventCacheMu.RUnlock()
	if ready {
		return def, def != nil
	}

	// Cache miss — populate from the store once, then return.
	events, err := s.st.ListEvents(context.Background(), registry.ListFilter{})
	if err != nil {
		return nil, false
	}

	s.eventCacheMu.Lock()
	defer s.eventCacheMu.Unlock()
	if s.eventCacheReady {
		def = s.eventsByName[eventName]
		return def, def != nil
	}
	byName := make(map[string]*spec.EventDef, len(events))
	for i := range events {
		byName[events[i].EventName] = &events[i]
	}
	// If a publish committed while this load was reading, the list may predate it: answer this
	// lookup from it, but don't cache it, so the next lookup reloads.
	if s.eventCacheGen == gen {
		s.eventsByName = byName
		s.eventCacheReady = true
	}
	def = byName[eventName]
	return def, def != nil
}

// maxUnknownEventWarnings caps how many distinct unknown event names warnUnknownEvent
// remembers, so a client sending arbitrary names can't grow the server's memory.
const maxUnknownEventWarnings = 1000

// warnUnknownEvent logs, once per source and event name, a track event that matches no
// spec's event_name. The validation and sampling hooks let such an event through
// unchecked, so a client that sends a spec's name instead of its event_name would
// otherwise get no sign that nothing was checked.
//
// It runs after the event is dispatched and only reads the event cache, which the
// validation hook has just loaded: it never loads the cache itself, so it adds no store
// reads. When the cache isn't loaded (hooks off, or a publish just invalidated it), it
// says nothing.
func (s *Server) warnUnknownEvent(ctx context.Context, source, eventName string) {
	if !s.hooksEnabled.Load() {
		return
	}
	s.eventCacheMu.RLock()
	def, ready := s.eventsByName[eventName], s.eventCacheReady
	s.eventCacheMu.RUnlock()
	if !ready || def != nil {
		return
	}
	key := source + "\x00" + eventName
	s.unknownEventsMu.Lock()
	_, seen := s.unknownEventsWarned[key]
	if !seen && len(s.unknownEventsWarned) < maxUnknownEventWarnings {
		if s.unknownEventsWarned == nil {
			s.unknownEventsWarned = make(map[string]struct{})
		}
		s.unknownEventsWarned[key] = struct{}{}
	} else {
		seen = true
	}
	s.unknownEventsMu.Unlock()
	if !seen {
		slog.WarnContext(ctx, "relay event matches no spec's event_name; it is sent without validation or sampling",
			"source", source, "event_name", eventName)
	}
}

// pingDestination builds a provider for dest and calls Ping if it implements
// provider.HealthChecker. Returns nil when the provider is reachable, an error
// when it is not, and provider.ErrUnsupportedOperation when the provider has no
// Ping implementation (so the UI can show "unknown" instead of an error).
func (s *Server) pingDestination(ctx context.Context, dest spec.DestinationDef) error {
	p, err := buildProvider(&dest)
	if err != nil {
		return err
	}
	hc, ok := p.(provider.HealthChecker)
	if !ok {
		return provider.ErrUnsupportedOperation
	}
	return hc.Ping(ctx)
}

// buildProvider constructs a provider.Provider from a DestinationDef.
// Unknown provider names fall back to the noop provider so the server
// degrades gracefully when new provider types are added to the spec.
func buildProvider(dest *spec.DestinationDef) (provider.Provider, error) {
	switch dest.Provider {
	case "amplitude":
		cfg, err := amplitudeConfig(dest)
		if err != nil {
			return nil, err
		}
		return amplitude.New(cfg)
	case "generic-http":
		cfg, err := genericHTTPConfig(dest)
		if err != nil {
			return nil, err
		}
		return generichttp.New(cfg)
	case "posthog":
		cfg, err := postHogConfig(dest)
		if err != nil {
			return nil, err
		}
		return posthog.New(cfg)
	case "mixpanel":
		cfg, err := mixpanelConfig(dest)
		if err != nil {
			return nil, err
		}
		return mixpanel.New(cfg)
	case "segment":
		cfg, err := segmentConfig(dest)
		if err != nil {
			return nil, err
		}
		return segment.New(cfg)
	case "rudderstack":
		cfg, err := rudderstackConfig(dest)
		if err != nil {
			return nil, err
		}
		return rudderstack.New(cfg)
	case "ga4":
		cfg, err := ga4Config(dest)
		if err != nil {
			return nil, err
		}
		return ga4.New(cfg)
	case "noop":
		return noop.New(), nil
	default:
		return noop.New(), nil
	}
}

// amplitudeConfig maps an Amplitude destination's config to the provider's, as the
// destination reference documents it: api_key, batch_size, flush_interval (a duration
// such as "5s"), max_queue_size and proxy_url. A string value of the form "${VAR}" is
// read from the server's environment. A proxy_url sends requests through that reverse
// proxy, keeping Amplitude's path under the proxy's path. Unset keys keep the
// provider's defaults.
func amplitudeConfig(dest *spec.DestinationDef) (amplitude.Config, error) {
	cfg := provider.ProviderConfig{SecretType: provider.SecretInline}
	c := newDestConfig(dest)
	var err error
	if cfg.APIKey, err = c.str("api_key"); err != nil {
		return amplitude.Config{}, err
	}
	if cfg.BatchSize, err = c.positiveInt("batch_size"); err != nil {
		return amplitude.Config{}, err
	}
	if cfg.MaxQueueSize, err = c.positiveInt("max_queue_size"); err != nil {
		return amplitude.Config{}, err
	}
	if cfg.FlushInterval, err = c.duration("flush_interval"); err != nil {
		return amplitude.Config{}, err
	}
	if cfg.ProxyURL, err = c.str("proxy_url"); err != nil {
		return amplitude.Config{}, err
	}
	if cfg.ProxyURL != "" {
		u, perr := url.Parse(cfg.ProxyURL)
		if perr != nil || u.Scheme == "" || u.Host == "" {
			return amplitude.Config{}, c.errorf("proxy_url", "want an absolute URL such as https://analytics.example.com/amp, got %q", cfg.ProxyURL)
		}
		cfg.ProxyMode = provider.ProxyReverseProxy
	}
	return amplitude.Config{ProviderConfig: cfg}, nil
}

// destConfig reads typed values from a destination's config map, or from a map nested
// in it, such as config.auth.
type destConfig struct {
	dest   *spec.DestinationDef
	values map[string]any
	prefix string // the nested map's path, such as "auth.", for error messages
}

func newDestConfig(dest *spec.DestinationDef) destConfig {
	return destConfig{dest: dest, values: dest.Config}
}

func (c destConfig) errorf(key, format string, args ...any) error {
	return fmt.Errorf("destination %q: config.%s%s: %s", c.dest.Name, c.prefix, key, fmt.Sprintf(format, args...))
}

// raw returns the key's value with a "${VAR}" string resolved from the environment.
func (c destConfig) raw(key string) (value any, set bool, err error) {
	value, set = c.values[key]
	if !set || value == nil {
		return nil, false, nil
	}
	if _, isRef := value.(envRef); isRef {
		return value, true, nil
	}
	if s, isStr := value.(string); isStr {
		resolved, rerr := spec.ResolveSecret(s, "")
		if rerr != nil {
			return nil, false, c.errorf(key, "%v", rerr)
		}
		return resolved, true, nil
	}
	return value, true, nil
}

// sub returns the map nested under key.
func (c destConfig) sub(key string) (destConfig, bool, error) {
	v, set := c.values[key]
	if !set || v == nil {
		return destConfig{}, false, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return destConfig{}, false, c.errorf(key, "want a map of keys and values, got %v", v)
	}
	return destConfig{dest: c.dest, values: m, prefix: c.prefix + key + "."}, true, nil
}

// onlyKeys reports a key that isn't one of allowed, so a typo isn't silently ignored.
func (c destConfig) onlyKeys(allowed ...string) error {
	for k := range c.values {
		if !slices.Contains(allowed, k) {
			return c.errorf(k, "unknown key; want one of %s", strings.Join(allowed, ", "))
		}
	}
	return nil
}

// strMap reads a nested map of strings, such as headers. Numbers and booleans are
// written as text, and "${VAR}" values are resolved.
func (c destConfig) strMap(key string) (map[string]string, error) {
	m, set, err := c.sub(key)
	if err != nil || !set {
		return nil, err
	}
	out := make(map[string]string, len(m.values))
	for k := range m.values {
		v, ok, err := m.raw(k)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		switch x := v.(type) {
		case string:
			out[k] = x
		case envRef:
			out[k] = placeholderValue
		case int, int64, uint64, float64, bool:
			out[k] = fmt.Sprint(x)
		default:
			return nil, m.errorf(k, "want a string, got %v", v)
		}
	}
	return out, nil
}

// strList reads a list of strings, or one string of space-separated values.
func (c destConfig) strList(key string) ([]string, error) {
	v, ok, err := c.raw(key)
	if err != nil || !ok {
		return nil, err
	}
	switch x := v.(type) {
	case string:
		return strings.Fields(x), nil
	case envRef:
		return []string{placeholderValue}, nil
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if _, isRef := item.(envRef); isRef {
				item = placeholderValue
			}
			s, isStr := item.(string)
			if !isStr {
				return nil, c.errorf(key, "want a list of strings, got %v", v)
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, c.errorf(key, "want a list of strings, got %v", v)
	}
}

// boolean accepts a YAML boolean, or a string such as "true" or "${SINGLE_EVENT}".
func (c destConfig) boolean(key string) (bool, error) {
	v, ok, err := c.raw(key)
	if err != nil || !ok {
		return false, err
	}
	switch x := v.(type) {
	case bool:
		return x, nil
	case envRef:
		return false, nil
	case string:
		b, perr := strconv.ParseBool(strings.TrimSpace(x))
		if perr != nil {
			return false, c.errorf(key, "want true or false, got %q", x)
		}
		return b, nil
	default:
		return false, c.errorf(key, "want true or false, got %v", v)
	}
}

func (c destConfig) str(key string) (string, error) {
	v, ok, err := c.raw(key)
	if err != nil || !ok {
		return "", err
	}
	if _, isRef := v.(envRef); isRef {
		return placeholderString(key), nil
	}
	s, isStr := v.(string)
	if !isStr {
		return "", c.errorf(key, "want a string, got %v", v)
	}
	return s, nil
}

// positiveInt accepts a YAML integer, or a string such as "${BATCH_SIZE}" holding one.
func (c destConfig) positiveInt(key string) (int, error) {
	v, ok, err := c.raw(key)
	if err != nil || !ok {
		return 0, err
	}
	var n int
	switch x := v.(type) {
	case int:
		n = x
	case int64:
		n = int(x)
	case uint64:
		n = int(x)
	case envRef:
		n = 1
	case float64:
		if x != float64(int(x)) {
			return 0, c.errorf(key, "want a whole number, got %v", x)
		}
		n = int(x)
	case string:
		n, err = strconv.Atoi(strings.TrimSpace(x))
		if err != nil {
			return 0, c.errorf(key, "want a whole number, got %q", x)
		}
	default:
		return 0, c.errorf(key, "want a whole number, got %v", v)
	}
	if n <= 0 {
		return 0, c.errorf(key, "want a number above 0, got %d", n)
	}
	return n, nil
}

// duration accepts a Go duration string such as "5s" or "500ms".
func (c destConfig) duration(key string) (time.Duration, error) {
	v, ok, err := c.raw(key)
	if err != nil || !ok {
		return 0, err
	}
	if _, isRef := v.(envRef); isRef {
		return time.Second, nil
	}
	s, isStr := v.(string)
	if !isStr {
		return 0, c.errorf(key, `want a duration such as "5s", got %v`, v)
	}
	d, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil || d <= 0 {
		return 0, c.errorf(key, `want a duration such as "5s", got %q`, s)
	}
	return d, nil
}

// mergeEventContext combines a batch-level context with a per-item context.
// Per-item non-empty fields win; Attributes are merged key-by-key with per-item keys winning.
func mergeEventContext(base, override EventContext) EventContext {
	result := base
	if override.UserID != "" {
		result.UserID = override.UserID
	}
	if override.AnonymousID != "" {
		result.AnonymousID = override.AnonymousID
	}
	if len(override.Attributes) > 0 {
		merged := make(map[string]any, len(base.Attributes)+len(override.Attributes))
		for k, v := range base.Attributes {
			merged[k] = v
		}
		for k, v := range override.Attributes {
			merged[k] = v
		}
		result.Attributes = merged
	}
	return result
}

// enrichFromRequest fills in missing context attributes from the HTTP request.
// Client-supplied values always win; server-extracted values are used as fallbacks only.
// This ensures the MessageContext sent to providers carries real device/IP data even when
// thin clients (mobile, browser) omit attributes they expect the SDK to collect locally.
func enrichFromRequest(ec *EventContext, r *http.Request) {
	if ec.Attributes == nil {
		ec.Attributes = make(map[string]any)
	}
	if _, ok := ec.Attributes["user_agent"]; !ok {
		if ua := r.Header.Get("User-Agent"); ua != "" {
			ec.Attributes["user_agent"] = ua
		}
	}
	if _, ok := ec.Attributes["ip_address"]; !ok {
		if ip := extractClientIP(r); ip != "" {
			ec.Attributes["ip_address"] = ip
		}
	}
}

// extractClientIP returns the originating client IP, preferring X-Forwarded-For
// (the leftmost entry, set by the outermost reverse proxy) over RemoteAddr.
func extractClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.SplitN(xff, ",", 2)[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func sourceErrResponse(w http.ResponseWriter, sourceName string, err error) {
	if errors.Is(err, registry.ErrNotFound) {
		jsonError(w, "source not found: "+sourceName, http.StatusBadRequest)
	} else {
		jsonError(w, err.Error(), http.StatusInternalServerError)
	}
}

// writeSampledOrError converts a hook-cancelled error to the correct HTTP response. A drop
// (hooks.ErrDropped, such as sampling) → 202; everything else → 400. The client reports drops
// without an error, so this only guards against one that still carries it.
// Returns true if the handler should stop (response already written).
func writeSampledOrError(w http.ResponseWriter, err error, errCtx string) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, hooks.ErrDropped) {
		w.WriteHeader(http.StatusAccepted)
		return true
	}
	jsonError(w, errCtx+err.Error(), http.StatusBadRequest)
	return true
}

func (s *Server) handleTrack(w http.ResponseWriter, r *http.Request) {
	var req TrackRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	enrichFromRequest(&req.Context, r)
	if req.Source == "" || req.EventName == "" {
		jsonError(w, "source and event_name are required", http.StatusBadRequest)
		return
	}

	c, done, err := s.clientForSource(r.Context(), req.Source)
	if err != nil {
		sourceErrResponse(w, req.Source, err)
		return
	}
	defer done()

	err = c.Track(r.Context(), analytics.Event{
		Name:       req.EventName,
		Properties: req.Properties,
	}, append([]analytics.TrackOption{analytics.WithMessageID(req.MessageID), analytics.WithTimestamp(req.Timestamp), analytics.WithContextOverride(analytics.AnalyticsContext{
		UserID:      req.Context.UserID,
		AnonymousID: req.Context.AnonymousID,
		Attributes:  req.Context.Attributes,
	})}, s.specOptions(req.EventName)...)...)
	s.warnUnknownEvent(r.Context(), req.Source, req.EventName)
	if writeSampledOrError(w, err, "") {
		return
	}

	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleIdentify(w http.ResponseWriter, r *http.Request) {
	var req IdentifyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	enrichFromRequest(&req.Context, r)
	if req.Source == "" {
		jsonError(w, "source is required", http.StatusBadRequest)
		return
	}

	c, done, err := s.clientForSource(r.Context(), req.Source)
	if err != nil {
		sourceErrResponse(w, req.Source, err)
		return
	}
	defer done()

	err = c.Identify(r.Context(), req.UserID, req.Traits,
		analytics.WithMessageID(req.MessageID),
		analytics.WithTimestamp(req.Timestamp),
		analytics.WithContextOverride(analytics.AnalyticsContext{
			UserID:      req.Context.UserID,
			AnonymousID: req.Context.AnonymousID,
			Attributes:  req.Context.Attributes,
		}))
	if writeSampledOrError(w, err, "") {
		return
	}

	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleGroup(w http.ResponseWriter, r *http.Request) {
	var req GroupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	enrichFromRequest(&req.Context, r)
	if req.Source == "" {
		jsonError(w, "source is required", http.StatusBadRequest)
		return
	}

	c, done, err := s.clientForSource(r.Context(), req.Source)
	if err != nil {
		sourceErrResponse(w, req.Source, err)
		return
	}
	defer done()

	err = c.Group(r.Context(), req.GroupID, req.Traits,
		analytics.WithMessageID(req.MessageID),
		analytics.WithTimestamp(req.Timestamp),
		analytics.WithContextOverride(analytics.AnalyticsContext{
			UserID:      req.Context.UserID,
			AnonymousID: req.Context.AnonymousID,
			Attributes:  req.Context.Attributes,
		}))
	if writeSampledOrError(w, err, "") {
		return
	}

	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request) {
	var req PageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	enrichFromRequest(&req.Context, r)
	if req.Source == "" || req.Name == "" {
		jsonError(w, "source and name are required", http.StatusBadRequest)
		return
	}

	c, done, err := s.clientForSource(r.Context(), req.Source)
	if err != nil {
		sourceErrResponse(w, req.Source, err)
		return
	}
	defer done()

	err = c.Page(r.Context(), req.Name, req.Properties,
		analytics.WithMessageID(req.MessageID),
		analytics.WithTimestamp(req.Timestamp),
		analytics.WithContextOverride(analytics.AnalyticsContext{
			UserID:      req.Context.UserID,
			AnonymousID: req.Context.AnonymousID,
			Attributes:  req.Context.Attributes,
		}))
	if writeSampledOrError(w, err, "") {
		return
	}

	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleAlias(w http.ResponseWriter, r *http.Request) {
	var req AliasRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	enrichFromRequest(&req.Context, r)
	if req.Source == "" {
		jsonError(w, "source is required", http.StatusBadRequest)
		return
	}

	c, done, err := s.clientForSource(r.Context(), req.Source)
	if err != nil {
		sourceErrResponse(w, req.Source, err)
		return
	}
	defer done()

	err = c.Alias(r.Context(), req.UserID, req.PreviousID,
		analytics.WithMessageID(req.MessageID),
		analytics.WithTimestamp(req.Timestamp),
		analytics.WithContextOverride(analytics.AnalyticsContext{
			UserID:      req.Context.UserID,
			AnonymousID: req.Context.AnonymousID,
			Attributes:  req.Context.Attributes,
		}))
	if writeSampledOrError(w, err, "") {
		return
	}

	w.WriteHeader(http.StatusAccepted)
}

// handleBatch relays every event it can. One bad event doesn't hold up the others: the answer
// is 202 all the same, and names the events that were rejected. Only a batch that can't be
// read, or that has an unknown type in it, is refused as a whole, before anything is sent.
func (s *Server) handleBatch(w http.ResponseWriter, r *http.Request) {
	var req BatchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	enrichFromRequest(&req.Context, r)
	if req.Source == "" {
		jsonError(w, "source is required", http.StatusBadRequest)
		return
	}
	for i, item := range req.Events {
		switch item.Type {
		case "track", "identify", "group", "page", "alias":
		default:
			jsonError(w, fmt.Sprintf("events[%d]: unknown type %q", i, item.Type), http.StatusBadRequest)
			return
		}
	}

	c, done, err := s.clientForSource(r.Context(), req.Source)
	if err != nil {
		sourceErrResponse(w, req.Source, err)
		return
	}
	defer done()

	var rejected []BatchRejection
	for i, item := range req.Events {
		err := s.relayBatchItem(r.Context(), c, &req, item)
		if err == nil || errors.Is(err, hooks.ErrDropped) {
			continue
		}
		rejected = append(rejected, BatchRejection{Index: i, Error: err.Error()})
	}
	if len(rejected) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	slog.WarnContext(r.Context(), "relay rejected events of a batch",
		"source", req.Source, "rejected", len(rejected), "events", len(req.Events),
		"first_error", rejected[0].Error)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(BatchResponse{Rejected: rejected}) //nolint:errcheck // response write errors are not actionable from a handler
}

// relayBatchItem sends one event of a batch, whose type is a known one.
func (s *Server) relayBatchItem(ctx context.Context, c *analytics.Client, req *BatchRequest, item BatchItem) error {
	ec := mergeEventContext(req.Context, item.Context)
	ctxOpt := analytics.WithContextOverride(analytics.AnalyticsContext{
		UserID:      ec.UserID,
		AnonymousID: ec.AnonymousID,
		Attributes:  ec.Attributes,
	})
	at := analytics.WithTimestamp(item.Timestamp)
	id := analytics.WithMessageID(item.MessageID)

	switch item.Type {
	case "track":
		if item.EventName == "" {
			return errors.New("event_name is required")
		}
		err := c.Track(ctx, analytics.Event{Name: item.EventName, Properties: item.Properties},
			append([]analytics.TrackOption{ctxOpt, at, id}, s.specOptions(item.EventName)...)...)
		s.warnUnknownEvent(ctx, req.Source, item.EventName)
		return err
	case "identify":
		return c.Identify(ctx, item.UserID, item.Traits, ctxOpt, at, id)
	case "group":
		return c.Group(ctx, item.GroupID, item.Traits, ctxOpt, at, id)
	case "page":
		if item.Name == "" {
			return errors.New("name is required")
		}
		return c.Page(ctx, item.Name, item.Properties, ctxOpt, at, id)
	default: // alias
		return c.Alias(ctx, item.UserID, item.PreviousID, ctxOpt, at, id)
	}
}

func (s *Server) handleFlush(w http.ResponseWriter, r *http.Request) {
	var req FlushRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}

	if req.Source != "" {
		c, done, err := s.clientForSource(r.Context(), req.Source)
		if err != nil {
			sourceErrResponse(w, req.Source, err)
			return
		}
		defer done()
		if err := c.Flush(r.Context()); err != nil {
			jsonError(w, err.Error(), http.StatusInternalServerError)
			return
		}
	} else {
		s.clientsMu.RLock()
		clients := make([]*relayClient, 0, len(s.clients))
		for _, c := range s.clients {
			c.inUse.Add(1)
			clients = append(clients, c)
		}
		s.clientsMu.RUnlock()
		defer func() {
			for _, c := range clients {
				c.inUse.Done()
			}
		}()

		for _, c := range clients {
			if err := c.Flush(r.Context()); err != nil {
				jsonError(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
	}

	w.WriteHeader(http.StatusAccepted)
}
