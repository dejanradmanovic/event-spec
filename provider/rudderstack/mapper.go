package rudderstack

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

// message is one RudderStack message, in the Segment-compatible shape RudderStack takes.
// As RudderStack's own SDKs do, it carries the call's time as originalTimestamp and the
// send time as sentAt, from which RudderStack corrects the time for the sender's clock
// skew; it sets no timestamp, which RudderStack would keep as sent. Properties and Traits
// are set, to an object, only for the calls that carry them; the other optional fields are
// left out when empty.
type message struct {
	Type              string         `json:"type"`
	MessageID         string         `json:"messageId"`
	Channel           string         `json:"channel"`
	OriginalTimestamp string         `json:"originalTimestamp"`
	SentAt            string         `json:"sentAt"`
	UserID            string         `json:"userId,omitempty"`
	AnonymousID       string         `json:"anonymousId,omitempty"`
	Event             string         `json:"event,omitempty"`
	Name              string         `json:"name,omitempty"`
	GroupID           string         `json:"groupId,omitempty"`
	PreviousID        string         `json:"previousId,omitempty"`
	Properties        any            `json:"properties,omitempty"`
	Traits            any            `json:"traits,omitempty"`
	Context           map[string]any `json:"context"`
}

// batchBody is a /v1/batch request.
type batchBody struct {
	Batch []json.RawMessage `json:"batch"`
}

// timeFormat is ISO 8601 in UTC with milliseconds.
const timeFormat = "2006-01-02T15:04:05.000Z"

func timestamp(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.UTC().Format(timeFormat)
}

// mapMessage converts a queued call to a RudderStack message sent at sentAt.
func mapMessage(msg provider.QueuedMessage, channel, sentAt string) message {
	m := message{Type: msg.Op, Channel: channel, SentAt: sentAt}
	switch msg.Op {
	case "identify":
		c := msg.Identify
		m.MessageID, m.OriginalTimestamp = messageID(c.MessageID), timestamp(c.Timestamp)
		m.UserID, m.AnonymousID = c.UserID, c.AnonymousID
		m.Traits, m.Context = object(c.Traits), contextObject(c.MessageContext)
	case "group":
		c := msg.Group
		m.MessageID, m.OriginalTimestamp = messageID(c.MessageID), timestamp(c.Timestamp)
		m.UserID, m.AnonymousID, m.GroupID = c.UserID, c.AnonymousID, c.GroupID
		m.Traits, m.Context = object(c.Traits), contextObject(c.MessageContext)
	case "page":
		c := msg.Page
		m.MessageID, m.OriginalTimestamp = messageID(c.MessageID), timestamp(c.Timestamp)
		m.UserID, m.AnonymousID, m.Name = c.UserID, c.AnonymousID, c.Name
		m.Properties, m.Context = object(c.Properties), contextObject(c.MessageContext)
	case "alias":
		c := msg.Alias
		m.MessageID, m.OriginalTimestamp = messageID(c.MessageID), timestamp(c.Timestamp)
		m.UserID, m.PreviousID = c.UserID, c.PreviousID
		m.Context = contextObject(c.MessageContext)
	default:
		c := msg.Track
		m.Type = "track"
		m.MessageID, m.OriginalTimestamp = messageID(c.MessageID), timestamp(c.Timestamp)
		m.UserID, m.AnonymousID, m.Event = c.UserID, c.AnonymousID, c.EventName
		m.Properties, m.Context = object(c.Properties), contextObject(c.MessageContext)
	}
	return m
}

// errNoID is returned for a call with neither a user ID nor an anonymous ID: RudderStack
// rejects a batch holding a message without one.
var errNoID = errors.New("rudderstack: the call has neither a user ID nor an anonymous ID")

// checkMessage reports a call RudderStack would reject for want of an ID.
func checkMessage(msg provider.QueuedMessage) error {
	switch msg.Op {
	case "identify":
		return needID(msg.Identify.UserID, msg.Identify.AnonymousID)
	case "group":
		if msg.Group.GroupID == "" {
			return errors.New("rudderstack: group needs a group ID")
		}
		return needID(msg.Group.UserID, msg.Group.AnonymousID)
	case "page":
		return needID(msg.Page.UserID, msg.Page.AnonymousID)
	case "alias":
		if msg.Alias.UserID == "" || msg.Alias.PreviousID == "" {
			return errors.New("rudderstack: alias needs a user ID and a previous ID")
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

// contextObject is the call's context in RudderStack's context object, whose keys and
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

// messageID returns the call's message ID, or a random UUID for a call without one.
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
		return nil, fmt.Errorf("rudderstack: encode: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
