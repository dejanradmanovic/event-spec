package segment

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
)

// message is one Segment message, with Segment's camelCase keys. Properties and Traits
// are set, to an object, only for the calls that carry them; the other optional fields
// are left out when empty.
type message struct {
	Type        string         `json:"type"`
	MessageID   string         `json:"messageId"`
	Timestamp   string         `json:"timestamp"`
	UserID      string         `json:"userId,omitempty"`
	AnonymousID string         `json:"anonymousId,omitempty"`
	Event       string         `json:"event,omitempty"`
	Name        string         `json:"name,omitempty"`
	GroupID     string         `json:"groupId,omitempty"`
	PreviousID  string         `json:"previousId,omitempty"`
	Properties  any            `json:"properties,omitempty"`
	Traits      any            `json:"traits,omitempty"`
	Context     map[string]any `json:"context"`
}

// batchBody is a /v1/batch request. Segment corrects each message's timestamp for the
// sender's clock skew from sentAt.
type batchBody struct {
	Batch  []json.RawMessage `json:"batch"`
	SentAt string            `json:"sentAt"`
}

// timeFormat is ISO 8601 in UTC with milliseconds.
const timeFormat = "2006-01-02T15:04:05.000Z"

func timestamp(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.UTC().Format(timeFormat)
}

// mapMessage converts a queued call to a Segment message.
func mapMessage(msg provider.QueuedMessage) message {
	switch msg.Op {
	case "identify":
		m := msg.Identify
		return message{
			Type: "identify", MessageID: messageID(m.MessageID), Timestamp: timestamp(m.Timestamp),
			UserID: m.UserID, AnonymousID: m.AnonymousID,
			Traits: object(m.Traits), Context: contextObject(m.MessageContext),
		}
	case "group":
		m := msg.Group
		return message{
			Type: "group", MessageID: messageID(m.MessageID), Timestamp: timestamp(m.Timestamp),
			UserID: m.UserID, AnonymousID: m.AnonymousID, GroupID: m.GroupID,
			Traits: object(m.Traits), Context: contextObject(m.MessageContext),
		}
	case "page":
		m := msg.Page
		return message{
			Type: "page", MessageID: messageID(m.MessageID), Timestamp: timestamp(m.Timestamp),
			UserID: m.UserID, AnonymousID: m.AnonymousID, Name: m.Name,
			Properties: object(m.Properties), Context: contextObject(m.MessageContext),
		}
	case "alias":
		m := msg.Alias
		return message{
			Type: "alias", MessageID: messageID(m.MessageID), Timestamp: timestamp(m.Timestamp),
			UserID: m.UserID, PreviousID: m.PreviousID, Context: contextObject(m.MessageContext),
		}
	default:
		m := msg.Track
		return message{
			Type: "track", MessageID: messageID(m.MessageID), Timestamp: timestamp(m.Timestamp),
			UserID: m.UserID, AnonymousID: m.AnonymousID, Event: m.EventName,
			Properties: object(m.Properties), Context: contextObject(m.MessageContext),
		}
	}
}

// errNoID is returned for a call with neither a user ID nor an anonymous ID: Segment
// rejects a message without one.
var errNoID = errors.New("segment: the call has neither a user ID nor an anonymous ID")

// checkMessage reports a call Segment would reject for want of an ID.
func checkMessage(msg provider.QueuedMessage) error {
	switch msg.Op {
	case "identify":
		return needID(msg.Identify.UserID, msg.Identify.AnonymousID)
	case "group":
		if msg.Group.GroupID == "" {
			return errors.New("segment: group needs a group ID")
		}
		return needID(msg.Group.UserID, msg.Group.AnonymousID)
	case "page":
		return needID(msg.Page.UserID, msg.Page.AnonymousID)
	case "alias":
		if msg.Alias.UserID == "" || msg.Alias.PreviousID == "" {
			return errors.New("segment: alias needs a user ID and a previous ID")
		}
	default:
		return needID(msg.Track.UserID, msg.Track.AnonymousID)
	}
	return nil
}

func needID(userID, anonymousID string) error {
	if userID == "" && anonymousID == "" {
		return errNoID
	}
	return nil
}

// contextObject is the call's context in Segment's context object, whose keys and
// sub-keys are the ones the runtime collects: library, app, device, os, network and
// screen as they are, then locale, timezone, userAgent and ip, then the call's extra
// attributes, which don't replace a key already set.
func contextObject(mc provider.MessageContext) map[string]any {
	out := map[string]any{}
	for _, f := range []struct {
		key string
		v   map[string]any
	}{
		{"library", mc.Library}, {"app", mc.App}, {"device", mc.Device},
		{"os", mc.OS}, {"network", mc.Network}, {"screen", mc.Screen},
	} {
		if len(f.v) > 0 {
			out[f.key] = f.v
		}
	}
	for _, f := range []struct{ key, v string }{
		{"locale", mc.Locale}, {"timezone", mc.Timezone},
		{"userAgent", mc.UserAgent}, {"ip", mc.IPAddress},
	} {
		if f.v != "" {
			out[f.key] = f.v
		}
	}
	for k, v := range mc.Extra {
		if _, set := out[k]; !set {
			out[k] = v
		}
	}
	return out
}

// object returns m, or an empty map for nil, so it is written as {} and not null.
func object(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// messageID returns the ID Segment deduplicates the message by: the call's message ID,
// or a random UUID for a call without one.
func messageID(id string) string {
	if id != "" {
		return id
	}
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// encode writes v as compact JSON without escaping <, > and &.
func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("segment: encode: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
