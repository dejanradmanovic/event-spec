package eventspec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/dejanradmanovic/event-spec/provider"
)

const (
	// defaultRequestEvents is how many events a request holds when BatchSize isn't set, the
	// same as the queue's own default.
	defaultRequestEvents = 100
	// maxRequestEvents and maxRequestBytes keep a request below what servers accept: event-spec
	// Cloud takes 500 events and 1 MiB.
	maxRequestEvents = 500
	maxRequestBytes  = 900_000
)

// requestSize is how many events to put in one request.
func requestSize(batchSize int) int {
	switch {
	case batchSize <= 0:
		return defaultRequestEvents
	case batchSize > maxRequestEvents:
		return maxRequestEvents
	default:
		return batchSize
	}
}

// statusError is an answer other than 2xx.
type statusError struct {
	status int
	path   string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("event-spec provider: unexpected status %d from %s", e.status, e.path)
}

// sendBatch sends queued calls in as many requests as they need. One that fails doesn't stop
// the ones after it; the errors are returned together.
func (p *ServerProvider) sendBatch(ctx context.Context, batch []provider.QueuedMessage) error {
	var errs []error
	var events []json.RawMessage
	size := 0
	send := func() {
		if len(events) > 0 {
			errs = append(errs, p.sendEvents(ctx, events))
		}
		events, size = nil, 0
	}
	for _, msg := range batch {
		event, err := json.Marshal(batchItem(msg))
		if err != nil {
			errs = append(errs, fmt.Errorf("event-spec provider: marshal %s: %w", msg.Op, err))
			continue
		}
		if len(events) == p.batchSize || size+len(event) > maxRequestBytes {
			send()
		}
		events = append(events, event)
		size += len(event) + 1 // the comma
	}
	send()
	return errors.Join(errs...)
}

// sendEvents sends one request. A server can refuse a whole request because of one event in it,
// so a refused request is sent again as two halves, down to the event at fault. The events keep
// their message IDs, so one that did arrive the first time isn't counted twice.
func (p *ServerProvider) sendEvents(ctx context.Context, events []json.RawMessage) error {
	err := p.post(ctx, "/v1/batch", batchPayload{Source: p.source, Events: events})
	var refused *statusError
	if len(events) > 1 && errors.As(err, &refused) &&
		(refused.status == http.StatusBadRequest || refused.status == http.StatusRequestEntityTooLarge) {
		half := len(events) / 2
		return errors.Join(p.sendEvents(ctx, events[:half]), p.sendEvents(ctx, events[half:]))
	}
	return err
}

// batchItem is the wire form of a queued call.
func batchItem(msg provider.QueuedMessage) any {
	switch {
	case msg.Track != nil:
		m := msg.Track
		return trackPayload{
			Type:       msg.Op,
			MessageID:  m.MessageID,
			EventName:  m.EventName,
			Properties: m.Properties,
			Context:    itemContext(m.UserID, m.AnonymousID, m.MessageContext),
			Timestamp:  m.Timestamp,
		}
	case msg.Identify != nil:
		m := msg.Identify
		return identifyPayload{
			Type:      msg.Op,
			MessageID: m.MessageID,
			UserID:    m.UserID,
			Traits:    m.Traits,
			Context:   itemContext("", m.AnonymousID, m.MessageContext),
			Timestamp: m.Timestamp,
		}
	case msg.Group != nil:
		m := msg.Group
		return groupPayload{
			Type:      msg.Op,
			MessageID: m.MessageID,
			GroupID:   m.GroupID,
			Traits:    m.Traits,
			Context:   itemContext(m.UserID, m.AnonymousID, m.MessageContext),
			Timestamp: m.Timestamp,
		}
	case msg.Page != nil:
		m := msg.Page
		return pagePayload{
			Type:       msg.Op,
			MessageID:  m.MessageID,
			Name:       m.Name,
			Properties: m.Properties,
			Context:    itemContext(m.UserID, m.AnonymousID, m.MessageContext),
			Timestamp:  m.Timestamp,
		}
	default:
		m := msg.Alias
		return aliasPayload{
			Type:       msg.Op,
			MessageID:  m.MessageID,
			UserID:     m.UserID,
			PreviousID: m.PreviousID,
			Timestamp:  m.Timestamp,
		}
	}
}

func itemContext(userID, anonymousID string, mc provider.MessageContext) contextPayload {
	return contextPayload{UserID: userID, AnonymousID: anonymousID, Attributes: buildAttributes(mc)}
}
