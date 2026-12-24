// Package shared holds types and helpers shared between registry/server and
// registry/server/ui. Neither package should duplicate these definitions;
// both import from here instead.
package shared

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// Role constants for API key authorisation.
const (
	RoleViewer    = "viewer"
	RolePublisher = "publisher"
	RoleAdmin     = "admin"
)

// Sha256Hex returns the lower-case hex-encoded SHA-256 hash of s.
func Sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// RoleLevel maps a role name to a numeric level used for >= comparisons.
// Unknown roles return 0 (same as viewer).
func RoleLevel(role string) int {
	switch role {
	case RoleAdmin:
		return 2
	case RolePublisher:
		return 1
	default:
		return 0
	}
}

// AuditFilter constrains an audit log query. Zero values mean no restriction.
type AuditFilter struct {
	Since      *time.Time
	Until      *time.Time
	EntityType string // "event" | "source" | "destination"
	UserID     string
	Limit      int // 0 means default (50)
}

// AuditEntry is a single record from the audit log.
//
// The JSON tags are the API's keys, which the CLI's client reads: keep them in step with
// registry/server/client.
type AuditEntry struct {
	ID         int64     `json:"id"`
	Action     string    `json:"action"`
	EntityType string    `json:"entity_type"`
	EntityID   int64     `json:"entity_id"`
	UserID     string    `json:"user_id"`
	Timestamp  time.Time `json:"timestamp"`
	Details    string    `json:"details,omitempty"`
}

// APIKeyRecord is the public metadata for a stored API key (never includes the raw key).
type APIKeyRecord struct {
	ID        int64      `json:"id"`
	Role      string     `json:"role"`
	Name      string     `json:"name,omitempty"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// WebhookRecord is a registered webhook entry.
type WebhookRecord struct {
	ID        int64     `json:"id"`
	URL       string    `json:"url"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// ServerSetting is a runtime configuration key-value entry.
type ServerSetting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}
