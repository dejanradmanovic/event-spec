package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dejanradmanovic/event-spec/codegen/audit"
	"github.com/dejanradmanovic/event-spec/registry"
	"github.com/dejanradmanovic/event-spec/spec"
)

// uploadAudit sends the report of the code in dir to the server, and returns what to tell the
// user about it.
func uploadAudit(ctx context.Context, cfg *spec.WorkspaceConfig, report *audit.Report, dir, branch string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	body := report.JSON()
	if err := describeCommit(ctx, &body, dir, branch); err != nil {
		return "", err
	}
	body.CLIVersion = version

	client, err := serverClient(cfg)
	if err != nil {
		return "", err
	}
	result, err := client.UploadAuditReport(ctx, body)
	if errors.Is(err, registry.ErrNotFound) {
		return "", whyNotFound(ctx, cfg, report.Source)
	}
	if err != nil {
		return "", err
	}
	switch {
	case result.Stored:
		return fmt.Sprintf("uploaded the report of %s on %s to %s", shortCommit(body.Commit), body.Branch, cfg.Registry.URL), nil
	case result.Commit == body.Commit:
		return fmt.Sprintf("the server has this report of %s already", shortCommit(body.Commit)), nil
	default:
		return fmt.Sprintf("the server keeps the report it has: %s is newer than %s on %s",
			shortCommit(result.Commit), shortCommit(body.Commit), result.Branch), nil
	}
}

// whyNotFound tells a source that isn't on the server from a server without the endpoint.
func whyNotFound(ctx context.Context, cfg *spec.WorkspaceConfig, source string) error {
	client, err := serverClient(cfg)
	if err != nil {
		return err
	}
	sources, err := client.Sources(ctx)
	if err != nil {
		return fmt.Errorf("list sources: %w", err)
	}
	for _, one := range sources {
		if one.Name == source {
			return fmt.Errorf("the server at %s doesn't take audit reports yet: update it", cfg.Registry.URL)
		}
	}
	return fmt.Errorf("the server at %s has no source %q: add it there first", cfg.Registry.URL, source)
}

// describeCommit adds the commit and branch of the code in dir, and makes the files relative
// to the root of its repository.
func describeCommit(ctx context.Context, report *registry.AuditReport, dir, branch string) error {
	head, err := gitOutput(ctx, dir, "log", "-1", "--no-show-signature", "--format=%H %ct")
	if err != nil {
		return fmt.Errorf("read the commit: %w", err)
	}
	commit, seconds, _ := strings.Cut(head, " ")
	unix, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil {
		return fmt.Errorf("read the commit: git answered %q", head)
	}
	report.Commit, report.CommitTime = commit, time.Unix(unix, 0).UTC()

	if report.Branch = branch; branch == "" {
		if report.Branch = currentBranch(ctx, dir); report.Branch == "" {
			return errors.New("no branch is checked out: name it with --branch")
		}
	}

	prefix, err := gitOutput(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil {
		return fmt.Errorf("find the root of the repository: %w", err)
	}
	inRepository := func(locations []registry.AuditLocation) {
		for i := range locations {
			file := locations[i].File
			if rel, err := filepath.Rel(dir, file); err == nil {
				file = path.Join(prefix, filepath.ToSlash(rel))
			}
			locations[i].File = file
		}
	}
	for _, used := range report.Used {
		inRepository(used.Locations)
	}
	for _, rogue := range report.Rogue {
		inRepository(rogue.Locations)
	}
	return nil
}

// currentBranch is the branch that is checked out, or the one that a CI job is for, as those
// often check out only the commit. It is empty when neither is known.
func currentBranch(ctx context.Context, dir string) string {
	if branch, err := gitOutput(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		return branch
	}
	if os.Getenv("GITHUB_REF_TYPE") == "branch" {
		if head := os.Getenv("GITHUB_HEAD_REF"); head != "" { // a pull request's
			return head
		}
		return os.Getenv("GITHUB_REF_NAME")
	}
	return os.Getenv("CI_COMMIT_BRANCH") // GitLab
}

// gitOutput runs git in dir without the GIT_* variables, which a git hook sets to its own
// repository. See gitEnv in registry/git/resolver.go.
func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "GIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return "", errors.New(strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func shortCommit(commit string) string {
	return commit[:min(len(commit), 7)]
}
