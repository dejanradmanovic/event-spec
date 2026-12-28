package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const viewsItem = "analytics.shop.itemViewed({});\n"

func TestAuditServerRegistry(t *testing.T) {
	for name, one := range map[string]struct {
		files map[string]string
		args  []string
		want  string
	}{
		"no source":                {nil, nil, "(typescript)"},
		"the workspace's language": {map[string]string{"sources/app.yaml": "name: app\nlanguage: go\n"}, nil, "(go)"},
		"a source on the server":   {nil, []string{"web"}, "web (typescript)"},
		"a file counts instead":    {map[string]string{"sources/web.yaml": "name: web\nlanguage: python\n"}, []string{"web"}, "web (python)"},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"app/none.txt": ""}
			for path, text := range one.files {
				files[path] = text
			}
			serverWorkspace(t, files)
			stdout, stderr, err := runAudit(t, append(one.args, "--path", "app")...)
			// The deleted version doesn't count.
			if err != nil || !strings.Contains(stdout, one.want) || !strings.Contains(stdout, "1 defined, 0 used") {
				t.Fatalf("%v %s %s", err, stderr, stdout)
			}
			if strings.Contains(stdout, "Declared in") || !strings.Contains(stdout, "Version 1-0-0") {
				t.Errorf("no file declares the event: %s", stdout)
			}
		})
	}
}

func TestAuditServerRegistryFindsCalls(t *testing.T) {
	serverWorkspace(t, map[string]string{"app/a.ts": viewsItem})
	for _, args := range [][]string{nil, {"web"}} {
		stdout, stderr, err := runAudit(t, append(args, "--path", "app", "--report", "json", "--coverage-min", "100")...)
		var report struct {
			Coverage struct {
				Used int `json:"used_events"`
			}
		}
		if err != nil || json.Unmarshal([]byte(stdout), &report) != nil || report.Coverage.Used != 1 {
			t.Errorf("%v: %v %s %s", args, err, stderr, stdout)
		}
	}
}

func TestAuditServerRegistryFails(t *testing.T) {
	ts := serverWorkspace(t, map[string]string{"sources/broken.yaml": "name: [\n"})
	if _, _, err := runAudit(t, "nobody"); err == nil || !strings.Contains(err.Error(), `source "nobody" is neither in ./sources nor on the server`) {
		t.Error(err)
	}
	// The server's copy doesn't hide a file that can't be read.
	if _, _, err := runAudit(t, "broken"); err == nil || !strings.Contains(err.Error(), "parse") {
		t.Error(err)
	}
	ts.Close()
	for _, args := range [][]string{nil, {"web"}} {
		if _, _, err := runAudit(t, args...); err == nil {
			t.Errorf("%v: it said nothing about a server that is down", args)
		}
	}
}
