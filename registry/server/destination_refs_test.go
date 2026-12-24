package server_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/registry/server"
	"github.com/dejanradmanovic/event-spec/spec"
)

func TestServer_SourceDestinationsMustExist(t *testing.T) {
	ts, st := newTestSrvWithConfig(t, server.Config{})
	st.dests = map[string]*spec.DestinationDef{"amplitude": {Name: "amplitude", Provider: "amplitude"}}

	resp := postJSON(t, ts, "/v1/admin/sources", "admin-tok", spec.SourceDef{
		Name: "api", Language: "go", Destinations: []string{"amplitude", "amplitdue"},
	})
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `no destination is named \"amplitdue\"`) {
		t.Fatalf("want 400 naming the destination, got %d: %s", resp.StatusCode, body)
	}

	resp = postJSON(t, ts, "/v1/admin/sources", "admin-tok", spec.SourceDef{
		Name: "api", Language: "go", Destinations: []string{"amplitude"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("a source naming an existing destination: want 201, got %d", resp.StatusCode)
	}
}

func TestServer_EventDestinationsMustBeASourcesDestination(t *testing.T) {
	ts, st := newTestSrvWithConfig(t, server.Config{})
	st.dests = map[string]*spec.DestinationDef{
		"amplitude": {Name: "amplitude", Provider: "amplitude"},
		"relay":     {Name: "relay", Provider: "event-spec"},
	}
	st.sources["web-app"].Events = []string{"ecommerce/**"}
	st.sources["web-app"].Destinations = []string{"amplitude"}
	event := func(dest string) spec.EventDef {
		return spec.EventDef{
			Namespace: "ecommerce", Name: "cart_viewed", EventName: "Cart Viewed",
			Version: "1-0-0", Status: spec.StatusActive, Type: spec.TypeTrack,
			Destinations: []string{dest},
		}
	}

	resp := postJSON(t, ts, "/v1/events", "publish-tok", event("relay"))
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "not a destination of any source that sends this event (web-app)") {
		t.Fatalf("REST publish: want 400 naming the source, got %d: %s", resp.StatusCode, body)
	}

	// The UI form refuses it too, and shows why.
	form := url.Values{"spec_yaml": {`namespace: ecommerce
name: cart_viewed
event_name: "Cart Viewed"
version: "1-0-0"
status: active
type: track
destinations: [relay]
`}}
	page := postUIForm(t, ts, "/ui/events/new", "publish-tok", form)
	if !strings.Contains(page, "not a destination of any source that sends this event") {
		t.Errorf("UI publish: want the form to show the error, got: %.300s", page)
	}

	resp = postJSON(t, ts, "/v1/events", "publish-tok", event("amplitude"))
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("an event naming its source's destination: want 201, got %d", resp.StatusCode)
	}
}

func TestServer_UIAppDestinationsMustExist(t *testing.T) {
	ts, _ := newTestSrvWithConfig(t, server.Config{})
	form := url.Values{"spec_yaml": {"name: api\nlanguage: go\ndestinations: [nowhere]\n"}}
	page := postUIForm(t, ts, "/ui/settings/apps/new", "admin-tok", form)
	if !strings.Contains(page, `no destination is named &#34;nowhere&#34;`) && !strings.Contains(page, `no destination is named "nowhere"`) {
		t.Errorf("want the form to show the error, got: %.300s", page)
	}
}

// postUIForm posts an admin UI form and returns the page it renders. A redirect, which
// means the form was accepted, fails the test.
func postUIForm(t *testing.T, srv *httptest.Server, path, token string, form url.Values) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "_esui", Value: token})
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusFound {
		t.Fatalf("%s: the form was accepted", path)
	}
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}
