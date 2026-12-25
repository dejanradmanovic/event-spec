package server_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/registry/server"
)

func TestAdminDestinationsRejectAConfigTheProviderCantUse(t *testing.T) {
	ts, _ := newTestSrv(t)
	for _, tt := range []struct{ method, path, body string }{
		{http.MethodPost, "/v1/admin/destinations", `{"name":"ga4","provider":"ga4","config":{"api_key":"s"}}`},
		{http.MethodPut, "/v1/admin/destinations/ga4", `{"provider":"ga4","config":{"api_key":"s"}}`},
	} {
		code, msg := postRaw(t, ts, tt.method, tt.path, "admin-tok", "application/json", tt.body)
		if code != http.StatusBadRequest || !strings.Contains(msg, "measurement_id") {
			t.Errorf("%s %s = %d %q, want 400 naming measurement_id", tt.method, tt.path, code, msg)
		}
	}
	body := `{"name":"ga4","provider":"ga4","config":{"api_key":"${GA4_SECRET}","measurement_id":"G-X"}}`
	if code, msg := postRaw(t, ts, http.MethodPost, "/v1/admin/destinations", "admin-tok", "application/json", body); code != http.StatusCreated {
		t.Errorf("create = %d %q, want 201", code, msg)
	}
}

func TestServer_UIDestinationFormRejectsAConfigTheProviderCantUse(t *testing.T) {
	ts, _ := newTestSrvWithConfig(t, server.Config{})
	form := url.Values{"spec_yaml": {"name: ga4\nprovider: ga4\nconfig:\n  api_key: s\n"}}
	page := postUIForm(t, ts, "/ui/settings/destinations/new", "admin-tok", form)
	if !strings.Contains(page, "measurement_id (a web data stream) or firebase_app_id") {
		t.Errorf("want the form to show the error, got: %.300s", page)
	}
}
