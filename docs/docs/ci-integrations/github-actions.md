---
sidebar_position: 2
---

# GitHub Actions

Five composite actions are published directly from this repository. Reference them by path — no separate repo needed:

```yaml
uses: dejanradmanovic/event-spec/setup@main
uses: dejanradmanovic/event-spec/validate@main
uses: dejanradmanovic/event-spec/diff@main
uses: dejanradmanovic/event-spec/generate@main
uses: dejanradmanovic/event-spec/audit@main
```

`setup` installs the CLI so later steps can run any `event-spec` command. `validate`, `diff`, `generate` and `audit` install it too, then run one task each.

## `setup`

Installs the event-spec CLI and adds it to `PATH`, on Linux, macOS and Windows runners (x64 and ARM64; Windows x64 only). Use it to run commands the other actions don't wrap, such as `diff`, `docs`, `pull` or `publish`:

```yaml
steps:
  - uses: actions/checkout@v4
  - uses: dejanradmanovic/event-spec/setup@v@@VERSION@@
  - run: event-spec validate
  - run: event-spec docs --out site
```

| Input | Default | Description |
|-------|---------|-------------|
| `version` | `latest` | CLI version to install: `MAJOR.MINOR.PATCH` (with or without a leading `v`), or `latest` |
| `token` | `github.token` | Token for looking up the latest release, so the lookup isn't rate limited |

| Output | Description |
|--------|-------------|
| `version` | The installed version, without the leading `v` |
| `path` | Path to the `event-spec` binary |

The binary is kept in the runner's tool cache, so installing the same version again later in the job reuses it.

## Workspace file discovery

Every action auto-discovers `event-spec.yaml` from the repository root and reads source definitions from it. Override behaviour via inputs:

| Priority | Mechanism |
|----------|-----------|
| 1 (highest) | `specs-dir` / `sources-dir` input |
| 2 | `event-spec-yaml` input — explicit path, skips root discovery |
| 3 (default) | `event-spec.yaml` in repository root |

## Common inputs (`validate`, `diff`, `generate`, `audit`)

| Input | Default | Description |
|-------|---------|-------------|
| `version` | `latest` | event-spec CLI version to install (semver without leading `v`, or `"latest"`) |
| `event-spec-yaml` | _(none)_ | Explicit path to workspace file; skips auto-discovery |

## `validate` inputs

| Input | Default | Description |
|-------|---------|-------------|
| `specs-dir` | _(from workspace)_ | Override specs location |
| `strict` | `false` | Treat warnings as errors |

On a pull request, `validate` also compares the changed spec version files with the base branch, as the [`diff` action](#diff) does, and comments when a change is breaking or needs a different version. It only reports them; to fail the check on them, use `diff`.

## `diff`

Compares every spec version file a pull request (or push) adds, edits or removes with the base, using `event-spec diff`:

- **A new version** is compared with the latest earlier version of the same event. The check fails when the declared [SchemaVer](../cli/diff.md) bump is too small for the changes, such as a minor bump for a removed property.
- **An edited version** is compared with its copy in the base. A published version may change its status, descriptions or other wording, but a breaking edit in place fails: add a new version instead.
- **A removed version** is breaking, since sources can pin it. Set its status to `deleted` instead.

Breaking changes behind a correct major bump fail too, unless the pull request has the `breaking-change` label, so someone confirms that consumers are ready. On a pull request the action comments with a report, and updates the same comment on later pushes.

```yaml
on:
  pull_request:
    # Rerun when the label is added or removed.
    types: [opened, synchronize, reopened, labeled, unlabeled]

jobs:
  diff:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write   # for the comment
    steps:
      - uses: actions/checkout@v4
      - uses: dejanradmanovic/event-spec/diff@v@@VERSION@@
```

| Input | Default | Description |
|-------|---------|-------------|
| `specs-dir` | _(from workspace)_ | Override specs location |
| `base` | _(pull request base, or the commit before a push)_ | Commit or ref to compare with |
| `fail-on` | `breaking` | `breaking`: fail on version errors and unapproved breaking changes. `errors`: fail only on version errors. `never`: report only |
| `allow-label` | `breaking-change` | Pull request label that approves breaking changes; empty disables approval by label |
| `comment` | `true` | Comment on the pull request when there are breaking changes or version errors |
| `token` | `github.token` | Token for the comment and the latest-release lookup |

| Output | Description |
|--------|-------------|
| `breaking` | Number of breaking changes |
| `errors` | Number of version errors |

The action fetches the history it needs, so `actions/checkout` needs no `fetch-depth`. When the token can't comment, as on a pull request from a fork, the action warns and the report stays in the job log.

## `generate` inputs

| Input | Default | Description |
|-------|---------|-------------|
| `sources-dir` | _(from workspace)_ | Override sources location |
| `sources` | _(all sources)_ | Comma-separated source names to generate |
| `open-pr` | `true` | Open a PR for generated files instead of committing directly |

## `audit` inputs

| Input | Default | Description |
|-------|---------|-------------|
| `sources-dir` | _(from workspace)_ | Override sources location |
| `sources` | _(all sources)_ | Comma-separated source names to audit |
| `coverage-min` | `80` | Minimum coverage percentage |
| `strict` | `false` | Fail on any unused required event |

The audit action emits GitHub Actions annotations for uncovered events directly in the pull request diff.

---

## Workflow recipes

### Single-source repo (specs and source in same repo)

```yaml title=".github/workflows/ci.yml"
on:
  push:
    branches: [main]
    paths: ['specs/**', 'sources/**']
  pull_request:
    branches: [main]
    paths: ['specs/**', 'sources/**', 'src/**']

jobs:
  validate:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write   # needed to post breaking-change PR comment
    steps:
      - uses: actions/checkout@v4
      - uses: dejanradmanovic/event-spec/validate@main
        # event-spec.yaml at repo root is discovered automatically
        # with:
        #   strict: true

  generate:
    runs-on: ubuntu-latest
    needs: validate
    permissions:
      contents: write
      pull-requests: write
    steps:
      - uses: actions/checkout@v4
      - uses: dejanradmanovic/event-spec/generate@main
        # with:
        #   open-pr: true   # default — opens a PR for generated files

  audit:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write   # needed to post coverage annotations
    steps:
      - uses: actions/checkout@v4
      - uses: dejanradmanovic/event-spec/audit@main
        # with:
        #   coverage-min: 80   # default
        #   strict: true
```

### Multi-source repo (generate and audit a subset of sources)

```yaml title=".github/workflows/ci.yml"
jobs:
  audit-web:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write
    steps:
      - uses: actions/checkout@v4
      - uses: dejanradmanovic/event-spec/audit@main
        with:
          sources: web-app,marketing-site
          coverage-min: 90
          strict: true

  generate-mobile:
    runs-on: ubuntu-latest
    permissions:
      contents: write
      pull-requests: write
    steps:
      - uses: actions/checkout@v4
      - uses: dejanradmanovic/event-spec/generate@main
        with:
          sources: ios-app,android-app
          open-pr: true
```

### Specs in a separate repo (git registry mode)

When `event-spec.yaml` in your app repo points to a remote git registry, run `event-spec pull` once before the other actions:

```yaml title=".github/workflows/ci.yml"
jobs:
  validate-and-audit:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write
    steps:
      - uses: actions/checkout@v4

      # Pull specs from the shared tracking-plan repo.
      - uses: dejanradmanovic/event-spec/setup@main
      - run: event-spec pull

      - uses: dejanradmanovic/event-spec/validate@main
      - uses: dejanradmanovic/event-spec/audit@main
        with:
          coverage-min: 80
```

### Explicit workspace file (monorepo)

If `event-spec.yaml` is not at the repo root, point the actions to it:

```yaml title=".github/workflows/ci.yml"
jobs:
  validate:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: dejanradmanovic/event-spec/validate@main
        with:
          event-spec-yaml: apps/backend/event-spec.yaml
          strict: true

  audit:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: dejanradmanovic/event-spec/audit@main
        with:
          event-spec-yaml: apps/backend/event-spec.yaml
          coverage-min: 75
```

### Pinning to a specific version

Pin to a released version (recommended for production workflows) to avoid unexpected changes:

```yaml
# Pin by version tag
- uses: dejanradmanovic/event-spec/validate@v@@VERSION@@

# Pin by commit SHA (most reproducible)
- uses: dejanradmanovic/event-spec/validate@abc1234
```

Or pin the CLI version independently of the action ref:

```yaml
- uses: dejanradmanovic/event-spec/validate@main
  with:
    version: '@@VERSION@@'
```

### Breaking-change PR comment

When `validate` or `diff` finds a breaking change or a version error on a pull request, it comments with a report like this:

````
## Spec changes

**Some changes need a different version.** Fix the versions below before merging.

### specs/ecommerce/order_completed/1-1-0.yaml (new version, compared with specs/ecommerce/order_completed/1-0-0.yaml)

```
BREAKING    remove_prop             product_id
BREAKING    type_changed            price (number → string)

Version: declared 1-1-0, required 2-0-0 — ERROR
```
````

The job needs the `pull-requests: write` permission.
