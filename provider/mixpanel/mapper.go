package mixpanel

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

// importEvent is one event for /track or /import.
type importEvent struct {
	Event      string         `json:"event"`
	Properties map[string]any `json:"properties"`
}

// profileSet sets properties on a user profile, through /engage.
type profileSet struct {
	Token      string         `json:"$token"`
	DistinctID string         `json:"$distinct_id"`
	Set        map[string]any `json:"$set"`
}

// profileUnion adds values to list properties of a user profile, through /engage.
type profileUnion struct {
	Token      string         `json:"$token"`
	DistinctID string         `json:"$distinct_id"`
	Union      map[string]any `json:"$union"`
}

// groupSet sets properties on a group profile, through /groups.
type groupSet struct {
	Token    string         `json:"$token"`
	GroupKey string         `json:"$group_key"`
	GroupID  string         `json:"$group_id"`
	Set      map[string]any `json:"$set"`
}

// mapped is a batch's calls, split by the API each goes to, each list in call order.
type mapped struct {
	events   []importEvent
	profiles []any // profileSet and profileUnion
	groups   []groupSet
}

// checkMessage reports a call Mixpanel would reject for want of an ID.
func checkMessage(msg provider.QueuedMessage) error {
	switch msg.Op {
	case "identify":
		if msg.Identify.UserID == "" {
			return errors.New("mixpanel: identify needs a user ID")
		}
	case "group":
		if msg.Group.GroupID == "" {
			return errors.New("mixpanel: group needs a group ID")
		}
	}
	return nil
}

// mapBatch converts queued calls to Mixpanel requests. For /track, each event carries
// the project token.
func mapBatch(batch []provider.QueuedMessage, token, groupKey string, api API) mapped {
	var out mapped
	for _, msg := range batch {
		switch msg.Op {
		case "identify":
			m := msg.Identify
			out.profiles = append(out.profiles, profileSet{token, m.UserID, jsonObject(m.Traits)})
		case "group":
			m := msg.Group
			out.groups = append(out.groups, groupSet{token, groupKey, m.GroupID, jsonObject(m.Traits)})
			if m.UserID != "" {
				// Makes the user a member of the group, as Mixpanel's own SDKs do.
				out.profiles = append(out.profiles, profileUnion{token, m.UserID, map[string]any{groupKey: []any{m.GroupID}}})
			}
		case "track":
			ev := trackEvent(msg.Track, api)
			if api == APITrack {
				ev.Properties["token"] = token
			}
			out.events = append(out.events, ev)
		}
	}
	return out
}

// trackEvent converts a track call to a Mixpanel event.
func trackEvent(m *provider.TrackMessage, api API) importEvent {
	props := contextProperties(m.Properties, m.MessageContext, api)
	t := m.Timestamp
	if t.IsZero() {
		t = time.Now()
	}
	distinct := m.UserID
	if distinct == "" {
		distinct = m.AnonymousID
	}
	props["time"] = t.UnixMilli()
	props["distinct_id"] = distinct
	props["$insert_id"] = insertID(m.MessageID)
	// Simplified ID Merge links the anonymous and the identified user through these.
	if m.UserID != "" {
		props["$user_id"] = m.UserID
	}
	if m.AnonymousID != "" {
		props["$device_id"] = m.AnonymousID
	}
	return importEvent{m.EventName, props}
}

// contextProperties copies props and adds the call's context as Mixpanel's default
// properties, and its extra attributes as they are. A property the call sets keeps its
// value: the client has already resolved it by the event's property_priority.
func contextProperties(props map[string]any, mc provider.MessageContext, api API) map[string]any {
	out := make(map[string]any, len(props)+8)
	for k, v := range props {
		out[k] = v
	}
	ip := any(mc.IPAddress)
	if mc.IPAddress == "" && api == APIImport {
		// Without one, /import would place the event at the sender's address: a server's.
		// /track places it at the request's address, which in a browser is the user's.
		ip = "0"
	}
	for _, f := range []struct {
		key string
		v   any
	}{
		{"mp_lib", mc.Library["name"]},
		{"$lib_version", mc.Library["version"]},
		{"$app_version_string", mc.App["version"]},
		{"$app_build_number", mc.App["build"]},
		{"$manufacturer", mc.Device["manufacturer"]},
		{"$model", mc.Device["model"]},
		{"$device", mc.Device["name"]},
		{"$os", mc.OS["name"]},
		{"$os_version", mc.OS["version"]},
		{"$screen_width", mc.Screen["width"]},
		{"$screen_height", mc.Screen["height"]},
		{"$wifi", mc.Network["wifi"]},
		{"$carrier", mc.Network["carrier"]},
		{"$mp_user_agent", mc.UserAgent},
		{"ip", ip},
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

// invalidIDs are the values Mixpanel rejects as an $insert_id.
var invalidIDs = map[string]bool{
	"anon": true, "anonymous": true, "nil": true, "none": true, "null": true, "n/a": true,
	"na": true, "undefined": true, "unknown": true, "<nil>": true, "0": true, "-1": true,
	"true": true, "false": true, "[]": true, "{}": true,
	"00000000-0000-0000-0000-000000000000": true,
}

// insertID returns the $insert_id Mixpanel deduplicates the event by. A message ID
// Mixpanel accepts, at most 36 letters, digits and dashes, is used as is; any other is
// turned into a UUID version 5, so every SDK and every retry sends the same one. A call
// without a message ID gets a random UUID.
func insertID(messageID string) string {
	if messageID == "" {
		return newUUID()
	}
	if validInsertID(messageID) {
		return messageID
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

func validInsertID(s string) bool {
	if len(s) > 36 || invalidIDs[strings.ToLower(s)] {
		return false
	}
	for _, c := range s {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// namespace is the UUID version 5 namespace for message IDs: the RFC 9562 URL namespace.
var namespace = [16]byte{0x6b, 0xa7, 0xb8, 0x11, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}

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
