package posthog

import "time"

// SetClock makes p read the time from now, for created_at and
// PostHog-Request-Timestamp, so tests can record exact requests.
func SetClock(p *Provider, now func() time.Time) { p.now = now }

// EventUUID exposes eventUUID to the tests.
var EventUUID = eventUUID
