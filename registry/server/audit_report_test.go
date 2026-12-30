package server_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/registry"
	"github.com/dejanradmanovic/event-spec/registry/server"
	"github.com/dejanradmanovic/event-spec/registry/server/client"
	"github.com/dejanradmanovic/event-spec/spec"
)

// auditServer has the sources web and ios, and the events shop/item_viewed, shop/cart_viewed,
// shop/promo_seen and shop/new_one. It returns a client for each role.
func auditServer(t *testing.T) (url string, admin, publisher, viewer *client.Client, viewerKey, adminKey string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "r.db?_pragma=busy_timeout(5000)"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srv, err := server.NewSQL(db, "sqlite", server.Config{})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	ctx := t.Context()
	key := func(c *client.Client, role string) string {
		k, err := c.CreateAPIKey(ctx, role, role, "")
		if err != nil {
			t.Fatal(err)
		}
		return k.Key
	}
	with := func(key string) *client.Client {
		return client.New(client.Config{BaseURL: ts.URL, APIKey: key})
	}
	adminKey = key(with(""), "admin")
	admin = with(adminKey)
	publisher, viewerKey = with(key(admin, "publisher")), key(admin, "viewer")
	viewer = with(viewerKey)
	for _, name := range []string{"web", "ios"} {
		if _, err := admin.CreateApp(ctx, spec.SourceDef{Name: name, Language: "swift"}); err != nil {
			t.Fatal(err)
		}
	}
	for name, eventName := range map[string]string{
		"item_viewed": "Item Viewed", "cart_viewed": "Cart Viewed", "promo_seen": "Promo Seen", "new_one": "New One",
	} {
		if err := admin.PublishEvent(ctx, spec.EventDef{
			Schema: spec.SchemaURL("event"), Namespace: "shop", Name: name, EventName: eventName,
			Version: "1-0-0", Status: spec.StatusActive, Type: spec.TypeTrack,
		}); err != nil {
			t.Fatal(err)
		}
	}
	return ts.URL, admin, publisher, viewer, viewerKey, adminKey
}

var commitTime = time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

// auditReport uses shop/item_viewed, sends shop/promo_seen past its wrapper, and doesn't have
// shop/cart_viewed.
func auditReport(source, commit string, at time.Time) registry.AuditReport {
	return registry.AuditReport{
		Source: source, Language: "swift", ScannedFiles: 2,
		Coverage: registry.AuditCoverage{TotalEvents: 3, UsedEvents: 1, UnusedEvents: 2, RogueEvents: 1, CoveragePct: 33.3},
		Used:     []registry.AuditUsed{{Event: "shop/item_viewed", Version: "1-0-0", Locations: []registry.AuditLocation{{File: "app/" + source + ".swift", Line: 7}}}},
		Unused:   []registry.AuditUnused{{Event: "shop/cart_viewed", Version: "1-0-0"}, {Event: "shop/promo_seen", Version: "1-0-0"}},
		Rogue:    []registry.AuditRogue{{EventName: "Promo Seen", Locations: []registry.AuditLocation{{File: "app/<raw>.swift", Line: 9}}}},
		Commit:   commit, CommitTime: at, Branch: "main", CLIVersion: "1.2.3",
	}
}

func TestAuditReport(t *testing.T) {
	_, admin, publisher, viewer, _, _ := auditServer(t)
	ctx := t.Context()
	upload := func(report registry.AuditReport, stored bool, commit string) {
		t.Helper()
		got, err := publisher.UploadAuditReport(ctx, report)
		if err != nil {
			t.Fatal(err)
		}
		if got.Stored != stored || got.Commit != commit {
			t.Errorf("%s: %+v", report.Commit, got)
		}
	}

	if _, err := viewer.AuditReport(ctx, "web"); !errors.Is(err, registry.ErrNotFound) {
		t.Error(err)
	}
	if _, err := viewer.UploadAuditReport(ctx, auditReport("web", "a", commitTime)); err == nil || !strings.Contains(err.Error(), "requires role publisher") {
		t.Error(err)
	}
	if _, err := publisher.UploadAuditReport(ctx, auditReport("nobody", "a", commitTime)); !errors.Is(err, registry.ErrNotFound) {
		t.Error(err)
	}

	first := auditReport("web", "a", commitTime)
	upload(first, true, "a")
	got, err := viewer.AuditReport(ctx, "web")
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(got.UploadedAt) > time.Minute || got.Commit != "a" || !got.CommitTime.Equal(commitTime) || got.Branch != "main" ||
		got.CLIVersion != "1.2.3" || got.Used[0].Locations[0].File != "app/web.swift" || got.Rogue[0].EventName != "Promo Seen" {
		t.Errorf("%+v", got)
	}

	// The same commit changes nothing, unless the report differs: the specs can have changed.
	upload(first, false, "a")
	changed := auditReport("web", "a", commitTime)
	changed.Unused = changed.Unused[:1]
	upload(changed, true, "a")

	upload(auditReport("web", "b", commitTime.Add(time.Hour)), true, "b")
	// Such as a job that is run again, or that took longer than the one of the next commit.
	upload(first, false, "b")
	other := auditReport("web", "old", commitTime.Add(-time.Hour))
	other.Branch = "release"
	upload(other, true, "old")

	// A commit from the future doesn't keep the next ones out.
	upload(auditReport("web", "future", time.Now().Add(100*time.Hour)), true, "future")
	upload(auditReport("web", "next", time.Now().Add(time.Second)), true, "next")

	// The other source has a report of its own, which goes away with the source.
	upload(auditReport("ios", "i", commitTime), true, "i")
	if err := admin.DeleteApp(ctx, "ios"); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.CreateApp(ctx, spec.SourceDef{Name: "ios", Language: "swift"}); err != nil {
		t.Fatal(err)
	}
	if _, err := viewer.AuditReport(ctx, "ios"); !errors.Is(err, registry.ErrNotFound) {
		t.Error(err)
	}
}

func TestAuditReportsAtTheSameTime(t *testing.T) {
	_, _, publisher, viewer, _, _ := auditServer(t)
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			report := auditReport("web", strconv.Itoa(i), commitTime.Add(time.Duration(i)*time.Minute))
			if _, err := publisher.UploadAuditReport(context.Background(), report); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got, err := viewer.AuditReport(t.Context(), "web"); err != nil || got.Commit != "9" {
		t.Errorf("%v %+v", err, got)
	}
}

func TestAuditReportRefused(t *testing.T) {
	url, _, _, _, _, adminKey := auditServer(t)
	for body, want := range map[string]string{
		"{":                                     "400 invalid JSON",
		"{}":                                    "400 commit, commit_time and branch are required",
		`{"source":"ios"}`:                      "400 the report is of another source, ios",
		`{"commit_time":"today"}`:               "400 invalid JSON",
		`"` + strings.Repeat("x", 11<<20) + `"`: "413 the report is larger than 10 MB",
		`{"commit":"a","branch":"b","commit_time":"2026-01-01T00:00:00Z","later":1}`: "200 ",
	} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, url+"/v1/sources/web/audit", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+adminKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		answer, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		status, text, _ := strings.Cut(want, " ")
		if strconv.Itoa(resp.StatusCode) != status || !strings.Contains(string(answer), text) {
			t.Errorf("%.80s: %d %s", body, resp.StatusCode, answer)
		}
	}
}

func TestAuditReportInUI(t *testing.T) {
	url, _, publisher, _, viewerKey, adminKey := auditServer(t)
	page := func(key, path string) string {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url+path, http.NoBody)
		req.AddCookie(&http.Cookie{Name: "_esui", Value: key})
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "</html>") {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
		}
		return string(body)
	}
	check := func(html string, want, not []string) {
		t.Helper()
		for _, one := range want {
			if !strings.Contains(html, one) {
				t.Errorf("no %q", one)
			}
		}
		for _, one := range not {
			if strings.Contains(html, one) {
				t.Errorf("%q is there", one)
			}
		}
	}

	// Without a report, nothing is said about the code.
	check(page(viewerKey, "/ui/events?code=unused"), []string{"item_viewed"}, []string{"Used in", "Not found in the code"})
	check(page(viewerKey, "/ui/events/shop/item_viewed"), nil, []string{"Where It Is Used"})
	check(page(adminKey, "/ui/settings/apps/web"), nil, []string{"Audit Report"})

	if _, err := publisher.UploadAuditReport(t.Context(), auditReport("web", "0123456789", commitTime)); err != nil {
		t.Fatal(err)
	}
	check(page(viewerKey, "/ui/events"), []string{"Used in", `<span class="es-tag">web</span>`, "In no report"}, nil)
	// An event that is only sent with a raw call is in the code.
	check(page(viewerKey, "/ui/events?code=unused"), []string{"cart_viewed", "new_one"}, []string{"item_viewed", "promo_seen"})

	check(page(viewerKey, "/ui/events/shop/item_viewed"), []string{"Where It Is Used", "app/web.swift:7", ">0123456<", "on main", "No report yet from: ios."}, []string{"raw track call", "Not found<"})
	check(page(viewerKey, "/ui/events/shop/promo_seen"), []string{"app/&lt;raw&gt;.swift:9", "raw track call"}, []string{"Not found<"})
	check(page(viewerKey, "/ui/events/shop/cart_viewed"), []string{"Not found<"}, nil)
	check(page(viewerKey, "/ui/events/shop/new_one"), []string{"In no audit report"}, nil)
	check(page(adminKey, "/ui/settings/apps/web"), []string{"1 of 3 (33.3%)", "0123456", "1.2.3", "Promo Seen"}, nil)
}
