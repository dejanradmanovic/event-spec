package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	serverclient "github.com/dejanradmanovic/event-spec/registry/server/client"
	"github.com/dejanradmanovic/event-spec/testutil"
)

// uploadWorkspace is a serverWorkspace whose code is in the directory app/mobile of a git
// repository, on the branch main. The workspace's key is in KEY, and can only read.
func uploadWorkspace(t *testing.T, files map[string]string) (repo string, ts *httptest.Server) {
	t.Helper()
	for _, name := range []string{"GITHUB_REF_TYPE", "GITHUB_HEAD_REF", "GITHUB_REF_NAME", "CI_COMMIT_BRANCH"} {
		t.Setenv(name, "")
	}
	files["repo/app/mobile/src/a.ts"] = viewsItem + "client.track({ name: \"Raw\" });\n"
	ts = serverWorkspace(t, files)
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repo = filepath.Join(root, "repo")
	testutil.RunGit(t, repo, "init", "-q", "-b", "main")
	testutil.RunGit(t, repo, "add", ".")
	testutil.RunGit(t, repo, "commit", "-q", "-m", "one")
	return repo, ts
}

// makePublisher replaces the workspace's key by a publisher's, and returns a client with it.
func makePublisher(t *testing.T, ts *httptest.Server, adminKey string) *serverclient.Client {
	t.Helper()
	key, err := serverclient.New(serverclient.Config{BaseURL: ts.URL, APIKey: adminKey}).CreateAPIKey(context.Background(), "publisher", "p", "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("event-spec.yaml")
	if err != nil {
		t.Fatal(err)
	}
	data = regexp.MustCompile(`api_key: .*`).ReplaceAll(data, []byte("api_key: "+key.Key))
	if err := os.WriteFile("event-spec.yaml", data, 0o600); err != nil {
		t.Fatal(err)
	}
	return serverclient.New(serverclient.Config{BaseURL: ts.URL, APIKey: key.Key})
}

func exitCode(err error) int {
	var code *exitCodeError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &code):
		return code.code
	}
	return 1
}

func TestAuditUpload(t *testing.T) {
	repo, ts := uploadWorkspace(t, map[string]string{})
	c := makePublisher(t, ts, workspaceAdminKey)

	for _, path := range []string{"repo/app/mobile", filepath.Join(repo, "app", "mobile")} {
		stdout, stderr, err := runAudit(t, "web", "--path", path, "--upload", "--report", "json")
		if err != nil || !strings.HasPrefix(stdout, "{") || strings.Contains(stdout, "commit") {
			t.Fatalf("%v %s %s", err, stderr, stdout)
		}
		if path == "repo/app/mobile" && !strings.Contains(stderr, "uploaded the report of ") {
			t.Error(stderr)
		}
		if path != "repo/app/mobile" && !strings.Contains(stderr, "already") {
			t.Errorf("the second upload isn't the same: %s", stderr)
		}
	}
	report, err := c.AuditReport(t.Context(), "web")
	if err != nil {
		t.Fatal(err)
	}
	head, err := testutil.GitCommand(t.Context(), repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	if report.Commit != strings.TrimSpace(string(head)) || report.Branch != "main" || report.CLIVersion != version ||
		report.Used[0].Locations[0].File != "app/mobile/src/a.ts" || report.Rogue[0].Locations[0].File != "app/mobile/src/a.ts" {
		t.Errorf("%+v", report)
	}

	// CI jobs often check out a commit without its branch.
	testutil.RunGit(t, repo, "checkout", "-q", "--detach")
	testutil.RunGit(t, repo, "commit", "-q", "--allow-empty", "-m", "two")
	args := []string{"web", "--path", "repo", "--upload"}
	if _, _, err := runAudit(t, args...); exitCode(err) != 2 || !strings.Contains(err.Error(), "name it with --branch") {
		t.Error(err)
	}
	for _, one := range []struct {
		env    map[string]string
		args   []string
		branch string
	}{
		{map[string]string{"CI_COMMIT_BRANCH": "gitlab"}, nil, "gitlab"},
		{map[string]string{"GITHUB_REF_TYPE": "tag", "GITHUB_REF_NAME": "v1"}, []string{"--branch", "said"}, "said"},
		{map[string]string{"GITHUB_REF_TYPE": "branch", "GITHUB_REF_NAME": "github"}, nil, "github"},
	} {
		for name, value := range one.env {
			t.Setenv(name, value)
		}
		if _, _, err := runAudit(t, append(args, one.args...)...); err != nil {
			t.Fatal(err)
		}
		if report, err := c.AuditReport(t.Context(), "web"); err != nil || report.Branch != one.branch {
			t.Errorf("%v %+v", err, report)
		}
	}
}

func TestAuditUploadFails(t *testing.T) {
	_, ts := uploadWorkspace(t, map[string]string{
		"sources/new.yaml": "name: new\nlanguage: typescript\nevents: [\"shop/**\"]\n",
		"empty/a.txt":      "",
	})
	args := []string{"web", "--path", "repo", "--upload"}

	// The audit passed, which the exit code tells from one that didn't.
	stdout, _, err := runAudit(t, args...)
	if exitCode(err) != 2 || !strings.Contains(err.Error(), "the audit passed, but its report was not uploaded: forbidden: requires role publisher") || !strings.Contains(stdout, "USED (1") {
		t.Errorf("%v %s", err, stdout)
	}
	makePublisher(t, ts, workspaceAdminKey)

	// A failed audit is uploaded, and fails as it does without the upload.
	_, stderr, err := runAudit(t, "web", "--path", "repo", "--upload", "--coverage-min", "101")
	if exitCode(err) != 1 || !strings.Contains(stderr, "uploaded the report") {
		t.Errorf("%v %s", err, stderr)
	}
	_, stderr, err = runAudit(t, "new", "--path", "repo", "--upload", "--coverage-min", "101")
	if exitCode(err) != 1 || !strings.Contains(stderr, "the report was not uploaded: ") {
		t.Errorf("%v %s", err, stderr)
	}

	if _, _, err := runAudit(t, "new", "--path", "repo", "--upload"); exitCode(err) != 2 || !strings.Contains(err.Error(), `has no source "new": add it there first`) {
		t.Error(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", "")
	if _, _, err := runAudit(t, "web", "--path", "empty", "--upload"); exitCode(err) != 2 || !strings.Contains(err.Error(), "read the commit: ") {
		t.Error(err)
	}

	for want, args := range map[string][]string{
		"--upload needs a source": {"--upload"},
		"--branch goes with":      {"web", "--branch", "x"},
	} {
		if _, _, err := runAudit(t, args...); exitCode(err) != 1 || !strings.Contains(err.Error(), want) {
			t.Error(err)
		}
	}

	// A server from before audit reports.
	inner := ts.Config.Handler
	ts.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/audit") {
			http.NotFound(w, r)
			return
		}
		inner.ServeHTTP(w, r)
	})
	if _, _, err := runAudit(t, args...); exitCode(err) != 2 || !strings.Contains(err.Error(), "doesn't take audit reports yet: update it") {
		t.Error(err)
	}
}

func TestAuditUploadNeedsServer(t *testing.T) {
	writeAuditWorkspace(t, "", "")
	if _, _, err := runAudit(t, "web", "--upload"); err == nil || !strings.Contains(err.Error(), "--upload requires registry.mode: server") {
		t.Error(err)
	}
}
