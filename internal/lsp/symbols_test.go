package lsp

import (
	"reflect"
	"testing"
)

func TestWorkspaceSymbols(t *testing.T) {
	dir, ws := workspace(t)
	index := Catalog{
		Events: []CatalogEvent{{Namespace: "shop", Name: "order_placed", EventName: "Order Placed", Versions: []CatalogVersion{
			{Version: "1-0-0", Status: "active", URI: "file:///w/specs/shop/order_placed/1-0-0.yaml"},
			{Version: "1-1-0", Status: "draft", URI: "file:///w/specs/shop/order_placed/1-1-0.yaml"},
		}}, {Namespace: "auth", Name: "signed_in", Versions: []CatalogVersion{
			// Only in a git cache or on a server: no file to open.
			{Version: "1-0-0", Status: "active", URI: "event-spec:/git/auth/signed_in/1-0-0.yaml", ReadOnly: true},
		}}},
		Sources:      []CatalogSource{{Name: "web", Language: "typescript", URI: "file:///w/sources/web.yaml"}},
		Destinations: []CatalogDestination{{Name: "ga4", Provider: "ga4", URI: "file:///w/destinations/ga4.yaml"}},
	}
	c := start(t, Config{Workspace: ws, Index: func() (Catalog, error) { return index, nil }})
	resp := c.request("initialize", map[string]any{"rootUri": pathToURI(dir)})
	if resp["result"].(map[string]any)["capabilities"].(map[string]any)["workspaceSymbolProvider"] != true {
		t.Error("no workspaceSymbolProvider")
	}
	c.notify("initialized", map[string]any{})

	symbols := func(query string) []string {
		resp := c.request("workspace/symbol", map[string]any{"query": query})
		if resp["error"] != nil {
			t.Fatalf("workspace/symbol: %v", resp["error"])
		}
		var out []string
		for _, s := range resp["result"].([]any) {
			m := s.(map[string]any)
			out = append(out, m["name"].(string)+" | "+m["containerName"].(string)+" | "+m["location"].(map[string]any)["uri"].(string))
		}
		return out
	}
	want := []string{
		"shop/order_placed 1-1-0 | event, draft: Order Placed | file:///w/specs/shop/order_placed/1-1-0.yaml",
		"shop/order_placed 1-0-0 | event, active: Order Placed | file:///w/specs/shop/order_placed/1-0-0.yaml",
		"web | source, typescript | file:///w/sources/web.yaml",
		"ga4 | destination, ga4 | file:///w/destinations/ga4.yaml",
	}
	if got := symbols(""); !reflect.DeepEqual(got, want) {
		t.Errorf("symbols = %v, want %v", got, want)
	}
	if got := symbols("ORDpl 110"); !reflect.DeepEqual(got, want[:1]) {
		t.Errorf("symbols for a fuzzy query = %v", got)
	}
	if got := symbols("nothing"); len(got) != 0 {
		t.Errorf("symbols for no match = %v", got)
	}
}

func TestNoWorkspaceSymbolsWithoutAnIndex(t *testing.T) {
	dir, ws := workspace(t)
	c := start(t, Config{Workspace: ws})
	resp := c.request("initialize", map[string]any{"rootUri": pathToURI(dir)})
	if _, ok := resp["result"].(map[string]any)["capabilities"].(map[string]any)["workspaceSymbolProvider"]; ok {
		t.Error("workspaceSymbolProvider without an index")
	}
}
