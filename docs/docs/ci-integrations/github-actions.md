---
sidebar_position: 2
---

# GitHub Actions

Four composite actions are published directly from this repository. Reference them by path — no separate repo needed:

```yaml
uses: dejanradmanovic/event-spec/setup@main
uses: dejanradmanovic/event-spec/validate@main
uses: dejanradmanovic/event-spec/generate@main
uses: dejanradmanovic/event-spec/audit@main
```

`setup` installs the CLI so later steps can run any `event-spec` command. `validate`, `generate` and `audit` install it too, then run one task each.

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

## Common inputs (`validate`, `generate`, `audit`)

| Input | Default | Description |
|-------|---------|-------------|
| `version` | `latest` | event-spec CLI version to install (semver without leading `v`, or `"latest"`) |
| `event-spec-yaml` | _(none)_ | Explicit path to workspace file; skips auto-discovery |

## `validate` inputs

| Input | Default | Description |
|-------|---------|-------------|
| `specs-dir` | _(from workspace)_ | Override specs location |
| `strict` | `false` | Treat warnings as errors: fail when a source pins a deleted version |
| `fail-on` | `errors` | What fails the breaking-change check: `errors`, `breaking` or `never` (see below) |
| `allow-label` | `breaking-change` | Pull request label that approves breaking changes when `fail-on` is `breaking`; empty disables approval by label |
| `base` | _(pull request base, or the commit before a push)_ | Commit or ref to compare with |
| `comment` | `true` | Comment on the pull request when there are breaking changes or version errors |
| `token` | `github.token` | Token for the comment and the latest-release lookup |

| Output | Description |
|--------|-------------|
| `breaking` | Number of breaking changes |
| `errors` | Number of version errors |

### Breaking changes

Besides validating every spec, `validate` compares each spec version file a pull request (or push) adds, edits or removes with the base, using `event-spec diff`:

- **A new version** is compared with the latest earlier version of the same event. It's an error when the declared [SchemaVer](../cli/diff.md) bump is too small for the changes, such as a minor bump for a removed property.
- **An edited version** is compared with its copy in the base. Every change is a new version, as in the registry, so any change to a published version is an error, including its status or a description: add a new version file with the change instead. An edit that only changes formatting or comments is allowed.
- **A removed version** is breaking, since sources can pin it. Keep it, and add a new version with status `deleted` instead.

With the default `fail-on: errors`, the check fails on errors, and breaking changes behind a correct major bump only appear in the comment. With `fail-on: breaking`, they fail too, unless the pull request has the `breaking-change` label, so someone confirms that consumers are ready:

```yaml
on:
  pull_request:
    # Rerun when the label is added or removed.
    types: [opened, synchronize, reopened, labeled, unlabeled]

jobs:
  validate:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write   # for the comment
    steps:
      - uses: actions/checkout@v4
      - uses: dejanradmanovic/event-spec/validate@v@@VERSION@@
        with:
          fail-on: breaking
```

On a pull request the action comments with a report and updates the same comment on later pushes. It fetches the history it needs, so `actions/checkout` needs no `fetch-depth`. When the token can't comment, as on a pull request from a fork, the action warns and the report stays in the job log.

## `generate` inputs

| Input | Default | Description |
|-------|---------|-------------|
| `sources-dir` | _(from workspace)_ | Override sources location |
| `sources` | _(all sources)_ | Comma-separated source names to generate |
| `commit` | `false` | Commit the generated files. When `false`, they are only generated in the workspace |
| `open-pr` | `true` | With `commit`, open a PR for the generated files instead of committing directly to the current branch |

| Output | Description |
|--------|-------------|
| `changed` | `true` when generating changed any file in the repository |

By default `generate` only generates: the step fails when a source doesn't generate, and later steps in the job can build or test the generated code. To keep generated code in the repository, set `commit: true` and give the job `contents: write`, plus `pull-requests: write` for `open-pr`.

## `audit` inputs

| Input | Default | Description |
|-------|---------|-------------|
| `sources-dir` | _(from workspace)_ | Override sources location |
| `sources` | _(all sources)_ | Comma-separated source names to audit |
| `coverage-min` | _(from each source)_ | Minimum coverage percentage for every source audited. Empty uses each source's `audit.coverage_min`, then the workspace file's, or no minimum |
| `strict` | `false` | Fail on any unused required event |
| `upload` | `false` | [Send the reports to the server registry](../cli/audit.md#upload-the-report), for runs on `upload-branch` only. Needs a `publisher` key |
| `upload-branch` | _(the default branch)_ | The branch whose reports are uploaded |

With `upload: true`, the same workflow can run for pull requests: those are audited, and not uploaded. If the audit passes and only the upload fails, the step fails with its own error.

```yaml
      - uses: dejanradmanovic/event-spec/audit@main
        env:
          REGISTRY_API_KEY: ${{ secrets.REGISTRY_API_KEY }}   # as in event-spec.yaml
        with:
          sources: web-app   # needed if the sources are only on the server
          upload: true
```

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
      pull-requests: write   # for the breaking-change comment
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
        with:
          commit: true    # open-pr: true is the default, so this opens a PR for generated files

  audit:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write   # needed to post coverage annotations
    steps:
      - uses: actions/checkout@v4
      - uses: dejanradmanovic/event-spec/audit@main
        # with:
        #   coverage-min: 80   # default: each source's audit.coverage_min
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
          commit: true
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

When `validate` finds a breaking change or a version error on a pull request, it comments with a report like this:

````md
## Spec changes

**Some changes need a different version.** Fix the versions below before merging.

### specs/ecommerce/order_completed/1-1-0.yaml (new version, compared with specs/ecommerce/order_completed/1-0-0.yaml)

| Change | Field | Before | After | Breaking | Migration |
| --- | --- | --- | --- | --- | --- |
| `remove_prop` | `product_id` | — | — | **Yes** | Stop sending it; reports using it get no new values. |
| `type_changed` | `price` | `number` | `string` | **Yes** | Send values of the new type. |

**Use version `2-0-0` instead of `1-1-0`:** the changes need at least that bump.
````

Each changed version file gets a table of its changes, from `event-spec diff`, with what callers must do about each breaking one, and whether its version covers them. The check needs `jq`, which GitHub-hosted runners have.

The job needs the `pull-requests: write` permission.
