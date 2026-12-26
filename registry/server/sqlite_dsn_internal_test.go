package server

import "testing"

func TestSQLiteDSN(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"registry.db", "registry.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"},
		{"file:/data/registry.db?cache=shared", "file:/data/registry.db?cache=shared&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"},
		// An in-memory database has no WAL.
		{":memory:", ":memory:?_pragma=busy_timeout(5000)"},
		{"file:x?mode=memory", "file:x?mode=memory&_pragma=busy_timeout(5000)"},
		// What the DSN sets is kept.
		{"r.db?_pragma=busy_timeout(100)&_pragma=journal_mode(DELETE)", "r.db?_pragma=busy_timeout(100)&_pragma=journal_mode(DELETE)"},
	} {
		if got := sqliteDSN(tc.in); got != tc.want {
			t.Errorf("sqliteDSN(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
