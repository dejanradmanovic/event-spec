package ga4

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dejanradmanovic/event-spec/provider"
)

// Measurement Protocol limits. A call that breaks one fails when it is made, since GA4
// accepts such a request and drops the data without saying so.
const (
	// MaxEventsPerRequest is the most events one request may carry.
	MaxEventsPerRequest = 25
	// MaxParams is the most parameters one event may carry.
	MaxParams = 25
	// MaxUserProperties is the most user properties one request may carry.
	MaxUserProperties = 25
	// MaxRequestBytes bounds a request body: GA4 takes bodies under 130 kB.
	MaxRequestBytes = 130_000 - 1

	maxNameLen         = 40
	maxUserPropNameLen = 24
	maxUserPropValLen  = 36
)

// nameRe is the form of an event, parameter and user property name.
var nameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

// reservedEvents are the event names GA4 reserves.
var reservedEvents = map[string]bool{
	"ad_activeview": true, "ad_click": true, "ad_exposure": true, "ad_query": true,
	"ad_reward": true, "adunit_exposure": true, "app_clear_data": true, "app_exception": true,
	"app_install": true, "app_remove": true, "app_store_refund": true, "app_update": true,
	"app_upgrade": true, "dynamic_link_app_open": true, "dynamic_link_app_update": true,
	"dynamic_link_first_open": true, "error": true, "firebase_campaign": true,
	"firebase_in_app_message_action": true, "firebase_in_app_message_dismiss": true,
	"firebase_in_app_message_impression": true, "first_open": true, "first_visit": true,
	"notification_dismiss": true, "notification_foreground": true, "notification_open": true,
	"notification_receive": true, "notification_send": true, "os_update": true,
	"session_start": true, "user_engagement": true,
}

// appOnlyEvents are allowed only for app data streams.
var appOnlyEvents = map[string]bool{"ad_impression": true, "in_app_purchase": true, "screen_view": true}

// reservedParamPrefixes and reservedUserPropPrefixes are the prefixes GA4 reserves. A
// leading underscore is reserved too, which nameRe already rules out.
var (
	reservedParamPrefixes    = []string{"firebase_", "ga_", "google_"}
	reservedUserPropPrefixes = []string{"firebase_", "ga_", "google_"}
	reservedUserProps        = map[string]bool{
		"first_open_time": true, "first_visit_time": true, "last_deep_link_referrer": true,
		"user_id": true, "first_open_after_install": true,
	}
)

// request is one Measurement Protocol request body. The fields before Events are the same
// for every event in it, so events are batched by them.
type request struct {
	ClientID       string                  `json:"client_id,omitempty"`
	AppInstanceID  string                  `json:"app_instance_id,omitempty"`
	UserID         string                  `json:"user_id,omitempty"`
	IPOverride     string                  `json:"ip_override,omitempty"`
	UserProperties map[string]userProperty `json:"user_properties,omitempty"`
	Events         []json.RawMessage       `json:"events"`
}

type userProperty struct {
	Value any `json:"value"`
}

// event is one entry of a request's events.
type event struct {
	Name            string         `json:"name"`
	Params          map[string]any `json:"params,omitempty"`
	TimestampMicros int64          `json:"timestamp_micros"`
}

// mapped is a queued track or page call as GA4 gets it.
type mapped struct {
	head  request // without events or user properties
	event event
}

// mapCall converts a track or page call. web is whether the stream is a web data stream.
func mapCall(msg provider.QueuedMessage, web bool) (mapped, error) {
	var m mapped
	var anonymousID string
	var ctx provider.MessageContext
	switch msg.Op {
	case "page":
		c := msg.Page
		anonymousID, ctx = c.AnonymousID, c.MessageContext
		m.head.UserID = c.UserID
		m.event = event{Name: "page_view", TimestampMicros: micros(c.Timestamp)}
		// url, referrer and title are renamed, replacing a property of the new name.
		renames := map[string]string{"url": "page_location", "referrer": "page_referrer", "title": "page_title"}
		params := make(map[string]any, len(c.Properties)+1)
		for k, v := range c.Properties {
			if _, renamed := renames[k]; !renamed {
				params[k] = v
			}
		}
		for from, to := range renames {
			if v, ok := c.Properties[from]; ok {
				params[to] = v
			}
		}
		if c.Name != "" {
			params["page_title"] = c.Name
		}
		m.event.Params = params
	default:
		c := msg.Track
		anonymousID, ctx = c.AnonymousID, c.MessageContext
		m.head.UserID = c.UserID
		m.event = event{Name: c.EventName, Params: c.Properties, TimestampMicros: micros(c.Timestamp)}
		if err := checkEventName(c.EventName, web); err != nil {
			return m, err
		}
	}
	if anonymousID == "" {
		field := "client_id"
		if !web {
			field = "app_instance_id"
		}
		return m, fmt.Errorf("ga4: the %s call has no anonymous ID; GA4 needs one as the %s", msg.Op, field)
	}
	if web {
		m.head.ClientID = anonymousID
	} else {
		m.head.AppInstanceID = anonymousID
	}
	m.head.IPOverride = ctx.IPAddress
	params, err := checkParams(msg.Op, m.event.Params)
	if err != nil {
		return m, err
	}
	m.event.Params = params
	return m, nil
}

func checkEventName(name string, web bool) error {
	if err := checkName("event name", name, maxNameLen); err != nil {
		return err
	}
	if reservedEvents[name] {
		return fmt.Errorf("ga4: the event name %q is reserved by GA4", name)
	}
	if web && appOnlyEvents[name] {
		return fmt.Errorf("ga4: the event %q is only allowed for app data streams", name)
	}
	return nil
}

// checkName reports a name GA4 would drop: too long, or not a letter followed by letters,
// digits and underscores.
func checkName(what, name string, maxLen int) error {
	if len(name) > maxLen {
		return fmt.Errorf("ga4: the %s %q is %d characters; GA4 takes at most %d", what, name, len(name), maxLen)
	}
	if !nameRe.MatchString(name) {
		return fmt.Errorf("ga4: the %s %q must start with a letter and hold only letters, digits and underscores", what, name)
	}
	return nil
}

func reservedPrefix(name string, prefixes []string) string {
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return p
		}
	}
	return ""
}

// checkParams checks an event's parameters and returns them without the nil ones, which
// carry nothing.
func checkParams(op string, params map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(params))
	for _, k := range sortedKeys(params) {
		v := params[k]
		if v == nil {
			continue
		}
		if err := checkName("parameter name", k, maxNameLen); err != nil {
			return nil, err
		}
		if p := reservedPrefix(k, reservedParamPrefixes); p != "" || k == "firebase_conversion" {
			return nil, fmt.Errorf("ga4: the parameter name %q is reserved by GA4", k)
		}
		if k == "items" {
			items, err := checkItems(op, v)
			if err != nil {
				return nil, err
			}
			out[k] = items
			continue
		}
		if !scalar(v) {
			return nil, fmt.Errorf("ga4: the %s call's parameter %q is %s; GA4 takes strings, numbers and booleans, and an items array", op, k, kind(v))
		}
		out[k] = v
	}
	if len(out) > MaxParams {
		return nil, fmt.Errorf("ga4: the %s call has %d parameters; GA4 takes at most %d", op, len(out), MaxParams)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// checkItems checks an ecommerce items array: objects whose values are strings, numbers
// and booleans.
func checkItems(op string, v any) ([]map[string]any, error) {
	var list []any
	switch t := v.(type) {
	case []any:
		list = t
	case []map[string]any:
		for _, m := range t {
			list = append(list, m)
		}
	default:
		return nil, fmt.Errorf("ga4: the %s call's items parameter is %s; GA4 takes an array of objects", op, kind(v))
	}
	out := make([]map[string]any, 0, len(list))
	for i, it := range list {
		item, ok := it.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("ga4: the %s call's items[%d] is %s; GA4 takes an object", op, i, kind(it))
		}
		clean := make(map[string]any, len(item))
		for _, k := range sortedKeys(item) {
			iv := item[k]
			if iv == nil {
				continue
			}
			if err := checkName("item parameter name", k, maxNameLen); err != nil {
				return nil, err
			}
			if !scalar(iv) {
				return nil, fmt.Errorf("ga4: the %s call's items[%d].%s is %s; GA4 takes strings, numbers and booleans", op, i, k, kind(iv))
			}
			clean[k] = iv
		}
		out = append(out, clean)
	}
	return out, nil
}

// checkUserProperties checks identify traits as GA4 user properties and returns them
// without the nil ones.
func checkUserProperties(traits map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(traits))
	for _, k := range sortedKeys(traits) {
		v := traits[k]
		if v == nil {
			continue
		}
		if err := checkName("user property name", k, maxUserPropNameLen); err != nil {
			return nil, err
		}
		if reservedUserProps[k] || reservedPrefix(k, reservedUserPropPrefixes) != "" {
			return nil, fmt.Errorf("ga4: the user property name %q is reserved by GA4", k)
		}
		switch t := v.(type) {
		case string:
			if n := utf8.RuneCountInString(t); n > maxUserPropValLen {
				return nil, fmt.Errorf("ga4: the user property %q is %d characters; GA4 takes at most %d", k, n, maxUserPropValLen)
			}
		case bool:
			return nil, fmt.Errorf("ga4: the user property %q is a boolean; GA4 takes a string or a number", k)
		default:
			if !scalar(v) {
				return nil, fmt.Errorf("ga4: the user property %q is %s; GA4 takes a string or a number", k, kind(v))
			}
		}
		out[k] = v
	}
	return out, nil
}

// scalar reports whether v is a string, a boolean or a finite number.
func scalar(v any) bool {
	switch t := v.(type) {
	case string, bool, json.Number,
		int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	case float32:
		return !math.IsNaN(float64(t)) && !math.IsInf(float64(t), 0)
	case float64:
		return !math.IsNaN(t) && !math.IsInf(t, 0)
	}
	return false
}

func kind(v any) string {
	switch v.(type) {
	case map[string]any:
		return "an object"
	case []any:
		return "an array"
	case float32, float64:
		return "not a finite number"
	}
	return fmt.Sprintf("a %T", v)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func micros(t time.Time) int64 {
	if t.IsZero() {
		t = time.Now()
	}
	return t.UnixMicro()
}

// userPropertiesObject is a user property map in GA4's {"name": {"value": v}} form.
func userPropertiesObject(props map[string]any) map[string]userProperty {
	if len(props) == 0 {
		return nil
	}
	out := make(map[string]userProperty, len(props))
	for k, v := range props {
		out[k] = userProperty{Value: v}
	}
	return out
}

// encode writes v as compact JSON without escaping <, > and &.
func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("ga4: encode: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
