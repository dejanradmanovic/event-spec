package generichttp

import (
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
)

// wireEvent is one event as the HTTP contract defines it. Fields an operation doesn't
// have are left out.
type wireEvent struct {
	Type        string  `json:"type"`
	MessageID   string  `json:"message_id,omitempty"`
	Timestamp   string  `json:"timestamp"`
	EventName   string  `json:"event_name,omitempty"`
	Name        *string `json:"name,omitempty"`
	UserID      string  `json:"user_id,omitempty"`
	AnonymousID string  `json:"anonymous_id,omitempty"`
	GroupID     string  `json:"group_id,omitempty"`
	PreviousID  string  `json:"previous_id,omitempty"`
	// Properties and Traits are any so that omitempty leaves them out only when unset:
	// an operation that has them always sends an object, {} when empty.
	Properties any            `json:"properties,omitempty"`
	Traits     any            `json:"traits,omitempty"`
	Context    map[string]any `json:"context"`
}

type wireBatch struct {
	Batch []wireEvent `json:"batch"`
}

// timestamp formats t in UTC with millisecond precision, as 2026-01-01T12:00:00.123Z.
func timestamp(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// object returns m, or an empty map when m is nil, so the field is always a JSON object.
func object(m map[string]any) any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func mapMessage(msg provider.QueuedMessage) wireEvent {
	switch msg.Op {
	case opIdentify:
		m := msg.Identify
		return wireEvent{
			Type: opIdentify, MessageID: m.MessageID, Timestamp: timestamp(m.Timestamp),
			UserID: m.UserID, AnonymousID: m.AnonymousID, Traits: object(m.Traits),
			Context: mapContext(m.MessageContext),
		}
	case opGroup:
		m := msg.Group
		return wireEvent{
			Type: opGroup, MessageID: m.MessageID, Timestamp: timestamp(m.Timestamp),
			UserID: m.UserID, AnonymousID: m.AnonymousID, GroupID: m.GroupID, Traits: object(m.Traits),
			Context: mapContext(m.MessageContext),
		}
	case opPage:
		m := msg.Page
		name := m.Name
		return wireEvent{
			Type: opPage, MessageID: m.MessageID, Timestamp: timestamp(m.Timestamp),
			Name: &name, UserID: m.UserID, AnonymousID: m.AnonymousID, Properties: object(m.Properties),
			Context: mapContext(m.MessageContext),
		}
	case opAlias:
		m := msg.Alias
		return wireEvent{
			Type: opAlias, MessageID: m.MessageID, Timestamp: timestamp(m.Timestamp),
			UserID: m.UserID, PreviousID: m.PreviousID,
			Context: mapContext(m.MessageContext),
		}
	default:
		m := msg.Track
		return wireEvent{
			Type: opTrack, MessageID: m.MessageID, Timestamp: timestamp(m.Timestamp),
			EventName: m.EventName, UserID: m.UserID, AnonymousID: m.AnonymousID,
			Properties: object(m.Properties), Context: mapContext(m.MessageContext),
		}
	}
}

// mapContext flattens the message context into one object. Its standard fields keep
// their usual names (library, app, device, os, network, screen, locale, timezone,
// user_agent, ip); any other context property sits beside them under its own key, and a
// standard field wins over a property of the same name.
func mapContext(mc provider.MessageContext) map[string]any {
	out := make(map[string]any, len(mc.Extra)+10)
	for k, v := range mc.Extra {
		out[k] = v
	}
	for k, v := range map[string]map[string]any{
		"library": mc.Library, "app": mc.App, "device": mc.Device,
		"os": mc.OS, "network": mc.Network, "screen": mc.Screen,
	} {
		if len(v) > 0 {
			out[k] = v
		}
	}
	for k, v := range map[string]string{
		"locale": mc.Locale, "timezone": mc.Timezone, "user_agent": mc.UserAgent, "ip": mc.IPAddress,
	} {
		if v != "" {
			out[k] = v
		}
	}
	return out
}
