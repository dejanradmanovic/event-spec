// Package server implements a REST API registry server backed by PostgreSQL or SQLite.
// It satisfies the registry.Registry interface so it can be used interchangeably with
// the local and git-backed registry implementations.
//
// Driver registration: the caller must blank-import a database driver before calling
// NewFromDSN. For PostgreSQL use github.com/lib/pq; for SQLite use modernc.org/sqlite
// or github.com/mattn/go-sqlite3.
package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dejanradmanovic/event-spec/registry"
	"github.com/dejanradmanovic/event-spec/spec"
)

// Config configures the registry server.
type Config struct {
	// Port is the HTTP listen port. Defaults to 8080 when zero.
	Port int
	// HooksDisabled turns off the validation and per-event sampling hooks on analytics
	// relay endpoints. By default (zero value) hooks are enabled: the server applies
	// validation.Hook (schema checks, deleted-event gates) and sampling.Hook (per-event
	// SamplingConfig from the spec) to every relay call. The runtime value can be
	// overridden at any time via the PUT /v1/admin/config/hooks_enabled endpoint without
	// a restart.
	HooksDisabled bool
}

// Server is the REST API registry server.
// It implements http.Handler for serving the REST API and registry.Registry for
// in-process access (e.g. embedded deployments and tests).
type Server struct {
	st        Store
	cfg       Config
	mux       *http.ServeMux
	startedAt time.Time

	clientsMu sync.RWMutex
	clients   map[string]*relayClient // analytics clients keyed by source name

	// draining counts clients that were dropped and still send what they hold; drainErr is
	// what they failed to send.
	draining   sync.WaitGroup
	drainErrMu sync.Mutex
	drainErr   error

	// hooksEnabled is the live toggle for analytics relay hooks.
	// Reads/writes use atomic operations so the admin endpoint can flip the flag
	// without locking or restarting clients.
	hooksEnabled atomic.Bool

	// eventsByName is a lazily-populated, write-invalidated cache of EventName → EventDef.
	// Used by eventLookup to avoid a DB round-trip on every relay call. Every event write
	// goes through eventCacheStore, which calls invalidateEventCache after it commits.
	// eventCacheGen counts invalidations, so a load that overlaps a publish is not cached.
	eventCacheMu    sync.RWMutex
	eventCacheReady bool
	eventCacheGen   uint64
	eventsByName    map[string]*spec.EventDef

	// unknownEventsWarned records the source and event name pairs already warned about by
	// warnUnknownEvent, so each is logged once. Capped at maxUnknownEventWarnings.
	unknownEventsMu     sync.Mutex
	unknownEventsWarned map[string]struct{}
}

// eventCacheStore wraps the server's Store so that every event write, from the REST API,
// the admin UI or Server.PublishEvent, invalidates the event cache once it has committed.
// PublishEvent is the Store's only method that writes events.
type eventCacheStore struct {
	Store
	invalidate func()
}

func (e *eventCacheStore) PublishEvent(ctx context.Context, event spec.EventDef, userID string) error {
	if err := e.Store.PublishEvent(ctx, event, userID); err != nil {
		return err
	}
	e.invalidate()
	return nil
}

// invalidateEventCache drops the cached event definitions; the next lookup reloads them.
func (s *Server) invalidateEventCache() {
	s.eventCacheMu.Lock()
	s.eventCacheReady = false
	s.eventsByName = nil
	s.eventCacheGen++
	s.eventCacheMu.Unlock()
}

// New creates a Server backed by st.
// Use NewSQL or NewFromDSN for production SQL-backed servers.
func New(st Store, cfg Config) *Server {
	if cfg.Port <= 0 {
		cfg.Port = 8080
	}
	s := &Server{
		cfg:       cfg,
		mux:       http.NewServeMux(),
		startedAt: time.Now(),
		clients:   make(map[string]*relayClient),
	}
	s.st = &relayCacheStore{
		Store:              &eventCacheStore{Store: st, invalidate: s.invalidateEventCache},
		sourceChanged:      s.dropSource,
		destinationChanged: s.dropDestination,
	}
	s.hooksEnabled.Store(!cfg.HooksDisabled)

	// DB setting overrides the startup Config value so the admin endpoint
	// can toggle hooks without a server restart.
	if val, err := st.GetSetting(context.Background(), "hooks_enabled"); err == nil {
		s.hooksEnabled.Store(val == "true")
	}

	s.routes()
	return s
}

// NewSQL creates a Server backed by the given *sql.DB.
// driver must be "postgres" or "sqlite"; the schema is migrated automatically.
// The caller must blank-import the appropriate driver package before calling sql.Open.
func NewSQL(db *sql.DB, driver string, cfg Config) (*Server, error) {
	st := &sqlStore{db: db, driver: driver}
	if err := st.migrate(); err != nil {
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	st.migrateAlter() // best-effort additive column migrations
	return New(st, cfg), nil
}

// NewFromDSN opens a database from dsn (driver detected from the DSN prefix) and
// creates a Server. The caller must blank-import the required driver package:
//
//   - PostgreSQL (prefix postgres:// or postgresql:// or "host="): github.com/lib/pq
//   - SQLite (any other value): modernc.org/sqlite
//
// For SQLite it adds the settings concurrent requests need, unless the DSN sets them: see
// sqliteDSN.
func NewFromDSN(dsn string, cfg Config) (*Server, error) {
	driver := detectDriver(dsn)
	if driver == "sqlite" {
		dsn = sqliteDSN(dsn)
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	return NewSQL(db, driver, cfg)
}

// sqliteDSN adds to a SQLite DSN, in modernc.org/sqlite's syntax, what lets concurrent
// requests share the database, each unless the DSN already sets it:
//
//   - busy_timeout(5000): a connection that finds the database locked waits up to 5 seconds
//     for it, instead of failing at once with SQLITE_BUSY;
//   - journal_mode(WAL): readers don't block the writer, nor the writer readers. Not for an
//     in-memory database, which has no WAL.
//
// Each _pragma applies to every connection the pool opens.
func sqliteDSN(dsn string) string {
	lower := strings.ToLower(dsn)
	var add []string
	if !strings.Contains(lower, "busy_timeout") {
		add = append(add, "_pragma=busy_timeout(5000)")
	}
	memory := strings.Contains(lower, ":memory:") || strings.Contains(lower, "mode=memory")
	if !memory && !strings.Contains(lower, "journal_mode") {
		add = append(add, "_pragma=journal_mode(WAL)")
	}
	if len(add) == 0 {
		return dsn
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	return dsn + sep + strings.Join(add, "&")
}

func detectDriver(dsn string) string {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") || strings.HasPrefix(dsn, "host=") {
		return "postgres"
	}
	return "sqlite"
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// ListenAndServe starts the HTTP server on the configured port.
func (s *Server) ListenAndServe() error {
	addr := fmt.Sprintf(":%d", s.cfg.Port)
	return http.ListenAndServe(addr, s)
}

// --- registry.Registry implementation ---

// ListEvents implements registry.Registry.
func (s *Server) ListEvents(ctx context.Context, filter registry.ListFilter) ([]spec.EventDef, error) {
	return s.st.ListEvents(ctx, filter)
}

// ListAllEvents implements registry.Registry.
func (s *Server) ListAllEvents(ctx context.Context, filter registry.ListFilter) ([]spec.EventDef, error) {
	return s.st.ListAllEvents(ctx, filter)
}

// GetEvent implements registry.Registry.
func (s *Server) GetEvent(ctx context.Context, namespace, name, version string) (*spec.EventDef, error) {
	return s.st.GetEvent(ctx, namespace, name, version)
}

// GetSource implements registry.Registry.
func (s *Server) GetSource(ctx context.Context, name string) (*spec.SourceDef, error) {
	return s.st.GetSource(ctx, name)
}

// GetDestination implements registry.Registry.
func (s *Server) GetDestination(ctx context.Context, name string) (*spec.DestinationDef, error) {
	return s.st.GetDestination(ctx, name)
}

// PublishEvent implements registry.Registry, with the same versioning rule as the REST API
// (see registry.CheckPublish): a version already published exactly as given is left as it
// is, and any other change must be a new version.
// The userID is extracted from ctx (populated by the auth middleware for HTTP requests).
// The store invalidates the event cache, so hook lookups pick up the new definition immediately.
func (s *Server) PublishEvent(ctx context.Context, event spec.EventDef) error {
	if event.Status == "" {
		event.Status = spec.StatusDraft
	}
	refErrs, err := registry.CheckEventDestinations(ctx, s.st, &event)
	if err != nil {
		return err
	}
	if len(refErrs) > 0 {
		return fmt.Errorf("invalid event spec: %s", joinValidationErrs(refErrs))
	}
	pc, err := registry.CheckPublish(ctx, s.st, &event)
	if err != nil {
		return err
	}
	if pc.Err != nil {
		return pc.Err
	}
	if pc.Unchanged {
		return nil
	}
	userID, _ := ctx.Value(ctxUserID).(string)
	return s.st.PublishEvent(ctx, event, userID)
}

// Diff implements registry.Registry.
func (s *Server) Diff(ctx context.Context, namespace, name, from, to string) ([]spec.Change, error) {
	fromDef, err := s.st.GetEvent(ctx, namespace, name, from)
	if err != nil {
		return nil, fmt.Errorf("get version %s: %w", from, err)
	}
	toDef, err := s.st.GetEvent(ctx, namespace, name, to)
	if err != nil {
		return nil, fmt.Errorf("get version %s: %w", to, err)
	}
	return spec.Diff(fromDef, toDef), nil
}
