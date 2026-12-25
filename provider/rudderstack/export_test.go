package rudderstack

import "time"

// SetClock makes p read the time from now, for sentAt, so tests can record exact
// requests.
func SetClock(p *Provider, now func() time.Time) { p.now = now }
