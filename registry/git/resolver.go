// Package git implements a Registry backed by a remote git repository.
// Pull clones or fetches the remote into a local cache; all subsequent
// registry operations read from that cache via the local package.
package git

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/mattn/go-isatty"

	"github.com/dejanradmanovic/event-spec/internal/gitref"
	"github.com/dejanradmanovic/event-spec/registry"
	"github.com/dejanradmanovic/event-spec/registry/local"
	"github.com/dejanradmanovic/event-spec/spec"
)

// Config configures the remote git registry.
type Config struct {
	// Remote is the git clone URL of the shared tracking-plan repository.
	Remote string
	// Branch to track. Defaults to "main". Each pull moves the cache to the
	// remote tip of this branch, never to a local branch of the same name.
	Branch string
	// Ref optionally overrides Branch with an exact commit SHA or tag to pin
	// to. It is resolved against the remote — in order, refs/tags/<Ref>,
	// refs/remotes/origin/<Ref>, then <Ref> as a commit SHA — so a Ref naming
	// a branch follows that branch instead of freezing on the local copy a
	// clone left behind (#211), while a tag still wins over a branch of the
	// same name, as it does in git. A tag and a branch of one name at
	// different commits is refused rather than guessed at. Setting Ref also
	// makes the first clone a full one, since a shallow clone holds neither an
	// older commit nor any tag.
	Ref string
	// PullRef is checked out by a pull in place of Ref, to look at another version. The cache
	// still counts as the one for Ref or Branch.
	PullRef string
	// CacheDir is the local directory where the repo is cloned.
	// Defaults to ~/.event-spec/cache/<sha12-of-Remote>.
	CacheDir string
	// SpecsDir is the path to the specs directory within the remote repo.
	// Defaults to "specs".
	SpecsDir string
	// SourcesDir and DestinationsDir are always local to the consuming repo.
	SourcesDir      string
	DestinationsDir string
	// Force removes CacheDir before cloning, forcing a fresh clone.
	// Useful after a remote force-push or corrupted cache.
	Force bool
}

func (c Config) branch() string {
	if c.Branch != "" {
		return c.Branch
	}
	return "main"
}

// checkoutRef is the ref a pull checks out, empty to follow the branch.
func (c Config) checkoutRef() string {
	if c.PullRef != "" {
		return c.PullRef
	}
	return c.Ref
}

func (c Config) specsDir() string {
	if c.SpecsDir != "" {
		return c.SpecsDir
	}
	return "specs"
}

func (c Config) cacheDir() string {
	if c.CacheDir != "" {
		return c.CacheDir
	}
	home, _ := os.UserHomeDir()
	h := sha256.Sum256([]byte(c.Remote))
	return filepath.Join(home, ".event-spec", "cache", fmt.Sprintf("%x", h[:6]))
}

// Resolver is the remote-git Registry implementation.
// It delegates all reads to an inner local.Resolver built from the cache.
// Pull must be called at least once before the first use.
type Resolver struct {
	cfg Config

	mu    sync.RWMutex
	inner *local.Resolver
}

// New creates a Resolver and loads the index from the local cache.
// Returns an error if the cache does not exist, or is for another ref or branch
// than cfg has — run event-spec pull first.
func New(cfg Config) (*Resolver, error) {
	if err := CheckCache(cfg); err != nil {
		return nil, err
	}
	r := &Resolver{cfg: cfg}
	if err := r.loadFromCache(); err != nil {
		return nil, err
	}
	return r, nil
}

// NewWithPull creates a Resolver, calls Pull to clone or update the cache,
// then loads the index. Use this when you want a single call that handles
// first-time setup (e.g. in the event-spec pull CLI command).
func NewWithPull(ctx context.Context, cfg Config) (*Resolver, error) {
	r := &Resolver{cfg: cfg}
	if err := r.Pull(ctx); err != nil {
		return nil, err
	}
	return r, nil
}

// Pull clones the remote repository on first call, or fetches on subsequent
// calls, then checks the cache out at the configured branch or ref, resolved
// against the remote and always left detached. After a successful pull the
// in-memory index is rebuilt from the updated cache.
func (r *Resolver) Pull(ctx context.Context) error {
	// Checked before anything is cloned: a value that cannot name a ref or a
	// commit is a config mistake, and a pinned config clones the whole
	// history, so finding out after the clone would be an expensive way to
	// learn it.
	if err := r.cfg.checkConfig(); err != nil {
		return err
	}

	cacheDir := r.cfg.cacheDir()

	if err := os.MkdirAll(filepath.Dir(cacheDir), 0o755); err != nil {
		return fmt.Errorf("create cache parent dir: %w", err)
	}

	if r.cfg.Force {
		if err := os.RemoveAll(cacheDir); err != nil {
			return fmt.Errorf("remove cache for force re-clone: %w", err)
		}
	}

	if _, err := os.Stat(filepath.Join(cacheDir, ".git")); os.IsNotExist(err) {
		if err := r.runGit(ctx, r.cloneArgs(cacheDir)...); err != nil {
			return fmt.Errorf("git clone: %w", err)
		}
		// The clone is at the branch until the checkout below, which a ref that can't be
		// resolved never gets to.
		if err := notePin(cacheDir, ""); err != nil {
			return err
		}
	} else {
		if err := r.runGit(ctx, append([]string{"-C", cacheDir, "fetch", "origin"}, progressArgs()...)...); err != nil {
			return fmt.Errorf("git fetch: %w", err)
		}
		r.fetchPinnedTag(ctx, cacheDir)
	}

	// Both paths end the same way, so the cache is a detached snapshot of a
	// remote-resolved revision whether it was just cloned or just fetched.
	// The SHA is checked out rather than the ref name resolveCheckoutRef
	// matched, so the commit this pull indexes is exactly the one the
	// ambiguity check above passed judgement on.
	sha, err := r.resolveCheckoutRef(ctx, cacheDir)
	if err != nil {
		return err
	}
	if err := notePin(cacheDir, ""); err != nil {
		return err
	}
	// --detach is also what keeps git's detached-HEAD advice off the user's
	// terminal: git prints that paragraph when a plain checkout of a commit
	// leaves a branch behind, never when the detaching was asked for.
	if err := r.runGit(ctx, "-C", cacheDir, "checkout", "--detach", sha); err != nil {
		return fmt.Errorf("git checkout %s: %w", sha, err)
	}
	if err := notePin(cacheDir, r.cfg.pin()); err != nil {
		return err
	}

	return r.loadFromCache()
}

// cloneArgs builds the argv for the first clone. --depth 1 is used only when
// no Ref is configured: a shallow clone contains just the tip of the tracked
// branch, which is exactly what a pin to an older commit or to a tag outside
// that branch is not, so a pinned config pays for a full clone instead of
// failing to resolve its own pin on a fresh cache.
func (r *Resolver) cloneArgs(cacheDir string) []string {
	args := append([]string{"clone"}, progressArgs()...)
	if r.cfg.checkoutRef() == "" {
		args = append(args, "--depth", "1")
	}
	// checkConfig has refused values git could read as options; "--" makes sure.
	return append(args, "--branch", r.cfg.branch(), "--", r.cfg.Remote, cacheDir)
}

// progressArgs asks git for the progress it shows in a terminal. Git itself sees the pipe that
// runGit reads its output from.
func progressArgs() []string {
	if isatty.IsTerminal(os.Stderr.Fd()) || isatty.IsCygwinTerminal(os.Stderr.Fd()) {
		return []string{"--progress"}
	}
	return nil
}

// fetchPinnedTag fetches the one tag a configured Ref could name, so that the
// tag side of resolveCheckoutRef's agreement check is as fresh as the branch
// side. git only auto-follows tags that point into the history it just
// fetched, so a tag on a commit no branch reaches never arrives on its own,
// the tag candidate stays empty, and a branch pushed under that tag's name
// wins by default (#211).
//
// Three deliberate choices, each of which an earlier round got wrong:
//
// Gated on Ref, because the Ref == "" path of resolveCheckoutRef returns
// before any tag is probed. A branch-tracking cache has no use for tags, and
// fetching them drags in the commits they point at, which silently de-shallows
// the --depth 1 cache that path is built on.
//
// One tag wide, not --tags. The refspec must stay unforced — that is what
// stops an upstream tag move from retargeting a pin the cache already holds —
// but git reports a refused tag update as a failed ref update and exits
// non-zero, so a whole-namespace "fetch --tags" turned any cached tag moving
// anywhere on the remote into a hard failure of every later pull, including
// for configs that name no tag at all. Naming one tag means a pull can only
// ever be affected by the tag its own config asks for.
//
// The exit status is discarded, and only here. For this call a non-zero exit
// is an expected outcome rather than an error: "! [rejected] ... (would
// clobber existing tag)" is the no-retarget property doing its job, and a Ref
// that names a branch or a commit has no refs/tags/<Ref> upstream at all, so
// git exits 128 having correctly found nothing. Nothing downstream depends on
// this call having succeeded: resolveCheckoutRef reads the cache either way
// and reports exactly what it did and did not find, so a tag that genuinely
// could not be fetched surfaces as an error naming registry.ref rather than
// as a bare exit status. The branch fetch above keeps its error — that one is
// not expected to fail.
//
// Output goes nowhere for the same reason, and like every other git
// invocation in this package the environment is gitEnv(), so the #184 scrub
// applies here too.
func (r *Resolver) fetchPinnedTag(ctx context.Context, cacheDir string) {
	if r.cfg.checkoutRef() == "" {
		return
	}
	tag := "refs/tags/" + r.cfg.checkoutRef()
	cmd := exec.CommandContext(ctx, "git", "-C", cacheDir, "fetch", "origin", tag+":"+tag)
	cmd.Env = gitEnv()
	_ = cmd.Run()
}

// refCandidate is one revision resolveCheckoutRef probes for, together with
// what the cache resolved it to.
type refCandidate struct {
	// kind labels the candidate in an error: tag, branch or commit.
	kind string
	// rev is the revision handed to git, fully qualified wherever possible so
	// that a bare name cannot be re-interpreted on the way.
	rev string
	// sha is the commit rev resolved to, empty when it did not resolve.
	sha string
	// skip is why the candidate was not probed at all, empty when it was.
	skip string
}

// shaRe matches a full or abbreviated commit SHA, upper or lower case, both
// of which git resolves. A Ref is only tried as a commit when it looks like
// one: resolved bare against the cache, "HEAD" or "refs/heads/main" would
// name the stale local branch a clone leaves behind — the very ref #211 is
// about — through a spelling that never came from the remote.
var shaRe = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)

// checkConfig rejects a Remote that git would read as an option, which could
// run a command, and a Ref or a Branch that cannot name a ref or a commit,
// before Pull touches the network. Candidates 1 and 2 concatenate Ref into a
// revision *expression* handed to rev-parse, so without this "main~1" and
// friends resolved and quietly followed a moving branch, while
// docs/docs/registry/git.md promised they were refused. Branch is checked by
// the same rule: it reaches "clone --branch" and the ls-remote remedy probe,
// and an invalid value there used to come back as "the remote advertises no
// tag or branch of that name", which describes a value that is merely absent
// rather than one that could never exist.
//
// So nothing reaching a probe or a clone can begin with "-".
func (c Config) checkConfig() error {
	for _, v := range []struct {
		key, value string
		check      func(string) []string
	}{
		{"registry.remote", c.Remote, gitref.CheckRemote},
		{"registry.ref", c.checkoutRef(), gitref.CheckRef},
		{"registry.branch", c.Branch, gitref.CheckBranch},
	} {
		if why := v.check(v.value); why != nil {
			return invalidRefError{key: v.key, value: gitref.Redact(v.value), why: why}
		}
	}
	return nil
}

// resolveCheckoutRef returns the commit SHA Pull checks out, always a
// remote-resolved one. A bare local name must never be used: the local branch
// a clone creates is not advanced by a fetch, so checking out "main" pinned
// the cache to the first clone forever (#211).
//
// With no Ref the tracked branch's remote-tracking ref is used. With a Ref the
// candidates are refs/tags/<Ref>, then refs/remotes/origin/<Ref>, then <Ref>
// as a commit. The tag comes first because that is git's own precedence for a
// bare name (gitrevisions puts refs/tags before refs/heads and refs/remotes),
// which the bare "checkout <Ref>" this function replaced inherited; preferring
// the branch would let anyone able to push a branch named like a tag redirect
// every consumer pinned to that tag.
//
// Every candidate is probed, and every candidate that resolved must agree.
// Stopping at the first hit was not enough: git accepts a branch whose name
// is a full 40-hex string, and refs/remotes/origin/<Ref> is a candidate
// event-spec invents rather than one git would consider for a bare name, so a
// branch named after a pinned SHA used to win over the commit itself —
// shadowing the one spelling the ambiguity error recommends. Comparing all of
// them refuses that exactly as it refuses a tag/branch disagreement.
func (r *Resolver) resolveCheckoutRef(ctx context.Context, cacheDir string) (string, error) {
	if r.cfg.checkoutRef() == "" {
		branch := refCandidate{kind: "branch", rev: "refs/remotes/origin/" + r.cfg.branch()}
		sha, err := gitResolveCommit(ctx, cacheDir, branch.rev)
		if err != nil {
			return "", fmt.Errorf("resolve %s in the cache: %w", branch.rev, err)
		}
		branch.sha = sha
		if branch.sha == "" {
			return "", r.unresolvedRef(ctx, cacheDir, "registry.branch", r.cfg.branch(),
				[]refCandidate{branch})
		}
		return branch.sha, nil
	}

	candidates := []refCandidate{
		{kind: "tag", rev: "refs/tags/" + r.cfg.checkoutRef()},
		{kind: "branch", rev: "refs/remotes/origin/" + r.cfg.checkoutRef()},
		{kind: "commit", rev: r.cfg.checkoutRef()},
	}
	var resolved []refCandidate
	for i := range candidates {
		c := &candidates[i]
		if c.kind == "commit" && !shaRe.MatchString(c.rev) {
			c.skip = "not 7-40 hex digits, so not a commit SHA"
			continue
		}
		sha, err := gitResolveCommit(ctx, cacheDir, c.rev)
		if err != nil {
			return "", fmt.Errorf("resolve %s in the cache: %w", c.rev, err)
		}
		c.sha = sha
		if c.sha != "" {
			resolved = append(resolved, *c)
		}
	}

	if len(resolved) == 0 {
		return "", r.unresolvedRef(ctx, cacheDir, "registry.ref", r.cfg.checkoutRef(), candidates)
	}
	for _, c := range resolved[1:] {
		if c.sha != resolved[0].sha {
			return "", ambiguousRefError{ref: r.cfg.checkoutRef(), remote: gitref.Redact(r.cfg.Remote), resolved: resolved}
		}
	}
	// Every candidate that resolved named the same commit, so the order only
	// decides which name an error would have quoted, not what is checked out.
	return resolved[0].sha, nil
}

// refRemedy is what an unresolved-ref error can honestly say about fixing
// itself, decided by asking the remote rather than by inspecting the cache.
type refRemedy int

const (
	// remedyUnknown is "say nothing": the remote could not be asked.
	remedyUnknown refRemedy = iota
	// remedyAbsentOnRemote is a name the remote does not have — a typo, and
	// the one case where re-cloning is certain not to help.
	remedyAbsentOnRemote
	// remedyStaleCache is a ref the remote has and the cache's refspec never
	// asked for, which only a re-clone can add.
	remedyStaleCache
	// remedyShallowCommit is a SHA pin on a shallow cache: whether a re-clone
	// would reach that commit is not something ls-remote can answer, so the
	// remedy is offered as a possibility.
	remedyShallowCommit
)

// unresolvedRef builds the error for a configured ref that named no commit in
// the cache, with the remedy it can actually stand behind.
//
// Round 2 gated the "re-run with --force" remedy on the cache being shallow,
// and every cache an ordinary ref-less pull creates is shallow, so a typo
// still drew a confident instruction to re-clone that could not possibly
// help. "Would re-cloning find this?" is a question about the remote, so it
// is asked there, and only on this path — a pull that is going to succeed
// never pays for the round trip.
func (r *Resolver) unresolvedRef(ctx context.Context, cacheDir, key, value string, candidates []refCandidate) error {
	err := unresolvedRefError{
		key:        key,
		value:      value,
		remote:     gitref.Redact(r.cfg.Remote),
		candidates: candidates,
	}
	if err.remote != r.cfg.Remote {
		err.cacheDir = cacheDir
	}

	// A commit SHA is not a ref name, so ls-remote cannot speak to it: the
	// only honest statement left is about the cache's own depth.
	if shaRe.MatchString(value) {
		if gitIsShallow(ctx, cacheDir) {
			err.remedy = remedyShallowCommit
		}
		return err
	}

	refs, probeErr := gitRemoteRefs(ctx, cacheDir, r.cfg.Remote, value)
	switch {
	case probeErr != nil:
		// Offline, unauthenticated, or a git too old to ask: no remedy is
		// better than one that might be wrong.
	case len(refs) > 0:
		err.remedy, err.remoteRefs = remedyStaleCache, refs
	default:
		err.remedy = remedyAbsentOnRemote
	}
	return err
}

// unresolvedRefError is returned when none of the candidates for a configured
// registry.ref or registry.branch names a commit in the cache.
type unresolvedRefError struct {
	// key is the config key at fault, registry.ref or registry.branch.
	key string
	// value is the key's configured value.
	value string
	// remote is the clone URL, so the message says which remote was searched.
	remote string
	// cacheDir is set when remote isn't the whole URL because its credentials are hidden. The
	// cache has it, so a command for the reader can go through there.
	cacheDir string
	// candidates are the revisions that were looked for, in probe order.
	candidates []refCandidate
	// remedy is what the message may promise about fixing this.
	remedy refRemedy
	// remoteRefs are the fully qualified names the remote advertises for
	// value, set only for remedyStaleCache.
	remoteRefs []string
}

// Error renders the message one line at a time, exactly as
// strippedExecVarsHint does and for the same reason: event-spec cannot know
// the console width, a pull that fails inside a git hook or a CI log is often
// read somewhere that does not wrap at all, and the one-sentence form of this
// message broke mid-word at 80 columns (#206). Every line of prose stays
// under 80 runes, and every piece of user data — the remote URL, the
// configured value, each ref form — sits at the end of its own line, so the
// only thing a narrow console can ever fold is the datum, never the sentence
// explaining it, and a URL stays in one piece to be copied.
//
// The closing lines are whichever remedy refRemedy earned. Nothing promises a
// re-clone unless the remote was asked and answered that the ref is there.
func (e unresolvedRefError) Error() string {
	lines := []string{
		"cannot resolve " + e.key + " against the remote",
		"  " + e.key + ": " + e.value,
		"  remote: " + e.remote,
	}
	if len(e.candidates) > 1 {
		lines = append(lines, "looked for, in this order:")
	} else {
		lines = append(lines, "looked for:")
	}
	for _, c := range e.candidates {
		if c.skip != "" {
			lines = append(lines, fmt.Sprintf("  %-7s not tried: %s", c.kind, c.skip))
			continue
		}
		lines = append(lines, fmt.Sprintf("  %-7s %s", c.kind, c.rev))
	}

	switch e.remedy {
	case remedyAbsentOnRemote:
		list := "git ls-remote --heads --tags " + e.remote
		if e.cacheDir != "" {
			// With "/", the path works in every shell, on Windows too.
			list = `git -C "` + filepath.ToSlash(e.cacheDir) + `" ls-remote --heads --tags origin`
		}
		lines = append(lines,
			"the remote advertises no tag or branch of that name, so there is",
			"nothing a re-clone would find. list what it does have with",
			"  "+list)
	case remedyStaleCache:
		lines = append(lines, "the remote does advertise it")
		for _, ref := range e.remoteRefs {
			lines = append(lines, "  "+ref)
		}
		lines = append(lines,
			"but this cache does not have it and no fetch will add it, so",
			"re-run 'event-spec pull --force' to re-clone")
	case remedyShallowCommit:
		lines = append(lines,
			"this cache is shallow, holding only the tip of the tracked branch,",
			"and fetching that branch never deepens it. if the remote still has",
			"that commit, 'event-spec pull --force' will re-clone the full history")
	case remedyUnknown:
		lines = append(lines, "check "+e.key+" against what the remote actually has")
	}
	return strings.Join(lines, "\n")
}

// ambiguousRefError is returned when two of the revisions a registry.ref can
// mean — a tag, a remote branch, the commit itself — resolve to different
// commits.
type ambiguousRefError struct {
	ref    string
	remote string
	// resolved are the candidates that named a commit, in probe order, at
	// least two of which disagree.
	resolved []refCandidate
}

// Error is pre-wrapped line by line for the same reasons as
// unresolvedRefError.Error. Every SHA is named in full so the user can paste
// the one they meant straight into registry.ref, which is also the only
// spelling of a pin that nothing pushed to the remote can shadow — true
// because resolveCheckoutRef now compares the commit candidate too, so a
// branch named after a pinned SHA is refused here instead of silently
// preferred.
func (e ambiguousRefError) Error() string {
	lines := []string{
		"registry.ref is ambiguous on the remote",
		"  registry.ref: " + e.ref,
		"  remote: " + e.remote,
	}
	if e.namesCommit() {
		lines = append(lines,
			"it names a commit, and the remote also has a ref whose name is",
			"that commit's SHA, so the two can disagree:")
	} else {
		lines = append(lines, "a tag and a branch of that name point at different commits:")
	}
	for _, c := range e.resolved {
		lines = append(lines, fmt.Sprintf("  %-7s%s", c.kind, c.sha), "    "+c.rev)
	}
	if e.namesCommit() {
		// The stock closing advice below is "pin the SHA", which is already
		// what this user did, and the shadowing ref here need not be a branch
		// at all — so this shape gets the action that is actually open to
		// them instead.
		lines = append(lines,
			"a ref whose name is a commit SHA is nothing a tracking plan needs,",
			"and pinning harder cannot route around it: ask whoever can push to",
			"the remote to remove it")
	} else {
		lines = append(lines,
			"event-spec resolves a tag before a branch, as git does, but will not",
			"guess when the two disagree: a branch pushed under a tag's name would",
			"redirect the pin. set registry.ref to the commit SHA you mean")
	}
	// Removing the extra ref upstream does not fix a cache that already has
	// it: a fetch prunes neither branches nor tags, so the refusal outlives
	// its own remediation until the cache is rebuilt.
	return strings.Join(append(lines,
		"a cache that already holds the extra ref keeps refusing after it is",
		"removed from the remote, so finish with 'event-spec pull --force'",
	), "\n")
}

// namesCommit reports whether the commit candidate is one of the disagreeing
// revisions, which is the shadowed-SHA case rather than a tag/branch clash.
func (e ambiguousRefError) namesCommit() bool {
	for _, c := range e.resolved {
		if c.kind == "commit" {
			return true
		}
	}
	return false
}

// invalidRefError is returned for a configured value that cannot name
// anything on the remote, before any clone or fetch is attempted.
type invalidRefError struct {
	// key is the config key at fault, registry.remote, registry.ref or
	// registry.branch.
	key string
	// value is the key's configured value.
	value string
	// why explains this particular shape, already broken into lines.
	why []string
}

// Error follows the same line-at-a-time shape as the other two, and closes
// with the rule rather than a remedy: there is nothing to re-clone or re-ask,
// the value itself has to change.
func (e invalidRefError) Error() string {
	what := "a tag, a branch or a commit SHA"
	rule := []string{
		"name a tag or branch the way the remote names it, or give a commit",
		"SHA of 7 to 40 hex digits",
	}
	switch e.key {
	case "registry.branch":
		what = "a branch name"
		rule = []string{"name the branch the way the remote names it"}
	case "registry.remote":
		what = "the address of a git repository"
		rule = []string{"give the address git clone takes"}
	}
	lines := []string{
		e.key + " is not " + what,
		"  " + e.key + ": " + e.value,
	}
	lines = append(lines, e.why...)
	return strings.Join(append(lines, rule...), "\n")
}

// gitProbe runs a read-only git query in the cache and returns its trimmed
// stdout. It is a probe rather than a command, so it deliberately does not go
// through runGit: a non-match is an expected step of resolveCheckoutRef's
// search, and runGit would print git's own complaint to the user's terminal
// and attach the GIT_* migration hint (#204) to something that never failed.
// Stderr is discarded for the same reason. The #184 environment scrub still
// applies, because a probe is a git invocation like any other.
//
// Exit status 1 is git's documented "ran fine, found nothing" for the queries
// here and is reported as empty output with a nil error. Anything else — git
// missing, the context cancelled, a corrupt object store — comes back as an
// error, so a cache that cannot be read is not reported to the user as a
// config naming a ref the remote does not have.
func gitProbe(ctx context.Context, cacheDir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", cacheDir}, args...)...)
	cmd.Env = gitEnv()
	out, err := cmd.Output()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// gitResolveCommit returns the commit SHA rev names in the cache, or empty
// when the cache holds no such commit. --quiet keeps git silent on the
// expected non-match, and the ^{commit} suffix both peels an annotated tag
// down to its commit — so a tag's SHA and a branch's SHA are always
// comparable — and means a rev beginning with "-" can never be parsed as an
// option.
func gitResolveCommit(ctx context.Context, cacheDir, rev string) (string, error) {
	return gitProbe(ctx, cacheDir, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
}

// gitRemoteRefs returns the fully qualified names the remote itself
// advertises for a bare tag or branch name. The remote is asked rather than
// the cache because the cache is the very thing suspected of being out of
// date.
//
// ls-remote's pattern matches the tail of a ref name at a slash boundary, so
// the answer is filtered back down to the two exact spellings a Ref can mean,
// and a pattern-shaped value cannot smuggle an unrelated ref into it.
func gitRemoteRefs(ctx context.Context, cacheDir, remote, name string) ([]string, error) {
	// The "--" is belt and braces: git 2.41 stops parsing options after the
	// repository argument, so a pattern cannot be re-read as one, but that is
	// an argv ordering rather than a guarantee, and checkConfig is the other
	// half of it.
	out, err := gitProbe(ctx, cacheDir, "ls-remote", "--heads", "--tags", remote, "--", name)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{
		"refs/tags/" + name:  true,
		"refs/heads/" + name: true,
	}
	var found []string
	for _, line := range strings.Split(out, "\n") {
		if _, ref, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok && want[ref] {
			found = append(found, ref)
		}
	}
	return found, nil
}

// gitIsShallow reports whether the cache is a shallow clone. A git too old
// for the query (pre-2.15) reports false, and so does a probe that fails:
// this only ever decides whether a remedy is mentioned, never what gets
// checked out, so the quiet answer is the safe one.
func gitIsShallow(ctx context.Context, cacheDir string) bool {
	out, err := gitProbe(ctx, cacheDir, "rev-parse", "--is-shallow-repository")
	return err == nil && out == "true"
}

// loadFromCache builds the inner local.Resolver from the cache directory.
func (r *Resolver) loadFromCache() error {
	cacheDir := r.cfg.cacheDir()
	if _, err := os.Stat(cacheDir); os.IsNotExist(err) {
		return fmt.Errorf("git cache not found at %s: run 'event-spec pull' first", cacheDir)
	}
	inner, err := local.New(local.Config{
		SpecsDir:        filepath.Join(cacheDir, r.cfg.specsDir()),
		SourcesDir:      r.cfg.SourcesDir,
		DestinationsDir: r.cfg.DestinationsDir,
	})
	if err != nil {
		return fmt.Errorf("load from cache: %w", err)
	}
	r.mu.Lock()
	r.inner = inner
	r.mu.Unlock()
	return nil
}

// execVarFix pairs a variable gitEnv removes with the git config setting that
// replaces it. It is the single source for both halves of the migration
// guidance: strippedExecVarsHint renders it into the terminal, and
// docs_test.go pins it against the table in docs/docs/registry/git.md, so
// neither side can drift from the other without failing the build.
type execVarFix struct {
	// name is the environment variable gitEnv removes.
	name string
	// config is the git config key that replaces it, empty when git has none.
	config string
	// value is a placeholder for the suggested command's argument. Only ever
	// a placeholder: the caller's own value may be a credential.
	value string
	// caveat is a second line qualifying config, or, when config is empty,
	// what to do instead of configuring anything.
	caveat string
	// docsPhrase is the wording the migration guide must carry for this
	// variable beyond the config key itself; empty when the key says it all.
	// Distinctive enough to appear only where this fact is stated, since
	// docs_test.go looks for it anywhere on the page.
	docsPhrase string
}

// execVarFixes are the variables gitEnv removes that let the environment
// choose a program for git to run, each with its replacement. They are listed
// separately from the rest of the GIT_* scrub so a failing git invocation can
// tell the user which one of theirs was dropped and what to use instead,
// rather than surfacing an unexplained "Permission denied (publickey)".
//
// The git config equivalents are git's own, from git-config(1): core.gitProxy
// is documented as overridden by GIT_PROXY_COMMAND but applies to the git://
// protocol only, and diff.external as overridden by GIT_EXTERNAL_DIFF.
// GIT_EXEC_PATH has no config key at all: git takes it only as the
// --exec-path option, which event-spec never passes, so its entry carries no
// config key and says as much.
var execVarFixes = []execVarFix{
	{
		name:   "GIT_SSH",
		config: "core.sshCommand",
		value:  `"ssh -i /path/to/key"`,
	},
	{
		name:   "GIT_SSH_COMMAND",
		config: "core.sshCommand",
		value:  `"ssh -i /path/to/key"`,
	},
	{
		name:   "GIT_ASKPASS",
		config: "core.askPass",
		value:  "/path/to/askpass",
	},
	{
		name:       "GIT_PROXY_COMMAND",
		config:     "core.gitProxy",
		value:      "/path/to/proxy",
		caveat:     "git:// remotes only; an HTTPS remote needs http.proxy",
		docsPhrase: "http.proxy",
	},
	{
		name:       "GIT_EXTERNAL_DIFF",
		config:     "diff.external",
		value:      "/path/to/diff",
		caveat:     "never affects a pull, which only runs clone, fetch and checkout",
		docsPhrase: "never affects a pull",
	},
	{
		name:       "GIT_EXEC_PATH",
		caveat:     "no git config equivalent: put your git first on PATH",
		docsPhrase: "no git config equivalent",
	},
	{
		name:       "GIT_CONFIG_COUNT",
		config:     "<key>",
		value:      "<value>",
		caveat:     "if <value> is a credential, use credential.helper instead",
		docsPhrase: "use `credential.helper`",
	},
}

// strippedExecVars are the names in execVarFixes, in the same order. Derived
// rather than written out so the list the error names can never include a
// variable the error has no fix for.
var strippedExecVars = execVarFixNames()

func execVarFixNames() []string {
	names := make([]string, len(execVarFixes))
	for i, fix := range execVarFixes {
		names[i] = fix.name
	}
	return names
}

// gitEnv returns os.Environ() with every GIT_* variable removed, plus two
// hardening defaults.
//
// Git exports GIT_DIR, GIT_WORK_TREE and GIT_INDEX_FILE into every hook's
// environment, and GIT_DIR overrides -C, so a pull triggered from inside a
// hook would otherwise clone into the caller's own repository instead of the
// cache directory. Variables must be dropped, not blanked: git treats
// GIT_DIR="" as set. testutil/gitenv.go holds the canonical version of this
// list for tests.
//
// The filter is an allowlist in the right direction: it also removes the
// variables that name a program for git to execute (GIT_SSH_COMMAND,
// GIT_ASKPASS, GIT_PROXY_COMMAND, GIT_EXTERNAL_DIFF, GIT_EXEC_PATH,
// GIT_CONFIG_KEY_n=core.hooksPath), which matters because event-spec runs
// inside hooks, make targets and CI steps, where the environment is often set
// by someone other than the user. The supported way to configure SSH and
// credentials is the user's own git config — core.sshCommand,
// credential.helper, url.*.insteadOf — which this function deliberately leaves
// alone by not redirecting GIT_CONFIG_GLOBAL. runGit names the dropped
// variables in its error when a command fails, and docs/docs/registry/git.md
// documents the migration.
//
// Two values are then added back: GIT_TERMINAL_PROMPT=0 so a pull fails fast
// instead of blocking on a credential prompt in a batch context, and a
// conservative GIT_ALLOW_PROTOCOL, which keeps a hardened caller's protocol
// restriction from being lost with the rest of the environment and blocks the
// code-executing ext:: transport for a Remote taken from event-spec.yaml.
//
// Other production code that execs git should do the same; tests use testutil.GitCommand.
func gitEnv() []string {
	base := os.Environ()
	env := make([]string, 0, len(base)+2)
	for _, kv := range base {
		if key, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(strings.ToUpper(key), "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"GIT_TERMINAL_PROMPT=0",
		// "file" is here for remotes that are local paths. It also lifts git's own limit on
		// that transport (protocol.file.allow=user, for CVE-2022-39253), so a clone with
		// submodules, which there is none of, would need "-c protocol.file.allow=user" and
		// a list without "file".
		"GIT_ALLOW_PROTOCOL=file:git:http:https:ssh",
	)
}

// strippedExecVarsInEnv returns the names of the command-execution variables
// present in the caller's environment, which gitEnv has removed. Only names
// are returned: a value such as GIT_CONFIG_VALUE_n can hold a credential.
func strippedExecVarsInEnv() []string {
	var found []string
	for _, key := range strippedExecVars {
		if _, ok := os.LookupEnv(key); ok {
			found = append(found, key)
		}
	}
	return found
}

// gitDocsURL is the published form of docs/docs/registry/git.md, which holds
// the full migration table. docs_test.go pins the two together, so moving the
// page fails the build instead of leaving a dead pointer in a user's terminal.
const gitDocsURL = "https://event-spec.io/docs/registry/git"

// strippedExecVarsHint renders the diagnostic runGit appends to a failed git
// command when the caller had command-execution variables set. It is built one
// line at a time and joined with "\n" rather than wrapped at display time:
// event-spec has no way to know the console width, and a pull that fails in a
// git hook or a CI log is often read on something that does not wrap at all.
// Each line stays under 80 runes, which is why every variable gets its own
// lines: the worst case is all of execVarFixes set at once.
//
// The replacement shown is the one execVarFixes records for that variable, not
// a single stock example, because five of the seven have nothing to do with
// SSH and GIT_EXEC_PATH has no git config equivalent to offer at all. Names
// only, never values, for the same reason as strippedExecVarsInEnv.
func strippedExecVarsHint(stripped []string) string {
	lines := []string{
		"event-spec deliberately removed the following variables from git's",
		"environment, so a hook, make target or CI step cannot choose which",
		"program git runs, and what to use instead:",
	}
	for _, name := range stripped {
		lines = append(lines, "  "+name)
		fix, ok := lookupExecVarFix(name)
		if !ok {
			// Unreachable from strippedExecVarsInEnv, which only returns
			// names from execVarFixes; kept so a variable added to the scrub
			// without a fix degrades to the table rather than to silence.
			lines = append(lines, "    see "+gitDocsURL)
			continue
		}
		if fix.config != "" {
			lines = append(lines, "    git config --global "+fix.config+" "+fix.value)
		}
		if fix.caveat != "" {
			lines = append(lines, "    "+fix.caveat)
		}
	}
	return strings.Join(append(lines,
		"the full table, including the HTTPS cases, is at",
		"  "+gitDocsURL,
	), "\n")
}

// lookupExecVarFix returns the recorded fix for an environment variable name.
func lookupExecVarFix(name string) (execVarFix, bool) {
	for _, fix := range execVarFixes {
		if fix.name == name {
			return fix, true
		}
	}
	return execVarFix{}, false
}

func (r *Resolver) runGit(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = gitEnv()
	out := &redactingWriter{to: os.Stderr}
	cmd.Stdout = out
	cmd.Stderr = out
	// The output comes through a pipe, which a program git leaves running, such as an SSH
	// connection it shares, would keep open.
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	_ = out.Flush()
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		if stripped := strippedExecVarsInEnv(); len(stripped) > 0 {
			// The blank line is the seam between git's own output, which
			// cmd.Stderr has already written, and event-spec's advice; the
			// hint's opening clause names the voice from there on.
			return fmt.Errorf("%w\n\n%s", err, strippedExecVarsHint(stripped))
		}
		return err
	}
	return nil
}

func (r *Resolver) snapshot() *local.Resolver {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.inner
}

// ListEvents implements Registry by delegating to the cached local resolver.
func (r *Resolver) ListEvents(ctx context.Context, filter registry.ListFilter) ([]spec.EventDef, error) {
	return r.snapshot().ListEvents(ctx, filter)
}

// ListAllEvents implements Registry by delegating to the cached local resolver.
func (r *Resolver) ListAllEvents(ctx context.Context, filter registry.ListFilter) ([]spec.EventDef, error) {
	return r.snapshot().ListAllEvents(ctx, filter)
}

// GetEvent implements Registry by delegating to the cached local resolver.
func (r *Resolver) GetEvent(ctx context.Context, namespace, name, version string) (*spec.EventDef, error) {
	return r.snapshot().GetEvent(ctx, namespace, name, version)
}

// GetSource implements Registry by delegating to the cached local resolver.
func (r *Resolver) GetSource(ctx context.Context, name string) (*spec.SourceDef, error) {
	return r.snapshot().GetSource(ctx, name)
}

// GetDestination implements Registry by delegating to the cached local resolver.
func (r *Resolver) GetDestination(ctx context.Context, name string) (*spec.DestinationDef, error) {
	return r.snapshot().GetDestination(ctx, name)
}

// Sources implements registry.Catalog by delegating to the cached local resolver.
func (r *Resolver) Sources(ctx context.Context) ([]spec.SourceDef, error) {
	return r.snapshot().Sources(ctx)
}

// Destinations implements registry.Catalog by delegating to the cached local resolver.
func (r *Resolver) Destinations(ctx context.Context) ([]spec.DestinationDef, error) {
	return r.snapshot().Destinations(ctx)
}

// PublishEvent always returns ErrReadOnly. Publish by committing to the shared
// tracking-plan repository and running event-spec pull to sync the cache.
func (r *Resolver) PublishEvent(_ context.Context, _ spec.EventDef) error {
	return registry.ErrReadOnly
}

// Diff implements Registry by delegating to the cached local resolver.
func (r *Resolver) Diff(ctx context.Context, namespace, name, from, to string) ([]spec.Change, error) {
	return r.snapshot().Diff(ctx, namespace, name, from, to)
}

// CacheCommit returns the commit the cache at cacheDir has checked out, or "" when it has
// none, such as before the first pull.
func CacheCommit(ctx context.Context, cacheDir string) string {
	out, err := gitResolveCommit(ctx, cacheDir, "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}
