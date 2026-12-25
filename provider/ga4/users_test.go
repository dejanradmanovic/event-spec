package ga4

import "testing"

func TestUsers_forgetsLeastRecentlyUsed(t *testing.T) {
	u := newUsers(2)
	u.merge("u:a", map[string]any{"plan": "pro"})
	u.merge("u:b", map[string]any{"plan": "team"})
	_ = u.get("u:a") // a is now more recent than b
	u.merge("u:c", map[string]any{"plan": "free"})
	if u.get("u:b") != nil {
		t.Error("b, the least recently used, was kept")
	}
	if u.get("u:a")["plan"] != "pro" || u.get("u:c")["plan"] != "free" {
		t.Error("a or c was forgotten")
	}
	u.merge("u:a", map[string]any{"seats": 3})
	if got := u.get("u:a"); got["plan"] != "pro" || got["seats"] != 3 {
		t.Errorf("merge: %v", got)
	}
	if u.get("") != nil || userKey("", "") != "" {
		t.Error("an empty key matched")
	}
}
