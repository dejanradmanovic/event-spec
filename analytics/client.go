package analytics

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/provider"
)

// Client is the primary API surface for sending analytics events.
// Create one with NewClient; use the package-level functions for the global singleton.
type Client struct {
	mu         sync.RWMutex
	providers  []provider.Provider
	names      []string            // destination name per provider; "" means Metadata().Name
	hooks      []hooks.Hook        // client-level hooks (run after global api-hooks)
	clientCtx  AnalyticsContext    // level-3 context
	txCtx      *TransactionContext // level-2 context (set by WithTransaction)
	allowDraft bool                // when true, draft events reach real providers
	logger     *slog.Logger        // nil means slog.Default()
	warned     *destinationWarnings
}

// destinationWarnings records the destination names a client has warned about, so each is
// reported once. A client and its transactions share it.
type destinationWarnings struct {
	mu   sync.Mutex
	seen map[string]bool
}

// first reports whether name hasn't been warned about yet, and records it.
func (w *destinationWarnings) first(name string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.seen[name] {
		return false
	}
	if w.seen == nil {
		w.seen = map[string]bool{}
	}
	w.seen[name] = true
	return true
}

// AddProvider appends providers to this client's provider list. Each is matched against
// an event's destinations by its type name, Metadata().Name; use AddNamedProvider to give
// it another name.
func (c *Client) AddProvider(p ...provider.Provider) {
	c.mu.Lock()
	c.addProviders("", p)
	c.mu.Unlock()
}

// AddNamedProvider appends a provider under a destination name. An event whose spec lists
// destinations is sent only to the providers named in that list, so two providers of the
// same type can be told apart. An empty name means the provider's type name.
func (c *Client) AddNamedProvider(name string, p provider.Provider) {
	c.mu.Lock()
	c.addProviders(name, []provider.Provider{p})
	c.mu.Unlock()
}

// addProviders appends ps under name. The caller holds c.mu.
func (c *Client) addProviders(name string, ps []provider.Provider) {
	for len(c.names) < len(c.providers) {
		c.names = append(c.names, "")
	}
	for _, p := range ps {
		c.providers = append(c.providers, p)
		c.names = append(c.names, name)
	}
}

// destinationName is the name provider i is matched by. The caller holds c.mu.
func (c *Client) destinationName(i int) string {
	if i < len(c.names) && c.names[i] != "" {
		return c.names[i]
	}
	return c.providers[i].Metadata().Name
}

// SetContext updates the client-level AnalyticsContext (level 3).
func (c *Client) SetContext(ctx AnalyticsContext) {
	c.mu.Lock()
	c.clientCtx = ctx
	c.mu.Unlock()
}

// WithTransaction returns a shallow-cloned Client with txCtx stored at level 2.
// Use this when you need to bind a per-request identity without HTTP middleware.
func (c *Client) WithTransaction(txCtx TransactionContext) *Client {
	c.mu.RLock()
	clone := &Client{
		providers:  c.providers,
		names:      c.names,
		hooks:      c.hooks,
		clientCtx:  c.clientCtx,
		allowDraft: c.allowDraft,
		logger:     c.logger,
		warned:     c.warned,
		txCtx:      &txCtx,
	}
	c.mu.RUnlock()
	return clone
}

// Track dispatches a track event to all configured providers.
// Returns a non-nil error only for pre-dispatch failures (hook cancelled the event).
// Post-dispatch per-provider failures are accessible via TrackDetailed.
func (c *Client) Track(ctx context.Context, event Event, opts ...TrackOption) error {
	_, err := c.TrackDetailed(ctx, event, opts...)
	return err
}

// TrackDetailed dispatches a track event and returns full per-provider outcomes.
func (c *Client) TrackDetailed(ctx context.Context, event Event, opts ...TrackOption) (DispatchResult, error) {
	return c.dispatchAll(ctx, "track", event.Name, event.Status, "", event.Properties,
		func(ctx context.Context, p provider.Provider, msgID string, ts time.Time, env *hooks.EventEnvelope) error {
			return p.Track(ctx, provider.TrackMessage{
				MessageID:      msgID,
				Timestamp:      ts,
				EventName:      env.EventName,
				Properties:     env.Properties,
				UserID:         env.Context.UserID,
				AnonymousID:    env.Context.AnonymousID,
				MessageContext: buildMessageContext(env.Context),
			})
		}, opts)
}

// Identify sends an identify call to all configured providers.
func (c *Client) Identify(ctx context.Context, userID string, traits map[string]any, opts ...TrackOption) error {
	_, err := c.dispatchAll(ctx, "identify", "$identify", "", userID, traits,
		func(ctx context.Context, p provider.Provider, msgID string, ts time.Time, env *hooks.EventEnvelope) error {
			uid := userID
			if env.Context.UserID != "" {
				uid = env.Context.UserID
			}
			return p.Identify(ctx, provider.IdentifyMessage{
				MessageID:      msgID,
				Timestamp:      ts,
				UserID:         uid,
				AnonymousID:    env.Context.AnonymousID,
				Traits:         env.Properties,
				MessageContext: buildMessageContext(env.Context),
			})
		}, opts)
	return err
}

// Group sends a group call to all configured providers.
func (c *Client) Group(ctx context.Context, groupID string, traits map[string]any, opts ...TrackOption) error {
	props := make(map[string]any, len(traits)+1)
	for k, v := range traits {
		props[k] = v
	}
	props["group_id"] = groupID
	_, err := c.dispatchAll(ctx, "group", "$group", "", "", props,
		func(ctx context.Context, p provider.Provider, msgID string, ts time.Time, env *hooks.EventEnvelope) error {
			gid := groupID
			if v, ok := env.Properties["group_id"]; ok {
				gid = fmt.Sprintf("%v", v)
			}
			return p.Group(ctx, provider.GroupMessage{
				MessageID:      msgID,
				Timestamp:      ts,
				UserID:         env.Context.UserID,
				AnonymousID:    env.Context.AnonymousID,
				GroupID:        gid,
				Traits:         env.Properties,
				MessageContext: buildMessageContext(env.Context),
			})
		}, opts)
	return err
}

// Page sends a page call to all configured providers.
func (c *Client) Page(ctx context.Context, name string, props map[string]any, opts ...TrackOption) error {
	p := make(map[string]any, len(props)+1)
	for k, v := range props {
		p[k] = v
	}
	p["name"] = name
	_, err := c.dispatchAll(ctx, "page", "$page", "", "", p,
		func(ctx context.Context, prov provider.Provider, msgID string, ts time.Time, env *hooks.EventEnvelope) error {
			pname := name
			if v, ok := env.Properties["name"]; ok {
				pname = fmt.Sprintf("%v", v)
			}
			return prov.Page(ctx, provider.PageMessage{
				MessageID:      msgID,
				Timestamp:      ts,
				UserID:         env.Context.UserID,
				AnonymousID:    env.Context.AnonymousID,
				Name:           pname,
				Properties:     env.Properties,
				MessageContext: buildMessageContext(env.Context),
			})
		}, opts)
	return err
}

// Alias sends an alias call to all configured providers.
func (c *Client) Alias(ctx context.Context, userID, previousID string, opts ...TrackOption) error {
	_, err := c.dispatchAll(ctx, "alias", "$alias", "", userID, nil,
		func(ctx context.Context, p provider.Provider, msgID string, ts time.Time, env *hooks.EventEnvelope) error {
			// The message keeps the explicit userID: it is the identity being aliased to.
			return p.Alias(ctx, provider.AliasMessage{
				MessageID:      msgID,
				Timestamp:      ts,
				UserID:         userID,
				PreviousID:     previousID,
				MessageContext: buildMessageContext(env.Context),
			})
		}, opts)
	return err
}

// Flush flushes all configured providers.
func (c *Client) Flush(ctx context.Context) error {
	c.mu.RLock()
	ps := make([]provider.Provider, len(c.providers))
	copy(ps, c.providers)
	c.mu.RUnlock()

	var errs []error
	for _, p := range ps {
		if err := p.Flush(ctx); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p.Metadata().Name, err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("flush: %v", errs)
	}
	return nil
}

// Shutdown sends what the configured providers still hold, and stops them. The client must not
// be used afterwards, nor another client that shares its providers.
func (c *Client) Shutdown(ctx context.Context) error {
	c.mu.RLock()
	ps := slices.Clone(c.providers)
	c.mu.RUnlock()

	var errs []error
	for _, p := range ps {
		if err := p.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p.Metadata().Name, err))
		}
	}
	return errors.Join(errs...)
}

// providerFn is the per-provider call executed concurrently during dispatch.
type providerFn func(ctx context.Context, p provider.Provider, msgID string, ts time.Time, env *hooks.EventEnvelope) error

// noopCallNotifier is implemented by providers that want to observe noop dispatches.
// Used by testutil.CaptureProvider to count noop calls in tests.
type noopCallNotifier interface {
	OnNoopCall()
}

// notifyNoopProviders calls OnNoopCall on any registered provider that opts in.
func (c *Client) notifyNoopProviders() {
	c.mu.RLock()
	ps := make([]provider.Provider, len(c.providers))
	copy(ps, c.providers)
	c.mu.RUnlock()
	for _, p := range ps {
		if n, ok := p.(noopCallNotifier); ok {
			n.OnNoopCall()
		}
	}
}

// dispatchAll is the core event-processing pipeline shared by Track, Identify, Group, Page, Alias.
//
// Processing order:
//  1. Merge 4-level AnalyticsContext chain
//  2. Run all Before hooks (api → client → provider, governance-first)
//  3. Dispatch concurrently to each provider via fn
//  4. Run After/Error/Finally per provider in reverse hook order
//  5. Run Complete once, in reverse hook order, for the hooks whose Before ran
//  6. Aggregate into DispatchResult
//
// A hooks.ContextHook can replace ctx for the rest of the call (BeforeContext) and for each
// provider (ProviderContext).
//
// identity is the user an Identify or Alias call names, empty for the other operations. When
// the merged context has no user ID it becomes the context's, so hooks see the identified
// user (user-ID hash sampling, the user ID a logging or tracing hook records). An ambient
// user ID is left as it is.
func (c *Client) dispatchAll(ctx context.Context, operation, eventName, eventStatus, identity string, properties map[string]any, fn providerFn, opts []TrackOption) (DispatchResult, error) {
	to := resolveOptions(opts)
	if eventStatus == "" {
		eventStatus = to.status
	}
	isDraft := eventStatus == EventStatusDraft
	if (to.noop || isDraft) && (!isDraft || !c.allowDraft) {
		c.notifyNoopProviders()
		return DispatchResult{}, nil
	}
	merged := c.mergeContextChain(ctx, to.contextOverride)
	if merged.UserID == "" {
		merged.UserID = identity
	}
	if to.contextProps != nil {
		kept := make(map[string]any, len(to.contextProps))
		for k, v := range merged.Attributes {
			if to.contextProps[k] {
				kept[k] = v
			}
		}
		merged.Attributes = kept
	}
	allHooks := c.collectAllHooks()

	// Run Before hooks — runs once, gates ALL providers.
	env := &hooks.EventEnvelope{
		EventName:  eventName,
		Properties: cloneProperties(properties),
		Context:    merged,
	}
	hc := hooks.HookContext{
		Operation: operation,
		EventName: eventName,
		Context:   merged,
		Message:   env,
	}
	for i, h := range allHooks {
		var result *hooks.EventEnvelope
		var err error
		if ch, ok := h.(hooks.ContextHook); ok {
			var next context.Context
			next, result, err = ch.BeforeContext(ctx, hc, to.hints)
			if next != nil {
				ctx = next
			}
		} else {
			result, err = h.Before(ctx, hc, to.hints)
		}
		if err != nil {
			complete(ctx, allHooks[:i+1], hc, err)
			if reason, dropped := hooks.DropReason(err); dropped {
				return DispatchResult{Dropped: true, DropReason: reason}, nil
			}
			return DispatchResult{}, err // hook cancelled the event
		}
		if result != nil {
			env = result
			hc.EventName = result.EventName
			hc.Context = result.Context
			hc.Message = result
		}
	}

	c.mu.RLock()
	ps := make([]provider.Provider, 0, len(c.providers))
	dests := make([]string, 0, len(c.providers))
	registered := map[string]bool{}
	for i, p := range c.providers {
		name := c.destinationName(i)
		registered[name] = true
		if to.destinations == nil || to.destinations[name] {
			ps = append(ps, p)
			dests = append(dests, name)
		}
	}
	c.mu.RUnlock()
	c.warnUnregistered(ctx, eventName, to.destinations, registered)

	if len(ps) == 0 {
		complete(ctx, allHooks, hc, nil)
		return DispatchResult{}, nil
	}
	if to.priority == PropertyPriorityContextWins || to.priority == PropertyPriorityMerge {
		resolved := *env
		resolved.Properties = resolveCollisions(env.Properties, env.Context.Attributes, to.priority)
		env = &resolved
	}

	at := to.timestamp
	if at.IsZero() {
		at = time.Now()
	}

	// Concurrent per-provider dispatch.
	results := make([]ProviderResult, len(ps))
	var wg sync.WaitGroup

	for i, p := range ps {
		wg.Add(1)
		go func(i int, p provider.Provider) {
			defer wg.Done()

			pName := p.Metadata().Name
			provHC := hc
			provHC.Provider = pName
			pctx := ctx
			for _, h := range allHooks {
				if ch, ok := h.(hooks.ContextHook); ok {
					if next := ch.ProviderContext(pctx, provHC); next != nil {
						pctx = next
					}
				}
			}

			start := time.Now()
			msgID := to.messageID
			if msgID == "" {
				msgID = generateMessageID()
			}
			callErr := fn(pctx, p, msgID, at, applyOverride(env, operation, to.overrides, dests[i], pName))
			latency := time.Since(start)

			state := StateDelivered
			if callErr != nil {
				state = StateFailed
			}
			results[i] = ProviderResult{
				ProviderName: pName,
				State:        state,
				Error:        callErr,
				Latency:      latency,
			}

			// After/Error/Finally fire per provider in reverse hook order.
			hookResult := hooks.HookResult{Delivered: callErr == nil, Error: callErr}

			if callErr != nil {
				for j := len(allHooks) - 1; j >= 0; j-- {
					allHooks[j].Error(pctx, provHC, callErr, to.hints)
				}
			} else {
				for j := len(allHooks) - 1; j >= 0; j-- {
					_ = allHooks[j].After(pctx, provHC, hookResult, to.hints)
				}
			}
			for j := len(allHooks) - 1; j >= 0; j-- {
				allHooks[j].Finally(pctx, provHC, hookResult, to.hints)
			}
		}(i, p)
	}
	wg.Wait()
	complete(ctx, allHooks, hc, nil)

	var success, failed []ProviderResult
	for _, r := range results {
		if r.Error == nil {
			success = append(success, r)
		} else {
			failed = append(failed, r)
		}
	}
	return DispatchResult{
		Success:        success,
		Failed:         failed,
		PartialSuccess: len(success) > 0,
	}, nil
}

// applyOverride returns the envelope a provider gets under the override for its destination
// name, else for its type name. Without one it returns env itself. A renamed property
// replaces one the event sends under the new name. A property_map key with a dot is a path
// into an object property: that field moves to a top-level property of the new name, and
// an object the move leaves empty is removed. env and its properties are not changed.
func applyOverride(env *hooks.EventEnvelope, operation string, overrides map[string]ProviderOverride, dest, typeName string) *hooks.EventEnvelope {
	o, ok := overrides[dest]
	if !ok {
		o, ok = overrides[typeName]
	}
	if !ok {
		return env
	}
	out := *env
	if o.EventName != "" && operation == "track" {
		out.EventName = o.EventName
	}
	if len(o.PropertyMap) > 0 && env.Properties != nil {
		out.Properties = renameProperties(env.Properties, o.PropertyMap)
	}
	return &out
}

// renameProperties applies a property_map to props: first the dotted paths, in sorted
// order, then the plain renames.
func renameProperties(props map[string]any, propertyMap map[string]string) map[string]any {
	work := make(map[string]any, len(props))
	for k, v := range props {
		work[k] = v
	}
	var paths []string
	for from := range propertyMap {
		if strings.Contains(from, ".") {
			paths = append(paths, from)
		}
	}
	sort.Strings(paths)
	moved := map[string]any{}
	for _, path := range paths {
		if v, found := takePath(work, strings.Split(path, ".")); found {
			moved[propertyMap[path]] = v
		}
	}

	out := make(map[string]any, len(work)+len(moved))
	for k, v := range work {
		if _, renamed := propertyMap[k]; !renamed {
			out[k] = v
		}
	}
	for k, v := range work {
		if to, renamed := propertyMap[k]; renamed {
			out[to] = v
		}
	}
	for k, v := range moved {
		out[k] = v
	}
	return out
}

// takePath removes the value at path from m and returns it. Each object on the path is
// copied before it is changed, so the caller's objects are not, and an object left empty
// is removed from its parent. It reports false, changing nothing, when an object on the
// path is missing or isn't a map[string]any, or the field isn't there.
func takePath(m map[string]any, path []string) (any, bool) {
	key := path[0]
	if len(path) == 1 {
		v, ok := m[key]
		if ok {
			delete(m, key)
		}
		return v, ok
	}
	child, ok := m[key].(map[string]any)
	if !ok {
		return nil, false
	}
	cp := make(map[string]any, len(child))
	for k, v := range child {
		cp[k] = v
	}
	v, found := takePath(cp, path[1:])
	if !found {
		return nil, false
	}
	if len(cp) == 0 {
		delete(m, key)
	} else {
		m[key] = cp
	}
	return v, true
}

// complete runs Complete, in reverse order, on the hooks in hs that implement hooks.CompleteHook.
func complete(ctx context.Context, hs []hooks.Hook, hc hooks.HookContext, err error) {
	for i := len(hs) - 1; i >= 0; i-- {
		if ch, ok := hs[i].(hooks.CompleteHook); ok {
			ch.Complete(ctx, hc, err)
		}
	}
}

// mergeContextChain applies the 4-level precedence chain:
// global (1) → transaction/context.Context (2) → WithTransaction (2b) → client (3) → invocation (4).
func (c *Client) mergeContextChain(ctx context.Context, invocationOverride *AnalyticsContext) AnalyticsContext {
	result := getGlobalContext() // level 1

	// Level 2a: transaction from context.Context (HTTP middleware path).
	if tx, ok := TransactionContextFrom(ctx); ok {
		result = Merge(result, AnalyticsContext{
			UserID:      tx.UserID,
			AnonymousID: tx.AnonymousID,
			Attributes:  tx.Attributes,
		})
	}

	// Level 2b: transaction from WithTransaction (explicit path).
	c.mu.RLock()
	txCtx := c.txCtx
	clientCtx := c.clientCtx
	c.mu.RUnlock()

	if txCtx != nil {
		result = Merge(result, AnalyticsContext{
			UserID:      txCtx.UserID,
			AnonymousID: txCtx.AnonymousID,
			Attributes:  txCtx.Attributes,
		})
	}

	result = Merge(result, clientCtx) // level 3

	if invocationOverride != nil {
		result = Merge(result, *invocationOverride) // level 4
	}
	return result
}

// collectAllHooks returns api-hooks + client-hooks + provider-hooks in governance-first order.
func (c *Client) collectAllHooks() []hooks.Hook {
	apiHooks := getGlobalHooks()

	c.mu.RLock()
	clientHooks := make([]hooks.Hook, len(c.hooks))
	copy(clientHooks, c.hooks)
	ps := c.providers
	c.mu.RUnlock()

	var provHooks []hooks.Hook
	for _, p := range ps {
		provHooks = append(provHooks, p.Hooks()...)
	}

	all := make([]hooks.Hook, 0, len(apiHooks)+len(clientHooks)+len(provHooks))
	all = append(all, apiHooks...)
	all = append(all, clientHooks...)
	all = append(all, provHooks...)
	return all
}

// resolveCollisions returns props with each key that is also a context attribute set to the
// value priority picks. props itself isn't changed.
func resolveCollisions(props, attrs map[string]any, priority string) map[string]any {
	var out map[string]any
	for k, ev := range props {
		cv, ok := attrs[k]
		if !ok {
			continue
		}
		if out == nil {
			out = cloneProperties(props)
		}
		if priority == PropertyPriorityContextWins {
			out[k] = cv
		} else {
			out[k] = deepMerge(cv, ev)
		}
	}
	if out == nil {
		return props
	}
	return out
}

// deepMerge merges two objects key by key, recursively, top winning on conflicts. When
// either isn't an object, top wins.
func deepMerge(base, top any) any {
	b, bok := base.(map[string]any)
	t, tok := top.(map[string]any)
	if !bok || !tok {
		return top
	}
	out := make(map[string]any, len(b)+len(t))
	for k, v := range b {
		out[k] = v
	}
	for k, v := range t {
		if bv, ok := out[k]; ok {
			out[k] = deepMerge(bv, v)
		} else {
			out[k] = v
		}
	}
	return out
}

// generateMessageID returns a UUID v4 string.
func generateMessageID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant bits
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// buildMessageContext converts the merged AnalyticsContext into a provider.MessageContext.
//
// String keys (ip_address/ip, user_agent, locale, timezone) are promoted to their typed
// scalar fields. Map keys (library, app, device, os, network, screen) are promoted to
// their typed map fields. Anything that does not match a known key, or that has the wrong
// value type for a known key, lands in Extra so arbitrary context_properties flow through.
func buildMessageContext(ctx AnalyticsContext) provider.MessageContext {
	if len(ctx.Attributes) == 0 {
		return provider.MessageContext{}
	}

	mc := provider.MessageContext{}
	extra := make(map[string]any, len(ctx.Attributes))

	for k, v := range ctx.Attributes {
		switch k {
		// Scalar string fields.
		case "ip_address", "ip":
			if s, ok := v.(string); ok {
				mc.IPAddress = s
			} else {
				extra[k] = v
			}
		case "user_agent":
			if s, ok := v.(string); ok {
				mc.UserAgent = s
			} else {
				extra[k] = v
			}
		case "locale":
			if s, ok := v.(string); ok {
				mc.Locale = s
			} else {
				extra[k] = v
			}
		case "timezone":
			if s, ok := v.(string); ok {
				mc.Timezone = s
			} else {
				extra[k] = v
			}

		// Structured map fields — set at SDK init to describe the environment.
		case "library":
			if m, ok := v.(map[string]any); ok {
				mc.Library = m
			} else {
				extra[k] = v
			}
		case "app":
			if m, ok := v.(map[string]any); ok {
				mc.App = m
			} else {
				extra[k] = v
			}
		case "device":
			if m, ok := v.(map[string]any); ok {
				mc.Device = m
			} else {
				extra[k] = v
			}
		case "os":
			if m, ok := v.(map[string]any); ok {
				mc.OS = m
			} else {
				extra[k] = v
			}
		case "network":
			if m, ok := v.(map[string]any); ok {
				mc.Network = m
			} else {
				extra[k] = v
			}
		case "screen":
			if m, ok := v.(map[string]any); ok {
				mc.Screen = m
			} else {
				extra[k] = v
			}

		default:
			extra[k] = v
		}
	}

	if len(extra) > 0 {
		mc.Extra = extra
	}
	return mc
}

// cloneProperties returns a shallow copy of properties, or nil when src is nil.
func cloneProperties(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// warnUnregistered logs a warning, once per name for the client, for each of a call's
// destinations that no provider is registered under: the event isn't sent there.
func (c *Client) warnUnregistered(ctx context.Context, eventName string, destinations, registered map[string]bool) {
	if len(destinations) == 0 || c.warned == nil {
		return
	}
	names := make([]string, 0, len(destinations))
	for name := range destinations {
		if !registered[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	logger := c.logger
	if logger == nil {
		logger = slog.Default()
	}
	for _, name := range names {
		if c.warned.first(name) {
			logger.WarnContext(ctx, "event-spec: no provider is registered under destination "+strconv.Quote(name)+
				"; events sent there are dropped", "event", eventName, "destination", name)
		}
	}
}
