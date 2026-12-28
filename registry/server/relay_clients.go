package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/spec"
)

// drainTimeout is how long a client that was replaced may take to send the events it still holds.
const drainTimeout = 30 * time.Second

// relayClient is a source's cached analytics client.
type relayClient struct {
	*analytics.Client
	destinations []string // the names the source lists

	// inUse counts the requests using the client. It only grows while clientsMu is held and
	// the client is in Server.clients, so once the client is removed, Wait is final.
	inUse sync.WaitGroup
}

// relayCacheStore wraps the server's Store so that every source and destination write, from
// the REST API or the admin UI, drops the clients built from what it changed.
type relayCacheStore struct {
	Store
	sourceChanged      func(name string)
	destinationChanged func(name string)
}

func (r *relayCacheStore) CreateSource(ctx context.Context, src spec.SourceDef, userID string) error {
	return changed(r.Store.CreateSource(ctx, src, userID), r.sourceChanged, src.Name)
}

func (r *relayCacheStore) UpdateSource(ctx context.Context, src spec.SourceDef, userID string) error {
	return changed(r.Store.UpdateSource(ctx, src, userID), r.sourceChanged, src.Name)
}

func (r *relayCacheStore) DeleteSource(ctx context.Context, name, userID string) error {
	return changed(r.Store.DeleteSource(ctx, name, userID), r.sourceChanged, name)
}

func (r *relayCacheStore) CreateDestination(ctx context.Context, dest spec.DestinationDef, userID string) error {
	return changed(r.Store.CreateDestination(ctx, dest, userID), r.destinationChanged, dest.Name)
}

func (r *relayCacheStore) UpdateDestination(ctx context.Context, dest spec.DestinationDef, userID string) error {
	return changed(r.Store.UpdateDestination(ctx, dest, userID), r.destinationChanged, dest.Name)
}

func (r *relayCacheStore) DeleteDestination(ctx context.Context, name, userID string) error {
	return changed(r.Store.DeleteDestination(ctx, name, userID), r.destinationChanged, name)
}

// changed calls tell with name. It does so after a failed write too: the write may have
// committed before what failed, and building a client again is harmless.
func changed(err error, tell func(string), name string) error {
	tell(name)
	return err
}

// dropSource drops the client of a source, so that the next event builds it anew.
func (s *Server) dropSource(name string) {
	s.dropClients(func(source string, _ *relayClient) bool { return source == name })
}

// dropDestination drops the clients of the sources that list a destination.
func (s *Server) dropDestination(name string) {
	s.dropClients(func(_ string, c *relayClient) bool { return slices.Contains(c.destinations, name) })
}

// dropClients removes the cached clients that match. Each then finishes the requests that use
// it, sends the events it still holds to where they were going, and stops, in the background.
func (s *Server) dropClients(match func(source string, c *relayClient) bool) {
	s.clientsMu.Lock()
	defer s.clientsMu.Unlock()
	for source, c := range s.clients {
		if !match(source, c) {
			continue
		}
		delete(s.clients, source)
		s.draining.Add(1)
		go func() {
			defer s.draining.Done()
			c.inUse.Wait()
			ctx, cancel := context.WithTimeout(context.Background(), drainTimeout)
			defer cancel()
			if err := c.Shutdown(ctx); err != nil {
				slog.Warn("some events held for a source could not be sent", "source", source, "error", err)
				s.drainErrMu.Lock()
				s.drainErr = errors.Join(s.drainErr, fmt.Errorf("source %s: %w", source, err))
				s.drainErrMu.Unlock()
			}
		}()
	}
}

// Shutdown sends the relayed events that the server still holds, and stops its providers. Call
// it once no more requests come in, such as after http.Server.Shutdown. It returns early, with
// ctx's error, when ctx ends first; what wasn't sent by then is lost when the process exits.
func (s *Server) Shutdown(ctx context.Context) error {
	s.drainErrMu.Lock()
	s.drainErr = nil // Only what fails from here on.
	s.drainErrMu.Unlock()
	s.dropClients(func(string, *relayClient) bool { return true })

	drained := make(chan struct{})
	go func() {
		s.draining.Wait()
		close(drained)
	}()
	select {
	case <-ctx.Done():
		return fmt.Errorf("send the events still held: %w", ctx.Err())
	case <-drained:
	}
	s.drainErrMu.Lock()
	defer s.drainErrMu.Unlock()
	return s.drainErr
}
