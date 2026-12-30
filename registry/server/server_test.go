package server_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/registry"
	"github.com/dejanradmanovic/event-spec/registry/server"
	"github.com/dejanradmanovic/event-spec/registry/server/client"
	"github.com/dejanradmanovic/event-spec/spec"
)

// --- mock store ---

type mockStore struct {
	events  []spec.EventDef
	sources map[string]*spec.SourceDef
	// dests holds the destinations GetDestination returns; nil means none.
	dests    map[string]*spec.DestinationDef
	apiKeys  map[string]keyEntry // sha256hex(rawToken) → entry
	audit    []server.AuditEntry
	webhooks []string
	settings map[string]string // runtime config key-value

	// keysWithID tracks API key records for list/revoke tests.
	keysWithID []server.APIKeyRecord
	// webhookRecords tracks full webhook records for admin list/delete tests.
	webhookRecords []server.WebhookRecord

	publishCalled bool
	published     spec.EventDef

	// afterListEvents, when set, runs once after ListEvents has built its result: a hook for
	// simulating a write that lands while a reader holds a now-stale list.
	afterListEvents func()
}

type keyEntry struct{ userID, role string }

func (m *mockStore) ListAllEvents(_ context.Context, filter registry.ListFilter) ([]spec.EventDef, error) {
	var out []spec.EventDef
	for _, ev := range m.events {
		if filter.Namespace != "" && ev.Namespace != filter.Namespace {
			continue
		}
		if filter.Status != "" && ev.Status != filter.Status {
			continue
		}
		out = append(out, ev)
	}
	return out, nil
}

func (m *mockStore) ListEvents(ctx context.Context, filter registry.ListFilter) ([]spec.EventDef, error) {
	all, err := m.ListAllEvents(ctx, filter)
	if err != nil {
		return nil, err
	}
	latest := registry.DeduplicateByLatest(all)
	if hook := m.afterListEvents; hook != nil {
		m.afterListEvents = nil
		hook()
	}
	return latest, nil
}

func (m *mockStore) GetEvent(_ context.Context, namespace, name, version string) (*spec.EventDef, error) {
	for i, ev := range m.events {
		if ev.Namespace == namespace && ev.Name == name && (version == "" || ev.Version == version) {
			return &m.events[i], nil
		}
	}
	return nil, fmt.Errorf("event %s/%s: %w", namespace, name, registry.ErrNotFound)
}

func (m *mockStore) GetSource(_ context.Context, name string) (*spec.SourceDef, error) {
	if src, ok := m.sources[name]; ok {
		return src, nil
	}
	return nil, fmt.Errorf("source %q: %w", name, registry.ErrNotFound)
}

func (m *mockStore) ListSources(_ context.Context) ([]spec.SourceDef, error) {
	var out []spec.SourceDef
	for _, s := range m.sources {
		out = append(out, *s)
	}
	return out, nil
}

func (m *mockStore) CreateSource(_ context.Context, src spec.SourceDef, _ string) error {
	if m.sources == nil {
		m.sources = make(map[string]*spec.SourceDef)
	}
	m.sources[src.Name] = &src
	return nil
}

func (m *mockStore) UpdateSource(_ context.Context, src spec.SourceDef, _ string) error {
	if _, ok := m.sources[src.Name]; !ok {
		return fmt.Errorf("source %q: %w", src.Name, registry.ErrNotFound)
	}
	m.sources[src.Name] = &src
	return nil
}

func (m *mockStore) DeleteSource(_ context.Context, name, _ string) error {
	if _, ok := m.sources[name]; !ok {
		return fmt.Errorf("source %q: %w", name, registry.ErrNotFound)
	}
	delete(m.sources, name)
	return nil
}

func (m *mockStore) GetAuditReport(_ context.Context, source string) (*registry.AuditReport, error) {
	return nil, fmt.Errorf("audit report of source %q: %w", source, registry.ErrNotFound)
}

func (m *mockStore) SaveAuditReport(context.Context, registry.AuditReport) (bool, error) {
	return false, errors.New("the mock store keeps no audit reports")
}

func (m *mockStore) ListAuditReports(context.Context) ([]registry.AuditReport, error) {
	return nil, nil
}

func (m *mockStore) GetDestination(_ context.Context, name string) (*spec.DestinationDef, error) {
	if d, ok := m.dests[name]; ok {
		return d, nil
	}
	return nil, fmt.Errorf("destination: %w", registry.ErrNotFound)
}

func (m *mockStore) ListDestinations(_ context.Context) ([]string, error) {
	names := make([]string, 0, len(m.dests))
	for n := range m.dests {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

func (m *mockStore) ListDestinationsFull(_ context.Context) ([]spec.DestinationDef, error) {
	var out []spec.DestinationDef
	for _, d := range m.dests {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *mockStore) CreateDestination(_ context.Context, _ spec.DestinationDef, _ string) error {
	return nil
}

func (m *mockStore) UpdateDestination(_ context.Context, _ spec.DestinationDef, _ string) error {
	return nil
}

func (m *mockStore) DeleteDestination(_ context.Context, _ string, _ string) error {
	return nil
}

func (m *mockStore) PublishEvent(_ context.Context, event spec.EventDef, _ string) error {
	m.publishCalled = true
	m.published = event
	m.events = append(m.events, event)
	return nil
}

func (m *mockStore) LookupAPIKey(_ context.Context, keyHash string) (userID, role string, err error) {
	if e, ok := m.apiKeys[keyHash]; ok {
		return e.userID, e.role, nil
	}
	return "", "", registry.ErrNotFound
}

func (m *mockStore) ListAuditLog(_ context.Context, filter server.AuditFilter) ([]server.AuditEntry, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	var out []server.AuditEntry
	for _, e := range m.audit {
		if filter.EntityType != "" && e.EntityType != filter.EntityType {
			continue
		}
		if filter.UserID != "" && e.UserID != filter.UserID {
			continue
		}
		if filter.Since != nil && e.Timestamp.Before(*filter.Since) {
			continue
		}
		if filter.Until != nil && e.Timestamp.After(*filter.Until) {
			continue
		}
		out = append(out, e)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *mockStore) CountAPIKeys(_ context.Context) (int, error) {
	return len(m.apiKeys), nil
}

func (m *mockStore) CreateAPIKey(_ context.Context, keyHash, role, name, createdBy string, _ *time.Time) (int64, error) {
	m.apiKeys[keyHash] = keyEntry{userID: createdBy, role: role}
	id := int64(len(m.keysWithID) + 1)
	m.keysWithID = append(m.keysWithID, server.APIKeyRecord{ID: id, Role: role, Name: name, CreatedBy: createdBy, CreatedAt: time.Now()})
	return id, nil
}

func (m *mockStore) ListAPIKeys(_ context.Context) ([]server.APIKeyRecord, error) {
	return m.keysWithID, nil
}

func (m *mockStore) RevokeAPIKey(_ context.Context, id int64) error {
	filtered := m.keysWithID[:0]
	for _, r := range m.keysWithID {
		if r.ID != id {
			filtered = append(filtered, r)
		}
	}
	m.keysWithID = filtered
	return nil
}

func (m *mockStore) ListWebhooksAdmin(_ context.Context) ([]server.WebhookRecord, error) {
	return m.webhookRecords, nil
}

func (m *mockStore) DeleteWebhook(_ context.Context, id int64) error {
	filtered := m.webhookRecords[:0]
	for _, r := range m.webhookRecords {
		if r.ID != id {
			filtered = append(filtered, r)
		}
	}
	m.webhookRecords = filtered
	return nil
}

func (m *mockStore) RegisterWebhook(_ context.Context, webhookURL, userID string) error {
	m.webhooks = append(m.webhooks, webhookURL)
	id := int64(len(m.webhookRecords) + 1)
	m.webhookRecords = append(m.webhookRecords, server.WebhookRecord{ID: id, URL: webhookURL, CreatedBy: userID, CreatedAt: time.Now()})
	return nil
}

func (m *mockStore) ListWebhooks(_ context.Context) ([]string, error) {
	return m.webhooks, nil
}

func (m *mockStore) GetSetting(_ context.Context, key string) (string, error) {
	if m.settings == nil {
		return "", registry.ErrNotFound
	}
	v, ok := m.settings[key]
	if !ok {
		return "", registry.ErrNotFound
	}
	return v, nil
}

func (m *mockStore) SetSetting(_ context.Context, key, value string) error {
	if m.settings == nil {
		m.settings = make(map[string]string)
	}
	m.settings[key] = value
	return nil
}

func (m *mockStore) ListSettings(_ context.Context) ([]server.ServerSetting, error) {
	var out []server.ServerSetting
	for k, v := range m.settings {
		out = append(out, server.ServerSetting{Key: k, Value: v})
	}
	return out, nil
}

// --- helpers ---

func keyHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func newTestStore(t *testing.T) *mockStore {
	t.Helper()
	return &mockStore{
		apiKeys: map[string]keyEntry{
			keyHash("viewer-tok"):  {"alice", server.RoleViewer},
			keyHash("publish-tok"): {"bob", server.RolePublisher},
			keyHash("admin-tok"):   {"carol", server.RoleAdmin},
		},
		events: []spec.EventDef{
			{
				Namespace: "ecommerce",
				Name:      "product_viewed",
				Version:   "1-0-0",
				Status:    spec.StatusActive,
				EventName: "Product Viewed",
				Type:      spec.TypeTrack,
			},
			{
				Namespace: "ecommerce",
				Name:      "order_completed",
				Version:   "2-0-0",
				Status:    spec.StatusActive,
				EventName: "Order Completed",
				Type:      spec.TypeTrack,
			},
		},
		sources: map[string]*spec.SourceDef{
			"web-app": {
				Name:     "web-app",
				Language: "typescript",
				Events:   []string{"ecommerce/**"},
			},
		},
		audit: []server.AuditEntry{
			{
				ID: 1, Action: "create", EntityType: "event",
				EntityID: 1, UserID: "alice", Timestamp: time.Now(),
			},
		},
	}
}

func newTestSrv(t *testing.T) (*httptest.Server, *mockStore) {
	t.Helper()
	st := newTestStore(t)
	ts := httptest.NewServer(server.New(st, server.Config{}))
	t.Cleanup(ts.Close)
	return ts, st
}

// newTestSrvWithConfig creates a test server with a custom Config, using the standard test store.
func newTestSrvWithConfig(t *testing.T, cfg server.Config) (*httptest.Server, *mockStore) {
	t.Helper()
	st := newTestStore(t)
	ts := httptest.NewServer(server.New(st, cfg))
	t.Cleanup(ts.Close)
	return ts, st
}

func get(t *testing.T, ts *httptest.Server, path, token string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+path, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func postJSON(t *testing.T, ts *httptest.Server, path, token string, body any) *http.Response {
	t.Helper()
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+path, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// --- auth tests ---

func TestServer_NoAuth_Returns401(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/events", "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("want 401, got %d", resp.StatusCode)
	}
}

func TestServer_InvalidKey_Returns401(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/events", "bad-key")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("want 401, got %d", resp.StatusCode)
	}
}

func TestServer_InsufficientRole_Returns403(t *testing.T) {
	ts, _ := newTestSrv(t)
	// viewer token cannot publish
	resp := postJSON(t, ts, "/v1/events", "viewer-tok", spec.EventDef{
		Namespace: "ns", Name: "ev", Version: "1-0-0",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("want 403, got %d", resp.StatusCode)
	}
}

// --- ListEvents ---

func TestServer_ListEvents_Returns200(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/events", "viewer-tok")
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	var events []spec.EventDef
	if err := json.NewDecoder(resp.Body).Decode(&events); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(events) != 2 {
		t.Errorf("want 2 events, got %d", len(events))
	}
}

func TestServer_ListEvents_FilterByNamespace(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/events?namespace=ecommerce", "viewer-tok")
	var events []spec.EventDef
	if err := json.NewDecoder(resp.Body).Decode(&events); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	for _, ev := range events {
		if ev.Namespace != "ecommerce" {
			t.Errorf("unexpected namespace %q in filtered results", ev.Namespace)
		}
	}
}

// --- GetEvent ---

func TestServer_GetEvent_Found(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/events/ecommerce/product_viewed", "viewer-tok")
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	var def spec.EventDef
	json.NewDecoder(resp.Body).Decode(&def)
	resp.Body.Close()
	if def.Name != "product_viewed" {
		t.Errorf("want product_viewed, got %q", def.Name)
	}
}

func TestServer_GetEventVersion_Found(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/events/ecommerce/product_viewed/1-0-0", "viewer-tok")
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	var def spec.EventDef
	json.NewDecoder(resp.Body).Decode(&def)
	resp.Body.Close()
	if def.Version != "1-0-0" {
		t.Errorf("want version 1-0-0, got %q", def.Version)
	}
}

func TestServer_GetEvent_NotFound_Returns404(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/events/ecommerce/missing", "viewer-tok")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("want 404, got %d", resp.StatusCode)
	}
}

// --- PublishEvent ---

func TestServer_PublishEvent_Success(t *testing.T) {
	ts, st := newTestSrv(t)
	ev := spec.EventDef{
		Namespace: "payments",
		Name:      "charge_created",
		Version:   "1-0-0",
		Status:    spec.StatusActive,
		EventName: "Charge Created",
		Type:      spec.TypeTrack,
	}
	resp := postJSON(t, ts, "/v1/events", "publish-tok", ev)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("want 201, got %d", resp.StatusCode)
	}
	if !st.publishCalled {
		t.Error("PublishEvent was not called on store")
	}
	if st.published.Name != "charge_created" {
		t.Errorf("published name = %q, want charge_created", st.published.Name)
	}
}

// Every change is a new version: republishing a version unchanged writes nothing, and any
// change to it, or a new version whose bump doesn't cover its changes, is a 409.
func TestServer_PublishEvent_VersioningRule(t *testing.T) {
	productViewed := func(version string, props map[string]spec.PropertyDef) spec.EventDef {
		return spec.EventDef{
			Namespace: "ecommerce", Name: "product_viewed", Version: version, Status: spec.StatusActive,
			EventName: "Product Viewed", Type: spec.TypeTrack, Properties: props,
		}
	}
	optionalSKU := map[string]spec.PropertyDef{"sku": {Type: spec.PropertyTypeString}}
	tests := []struct {
		name      string
		event     spec.EventDef
		want      int
		wantWrite bool
		wantErr   string
	}{
		{name: "unchanged republish", event: productViewed("1-0-0", nil), want: http.StatusOK},
		{
			name: "change in place", event: productViewed("1-0-0", optionalSKU), want: http.StatusConflict,
			wantErr: "ecommerce/product_viewed@1-0-0 is already published and can't be changed; publish the change as a new version (suggested: 1-1-0)",
		},
		{
			name: "bump too small", event: productViewed("1-0-1", optionalSKU), want: http.StatusConflict,
			wantErr: "suggested version 1-1-0",
		},
		{name: "new version", event: productViewed("1-1-0", optionalSKU), want: http.StatusCreated, wantWrite: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			received := make(chan struct{}, 1)
			hook := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received <- struct{}{} }))
			defer hook.Close()
			ts, st := newTestSrv(t)
			st.webhooks = []string{hook.URL}

			resp := postJSON(t, ts, "/v1/events", "publish-tok", tt.event)
			var body struct {
				Error string `json:"error"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&body)
			resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Fatalf("status = %d, want %d (%s)", resp.StatusCode, tt.want, body.Error)
			}
			if !strings.Contains(body.Error, tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", body.Error, tt.wantErr)
			}
			if st.publishCalled != tt.wantWrite {
				t.Errorf("store written = %v, want %v", st.publishCalled, tt.wantWrite)
			}
			select {
			case <-received:
				if !tt.wantWrite {
					t.Error("a webhook fired for a publish that wrote nothing")
				}
			case <-time.After(300 * time.Millisecond):
				if tt.wantWrite {
					t.Error("no webhook fired for the new version")
				}
			}
		})
	}
}

func TestServer_PublishEvent_MissingFields_Returns400(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := postJSON(t, ts, "/v1/events", "publish-tok", spec.EventDef{Name: "oops"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("want 400, got %d", resp.StatusCode)
	}
}

// --- Diff ---

func TestServer_Diff_Returns200(t *testing.T) {
	ts, st := newTestSrv(t)
	// Add a second version of product_viewed with an extra property.
	st.events = append(st.events, spec.EventDef{
		Namespace:  "ecommerce",
		Name:       "product_viewed",
		Version:    "1-1-0",
		Status:     spec.StatusActive,
		EventName:  "Product Viewed",
		Type:       spec.TypeTrack,
		Properties: map[string]spec.PropertyDef{"coupon": {Type: spec.PropertyTypeString}},
	})

	resp := get(t, ts, "/v1/diff/ecommerce/product_viewed/1-0-0/1-1-0", "viewer-tok")
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	var changes []spec.Change
	json.NewDecoder(resp.Body).Decode(&changes)
	resp.Body.Close()
	// product_viewed 1-0-0 has no properties; 1-1-0 adds optional coupon → ChangeAddOptionalProp
	if len(changes) == 0 {
		t.Error("expected at least one change")
	}
}

func TestServer_Diff_MissingVersion_Returns404(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/diff/ecommerce/product_viewed/1-0-0/9-9-9", "viewer-tok")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("want 404, got %d", resp.StatusCode)
	}
}

// --- SourcePull ---

func TestServer_SourcePull_Returns200Zip(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/sources/web-app/pull", "viewer-tok")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if ct != "application/zip" {
		t.Errorf("want Content-Type application/zip, got %q", ct)
	}
	// Ensure body is non-empty.
	data, _ := io.ReadAll(resp.Body)
	if len(data) == 0 {
		t.Error("zip body is empty")
	}
}

func TestServer_SourcePull_UnknownSource_Returns404(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/sources/missing/pull", "viewer-tok")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("want 404, got %d", resp.StatusCode)
	}
}

// --- AuditLog ---

func TestServer_AuditLog_AdminReturns200(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/audit", "admin-tok")
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	var entries []server.AuditEntry
	json.NewDecoder(resp.Body).Decode(&entries)
	resp.Body.Close()
	if len(entries) != 1 {
		t.Errorf("want 1 audit entry, got %d", len(entries))
	}
}

func TestServer_AuditLog_PublisherForbidden(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/audit", "publish-tok")
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("want 403, got %d", resp.StatusCode)
	}
}

// --- RegisterWebhook ---

func TestServer_RegisterWebhook_AdminReturns201(t *testing.T) {
	ts, st := newTestSrv(t)
	resp := postJSON(t, ts, "/v1/webhooks", "admin-tok", map[string]string{
		"url": "https://example.com/hook",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("want 201, got %d", resp.StatusCode)
	}
	if len(st.webhooks) != 1 || st.webhooks[0] != "https://example.com/hook" {
		t.Errorf("webhook not recorded: %v", st.webhooks)
	}
}

func TestServer_RegisterWebhook_MissingURL_Returns400(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := postJSON(t, ts, "/v1/webhooks", "admin-tok", map[string]string{})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("want 400, got %d", resp.StatusCode)
	}
}

// --- Registry interface via Server ---

func TestServer_RegistryInterface_ListEvents(t *testing.T) {
	st := &mockStore{
		events:  []spec.EventDef{{Namespace: "ns", Name: "ev", Version: "1-0-0", Status: spec.StatusActive}},
		apiKeys: map[string]keyEntry{},
		sources: map[string]*spec.SourceDef{},
	}
	srv := server.New(st, server.Config{})

	var r registry.Registry = srv // compile-time interface check
	events, err := r.ListEvents(context.Background(), registry.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Errorf("want 1, got %d", len(events))
	}
}

// --- HTTP client tests ---

func TestClient_ListEvents(t *testing.T) {
	ts, _ := newTestSrv(t)
	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "viewer-tok"})
	events, err := c.ListEvents(context.Background(), registry.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Errorf("want 2 events, got %d", len(events))
	}
}

func TestClient_GetEvent_LatestActive(t *testing.T) {
	ts, _ := newTestSrv(t)
	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "viewer-tok"})
	def, err := c.GetEvent(context.Background(), "ecommerce", "product_viewed", "")
	if err != nil {
		t.Fatal(err)
	}
	if def.Name != "product_viewed" {
		t.Errorf("want product_viewed, got %q", def.Name)
	}
}

func TestClient_GetEvent_SpecificVersion(t *testing.T) {
	ts, _ := newTestSrv(t)
	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "viewer-tok"})
	def, err := c.GetEvent(context.Background(), "ecommerce", "product_viewed", "1-0-0")
	if err != nil {
		t.Fatal(err)
	}
	if def.Version != "1-0-0" {
		t.Errorf("want 1-0-0, got %q", def.Version)
	}
}

func TestClient_GetEvent_NotFound(t *testing.T) {
	ts, _ := newTestSrv(t)
	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "viewer-tok"})
	_, err := c.GetEvent(context.Background(), "ns", "missing", "")
	if !errors.Is(err, registry.ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
}

func TestClient_PublishEvent(t *testing.T) {
	ts, st := newTestSrv(t)
	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "publish-tok"})
	ev := spec.EventDef{
		Namespace: "payments",
		Name:      "refund_issued",
		Version:   "1-0-0",
		Status:    spec.StatusActive,
		EventName: "Refund Issued",
		Type:      spec.TypeTrack,
	}
	if err := c.PublishEvent(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if !st.publishCalled {
		t.Error("PublishEvent was not called")
	}
}

func TestClient_Diff(t *testing.T) {
	ts, st := newTestSrv(t)
	st.events = append(st.events, spec.EventDef{
		Namespace:  "ecommerce",
		Name:       "product_viewed",
		Version:    "1-1-0",
		Status:     spec.StatusActive,
		EventName:  "Product Viewed",
		Properties: map[string]spec.PropertyDef{"sku": {Type: spec.PropertyTypeString}},
	})
	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "viewer-tok"})
	changes, err := c.Diff(context.Background(), "ecommerce", "product_viewed", "1-0-0", "1-1-0")
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) == 0 {
		t.Error("expected at least one change")
	}
}

func TestClient_GetSource_ReturnsErrNotFound(t *testing.T) {
	c := client.New(client.Config{BaseURL: "http://localhost:9999", APIKey: "tok"})
	_, err := c.GetSource(context.Background(), "web-app")
	if !errors.Is(err, registry.ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
}

func TestClient_InvalidKey_Returns401Error(t *testing.T) {
	ts, _ := newTestSrv(t)
	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "wrong"})
	_, err := c.ListEvents(context.Background(), registry.ListFilter{})
	if err == nil {
		t.Error("want error for invalid API key, got nil")
	}
	if strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "invalid") {
		// expected
	} else {
		t.Errorf("unexpected error: %v", err)
	}
}

// --- Webhook firing ---

func TestServer_PublishEvent_FiresWebhook(t *testing.T) {
	received := make(chan []byte, 1)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- body
	}))
	defer hook.Close()

	_, st := newTestSrv(t)
	st.webhooks = []string{hook.URL}

	// Create a fresh server with the same store so the pre-seeded webhook URL is visible.
	ts2 := httptest.NewServer(server.New(st, server.Config{}))
	defer ts2.Close()

	ev := spec.EventDef{
		Namespace: "payments",
		Name:      "charge_created",
		Version:   "1-0-0",
		Status:    spec.StatusActive,
		EventName: "Charge Created",
		Type:      spec.TypeTrack,
	}
	resp := postJSON(t, ts2, "/v1/events", "publish-tok", ev)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("want 201, got %d", resp.StatusCode)
	}

	select {
	case body := <-received:
		var payload server.WebhookPayload
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("decode webhook payload: %v", err)
		}
		if payload.Event.Name != "charge_created" {
			t.Errorf("webhook event name = %q, want charge_created", payload.Event.Name)
		}
		if payload.PublishedBy != "bob" {
			t.Errorf("webhook published_by = %q, want bob", payload.PublishedBy)
		}
	case <-time.After(3 * time.Second):
		t.Error("webhook not received within 3 seconds")
	}
}

// --- Offline mode ---

func TestClient_OfflineMode_ListEvents(t *testing.T) {
	cacheDir := t.TempDir()

	ts, _ := newTestSrv(t)
	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "viewer-tok", CacheDir: cacheDir})
	if _, err := c.ListEvents(context.Background(), registry.ListFilter{}); err != nil {
		t.Fatalf("warm cache: %v", err)
	}

	// Point at a dead address — no listener on port 0.
	c2 := client.New(client.Config{BaseURL: "http://127.0.0.1:0", APIKey: "viewer-tok", CacheDir: cacheDir})
	events, err := c2.ListEvents(context.Background(), registry.ListFilter{})
	if err != nil {
		t.Fatalf("offline fallback: %v", err)
	}
	if len(events) != 2 {
		t.Errorf("want 2 cached events, got %d", len(events))
	}
}

func TestClient_OfflineMode_GetEvent(t *testing.T) {
	cacheDir := t.TempDir()

	ts, _ := newTestSrv(t)
	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "viewer-tok", CacheDir: cacheDir})
	if _, err := c.GetEvent(context.Background(), "ecommerce", "product_viewed", "1-0-0"); err != nil {
		t.Fatalf("warm cache: %v", err)
	}

	c2 := client.New(client.Config{BaseURL: "http://127.0.0.1:0", APIKey: "viewer-tok", CacheDir: cacheDir})
	def, err := c2.GetEvent(context.Background(), "ecommerce", "product_viewed", "1-0-0")
	if err != nil {
		t.Fatalf("offline fallback: %v", err)
	}
	if def.Name != "product_viewed" {
		t.Errorf("want product_viewed, got %q", def.Name)
	}
}

func TestClient_OfflineMode_NoCacheReturnsError(t *testing.T) {
	// No cache dir — offline should return the transport error, not silently succeed.
	c := client.New(client.Config{BaseURL: "http://127.0.0.1:0", APIKey: "viewer-tok"})
	_, err := c.ListEvents(context.Background(), registry.ListFilter{})
	if err == nil {
		t.Error("want error when server unreachable and no cache, got nil")
	}
}

// --- Health / status ---

func TestServer_Health_Returns200(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/health", "") // no auth required
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("want 200, got %d", resp.StatusCode)
	}
}

func TestClient_Status_OK(t *testing.T) {
	ts, _ := newTestSrv(t)
	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "viewer-tok"})
	s, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.Status != "ok" {
		t.Errorf("want status ok, got %q", s.Status)
	}
}

// --- API key management ---

func TestServer_CreateAPIKey_Bootstrap(t *testing.T) {
	// Fresh server with zero keys.
	st := &mockStore{
		apiKeys:  map[string]keyEntry{},
		sources:  map[string]*spec.SourceDef{},
		webhooks: []string{},
	}
	ts := httptest.NewServer(server.New(st, server.Config{}))
	t.Cleanup(ts.Close)

	resp := postJSON(t, ts, "/v1/admin/keys", "", map[string]string{"role": "admin"})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("want 201, got %d", resp.StatusCode)
	}
	var result struct {
		ID   int64  `json:"id"`
		Key  string `json:"key"`
		Role string `json:"role"`
	}
	json.NewDecoder(resp.Body).Decode(&result)
	if result.Key == "" {
		t.Error("expected raw key in response")
	}
	if result.Role != "admin" {
		t.Errorf("want role admin, got %q", result.Role)
	}
}

func TestServer_CreateAPIKey_RequiresAdminAfterBootstrap(t *testing.T) {
	ts, _ := newTestSrv(t)
	// Server already has keys — viewer token should get 403.
	resp := postJSON(t, ts, "/v1/admin/keys", "viewer-tok", map[string]string{"role": "viewer"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("want 403, got %d", resp.StatusCode)
	}
}

func TestServer_CreateAPIKey_AdminCanCreate(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := postJSON(t, ts, "/v1/admin/keys", "admin-tok", map[string]string{"role": "viewer", "name": "ci-key"})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("want 201, got %d", resp.StatusCode)
	}
}

func TestServer_ListAPIKeys_AdminReturns200(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/admin/keys", "admin-tok")
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	var records []server.APIKeyRecord
	json.NewDecoder(resp.Body).Decode(&records)
	resp.Body.Close()
	// mockStore has no keysWithID seeded — expect empty list.
	if records == nil {
		t.Error("want non-nil slice, got nil")
	}
}

func TestServer_RevokeAPIKey_AdminReturns204(t *testing.T) {
	ts, st := newTestSrv(t)
	// Seed a key record.
	st.keysWithID = append(st.keysWithID, server.APIKeyRecord{ID: 99, Role: "viewer"})

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodDelete, ts.URL+"/v1/admin/keys/99", http.NoBody)
	req.Header.Set("Authorization", "Bearer admin-tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("want 204, got %d", resp.StatusCode)
	}
}

// --- Webhook admin ---

func TestServer_ListWebhooksAdmin_Returns200(t *testing.T) {
	ts, st := newTestSrv(t)
	st.webhookRecords = []server.WebhookRecord{{ID: 1, URL: "https://example.com/hook", CreatedBy: "alice", CreatedAt: time.Now()}}

	resp := get(t, ts, "/v1/webhooks", "admin-tok")
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	var records []server.WebhookRecord
	json.NewDecoder(resp.Body).Decode(&records)
	resp.Body.Close()
	if len(records) != 1 {
		t.Errorf("want 1 record, got %d", len(records))
	}
}

func TestServer_DeleteWebhook_Returns204(t *testing.T) {
	ts, st := newTestSrv(t)
	st.webhookRecords = []server.WebhookRecord{{ID: 5, URL: "https://example.com/hook", CreatedBy: "alice"}}

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodDelete, ts.URL+"/v1/webhooks/5", http.NoBody)
	req.Header.Set("Authorization", "Bearer admin-tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("want 204, got %d", resp.StatusCode)
	}
	if len(st.webhookRecords) != 0 {
		t.Errorf("want 0 records after delete, got %d", len(st.webhookRecords))
	}
}

// --- Audit log filtering ---

func TestServer_AuditLog_FilterByEntity(t *testing.T) {
	ts, st := newTestSrv(t)
	st.audit = append(st.audit, server.AuditEntry{ID: 2, Action: "create", EntityType: "source", EntityID: 2, UserID: "bob", Timestamp: time.Now()})

	resp := get(t, ts, "/v1/audit?entity=event&limit=10", "admin-tok")
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	var entries []server.AuditEntry
	json.NewDecoder(resp.Body).Decode(&entries)
	resp.Body.Close()
	for _, e := range entries {
		if e.EntityType != "event" {
			t.Errorf("filter failed: got entity_type %q, want event", e.EntityType)
		}
	}
}

// --- Client admin methods ---

func TestClient_CreateAPIKey_Bootstrap(t *testing.T) {
	st := &mockStore{
		apiKeys:  map[string]keyEntry{},
		sources:  map[string]*spec.SourceDef{},
		webhooks: []string{},
	}
	ts := httptest.NewServer(server.New(st, server.Config{}))
	t.Cleanup(ts.Close)

	c := client.New(client.Config{BaseURL: ts.URL}) // no API key — bootstrap
	key, err := c.CreateAPIKey(context.Background(), "admin", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if key.Key == "" {
		t.Error("expected raw key")
	}
}

func TestClient_ListWebhooksAdmin(t *testing.T) {
	ts, st := newTestSrv(t)
	st.webhookRecords = []server.WebhookRecord{{ID: 1, URL: "https://x.com/hook", CreatedBy: "carol"}}

	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "admin-tok"})
	records, err := c.ListWebhooksAdmin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].URL != "https://x.com/hook" {
		t.Errorf("unexpected records: %v", records)
	}
}

func TestClient_RemoveWebhook(t *testing.T) {
	ts, st := newTestSrv(t)
	st.webhookRecords = []server.WebhookRecord{{ID: 3, URL: "https://x.com/hook", CreatedBy: "carol"}}

	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "admin-tok"})
	if err := c.RemoveWebhook(context.Background(), 3); err != nil {
		t.Fatal(err)
	}
	if len(st.webhookRecords) != 0 {
		t.Errorf("want 0 records after remove, got %d", len(st.webhookRecords))
	}
}

// --- Admin responses, as the CLI's client reads them ---

// decodeAs GETs path with the admin token and decodes the body into a value of type T.
func decodeAs[T any](t *testing.T, ts *httptest.Server, path string) T {
	t.Helper()
	resp := get(t, ts, path, "admin-tok")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: want 200, got %d", path, resp.StatusCode)
	}
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatalf("GET %s: decode: %v", path, err)
	}
	return v
}

func TestServer_AdminResponses_MatchTheClient(t *testing.T) {
	ts, st := newTestSrv(t)
	at := time.Date(2026, 12, 24, 4, 33, 29, 0, time.UTC)
	expires := at.Add(30 * 24 * time.Hour)
	st.audit = []server.AuditEntry{{ID: 7, Action: "create", EntityType: "event", EntityID: 18, UserID: "bootstrap", Timestamp: at, Details: `{"name":"x"}`}}
	st.keysWithID = []server.APIKeyRecord{{ID: 3, Role: "viewer", Name: "examples", CreatedBy: "bootstrap", CreatedAt: at, ExpiresAt: &expires}}
	st.webhookRecords = []server.WebhookRecord{{ID: 5, URL: "https://example.com/hook", CreatedBy: "alice", CreatedAt: at}}
	st.settings = map[string]string{"hooks_enabled": "true"}

	audit := decodeAs[[]client.AuditEntry](t, ts, "/v1/audit")
	wantAudit := []client.AuditEntry{{ID: 7, Action: "create", EntityType: "event", EntityID: 18, UserID: "bootstrap", Timestamp: at, Details: `{"name":"x"}`}}
	if fmt.Sprint(audit) != fmt.Sprint(wantAudit) {
		t.Errorf("audit = %+v, want %+v", audit, wantAudit)
	}

	keys := decodeAs[[]client.APIKeyRecord](t, ts, "/v1/admin/keys")
	if len(keys) != 1 || keys[0].Name != "examples" || keys[0].CreatedBy != "bootstrap" ||
		!keys[0].CreatedAt.Equal(at) || keys[0].ExpiresAt == nil || !keys[0].ExpiresAt.Equal(expires) {
		t.Errorf("keys = %+v", keys)
	}

	hooks := decodeAs[[]client.WebhookRecord](t, ts, "/v1/webhooks")
	if len(hooks) != 1 || hooks[0].URL != "https://example.com/hook" || hooks[0].CreatedBy != "alice" || !hooks[0].CreatedAt.Equal(at) {
		t.Errorf("webhooks = %+v", hooks)
	}

	settings := decodeAs[[]client.ServerSetting](t, ts, "/v1/admin/config")
	found := false
	for _, s := range settings {
		found = found || (s.Key == "hooks_enabled" && s.Value == "true")
	}
	if !found {
		t.Errorf("config = %+v, want hooks_enabled = true", settings)
	}
}
