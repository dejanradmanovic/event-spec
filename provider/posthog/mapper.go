package posthog

import (
	"bytes"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // UUID version 5 is defined with SHA-1; it isn't used for security.
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
)

// event is one PostHog event, in the field order PostHog's own SDKs write.
type event struct {
	Event      string         `json:"event"`
	UUID       string         `json:"uuid"`
	DistinctID string         `json:"distinct_id"`
	Timestamp  string         `json:"timestamp"`
	Properties map[string]any `json:"properties"`
}

// captureV1Body is a capture v1 request.
type captureV1Body struct {
	CreatedAt string  `json:"created_at"`
	Batch     []event `json:"batch"`
}

// batchBody is a legacy /batch/ request.
type batchBody struct {
	APIKey string  `json:"api_key"`
	Batch  []event `json:"batch"`
}

// errNoDistinctID is returned for a call with neither a user ID nor an anonymous ID:
// PostHog drops an event without a distinct_id.
var errNoDistinctID = errors.New("posthog: the call has neither a user ID nor an anonymous ID")

// timeFormat is RFC 3339 in UTC with milliseconds, as PostHog asks for.
const timeFormat = "2006-01-02T15:04:05.000Z"

func timestamp(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.UTC().Format(timeFormat)
}

func distinctID(userID, anonymousID string) string {
	if userID != "" {
		return userID
	}
	return anonymousID
}

// mapMessage converts a queued call to a PostHog event.
func mapMessage(msg provider.QueuedMessage, groupType string) event {
	switch msg.Op {
	case "identify":
		m := msg.Identify
		props := contextProperties(nil, m.MessageContext)
		props["$set"] = jsonObject(m.Traits)
		if m.UserID != "" && m.AnonymousID != "" && m.AnonymousID != m.UserID {
			// Merges the anonymous person into the identified one.
			props["$anon_distinct_id"] = m.AnonymousID
		}
		return event{"$identify", eventUUID(m.MessageID), distinctID(m.UserID, m.AnonymousID), timestamp(m.Timestamp), props}
	case "group":
		m := msg.Group
		props := contextProperties(nil, m.MessageContext)
		props["$group_type"] = groupType
		props["$group_key"] = m.GroupID
		props["$group_set"] = jsonObject(m.Traits)
		id := distinctID(m.UserID, m.AnonymousID)
		if id == "" {
			id = "$" + groupType + "_" + m.GroupID
		}
		return event{"$groupidentify", eventUUID(m.MessageID), id, timestamp(m.Timestamp), props}
	case "page":
		m := msg.Page
		props := contextProperties(m.Properties, m.MessageContext)
		if url, ok := m.Properties["url"].(string); ok && url != "" {
			setDefault(props, "$current_url", url)
		}
		if path, ok := m.Properties["path"].(string); ok && path != "" {
			setDefault(props, "$pathname", path)
		}
		if m.Name != "" {
			setDefault(props, "name", m.Name)
		}
		return event{"$pageview", eventUUID(m.MessageID), distinctID(m.UserID, m.AnonymousID), timestamp(m.Timestamp), props}
	case "alias":
		m := msg.Alias
		props := contextProperties(nil, m.MessageContext)
		props["alias"] = m.PreviousID
		return event{"$create_alias", eventUUID(m.MessageID), m.UserID, timestamp(m.Timestamp), props}
	default:
		m := msg.Track
		props := contextProperties(m.Properties, m.MessageContext)
		return event{m.EventName, eventUUID(m.MessageID), distinctID(m.UserID, m.AnonymousID), timestamp(m.Timestamp), props}
	}
}

// checkMessage reports a call PostHog would drop for want of an ID.
func checkMessage(msg provider.QueuedMessage) error {
	switch msg.Op {
	case "identify":
		if msg.Identify.UserID == "" {
			return errors.New("posthog: identify needs a user ID")
		}
	case "group":
		if msg.Group.GroupID == "" {
			return errors.New("posthog: group needs a group ID")
		}
	case "page":
		if distinctID(msg.Page.UserID, msg.Page.AnonymousID) == "" {
			return errNoDistinctID
		}
	case "alias":
		if msg.Alias.UserID == "" || msg.Alias.PreviousID == "" {
			return errors.New("posthog: alias needs a user ID and a previous ID")
		}
	default:
		if distinctID(msg.Track.UserID, msg.Track.AnonymousID) == "" {
			return errNoDistinctID
		}
	}
	return nil
}

// contextProperties copies props and adds the call's context as PostHog's standard
// properties, and its extra attributes as they are. A property the call sets keeps its
// value: the client has already resolved it by the event's property_priority.
func contextProperties(props map[string]any, mc provider.MessageContext) map[string]any {
	out := make(map[string]any, len(props)+8)
	for k, v := range props {
		out[k] = v
	}
	for _, f := range []struct {
		key string
		v   any
	}{
		{"$lib", mc.Library["name"]},
		{"$lib_version", mc.Library["version"]},
		{"$app_name", mc.App["name"]},
		{"$app_version", mc.App["version"]},
		{"$app_build", mc.App["build"]},
		{"$app_namespace", mc.App["namespace"]},
		{"$device_manufacturer", mc.Device["manufacturer"]},
		{"$device_model", mc.Device["model"]},
		{"$device_name", mc.Device["name"]},
		{"$device_type", mc.Device["type"]},
		{"$os_name", mc.OS["name"]},
		{"$os_version", mc.OS["version"]},
		{"$screen_width", mc.Screen["width"]},
		{"$screen_height", mc.Screen["height"]},
		{"$network_wifi", mc.Network["wifi"]},
		{"$network_cellular", mc.Network["cellular"]},
		{"$network_carrier", mc.Network["carrier"]},
		{"$locale", mc.Locale},
		{"$timezone", mc.Timezone},
		{"$raw_user_agent", mc.UserAgent},
		{"$ip", mc.IPAddress},
	} {
		if f.v == nil || f.v == "" {
			continue
		}
		setDefault(out, f.key, f.v)
	}
	for k, v := range mc.Extra {
		setDefault(out, k, v)
	}
	return out
}

func setDefault(m map[string]any, k string, v any) {
	if _, set := m[k]; !set {
		m[k] = v
	}
}

// jsonObject returns m, or an empty map for nil, so it is written as {} and not null.
func jsonObject(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// namespace is the UUID version 5 namespace for message IDs that aren't UUIDs: the RFC
// 9562 URL namespace.
var namespace = [16]byte{0x6b, 0xa7, 0xb8, 0x11, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}

// eventUUID returns the UUID PostHog deduplicates the event by. A message ID that is a
// UUID is used as is, in lowercase; any other is turned into a UUID version 5, so every
// SDK and every retry sends the same one. A call without a message ID gets a random UUID.
func eventUUID(messageID string) string {
	if messageID == "" {
		return newUUID()
	}
	if u, ok := parseUUID(messageID); ok {
		return u
	}
	h := sha1.New() //nolint:gosec // see the import
	h.Write(namespace[:])
	h.Write([]byte(messageID))
	var b [16]byte
	copy(b[:], h.Sum(nil))
	b[6] = b[6]&0x0f | 0x50
	b[8] = b[8]&0x3f | 0x80
	return formatUUID(b)
}

// parseUUID returns s in canonical lowercase form when it is a hyphenated UUID.
func parseUUID(s string) (string, bool) {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return "", false
	}
	if _, err := hex.DecodeString(strings.ReplaceAll(s, "-", "")); err != nil {
		return "", false
	}
	return strings.ToLower(s), true
}

// newUUID returns a random UUID version 4.
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return formatUUID(b)
}

func formatUUID(b [16]byte) string {
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// encode writes v as compact JSON without escaping <, > and &.
func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
