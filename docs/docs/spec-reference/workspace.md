---
sidebar_position: 4
---

# Workspace Config Reference

`event-spec.yaml` is the root configuration file for a project. See [Getting Started — Workspace](../getting-started/workspace.md) for an introduction.

The file's JSON Schema is `https://event-spec.io/schemas/workspace/v1`. See [Editor Support](../editors/index.md) to have your editor complete and check it.

## Fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `version` | integer | Yes | — | Config schema version. Always `1`. |
| `workspace` | string | Yes | — | Logical workspace name. Used in generated package/module names and registry grouping. |
| `registry.mode` | string | No | `local` | Registry backend: `local` \| `git` \| `server`. |
| `registry.remote` | string | Conditional | — | Git clone URL of the shared tracking-plan repo (git mode). |
| `registry.branch` | string | No | `main` | Branch to follow (git mode). Each pull moves the cache to its remote tip. |
| `registry.ref` | string | No | — | Exact commit SHA or tag to pin the cache to (git mode). Overrides `registry.branch`. Resolved against the remote as a tag, then a remote branch, then a commit SHA, so a branch name is accepted too; a name that resolves to two different commits is refused rather than guessed at. |
| `registry.url` | string | Conditional | — | Server base URL (server mode). |
| `registry.cache_dir` | string | No | `~/.event-spec/cache/<hash>` | Local clone path for git mode. Override for CI or monorepo layouts. |
| `registry.api_key` | string | Conditional | — | API key for server mode. A `${VAR}` reference is read from the environment; see `registry.api_key_secret_type`. |
| `registry.api_key_secret_type` | string | No | — | How to read `registry.api_key`: `env_var` (an environment variable's name, such as `EVENT_SPEC_API_KEY` or `${EVENT_SPEC_API_KEY}`) \| `file` (a path to a file holding the key) \| `inline` (the key itself, even if it looks like `${VAR}`). Unset: a `${VAR}` reference is read from the environment, any other value is the key itself. |
| `registry.specs_dir` | string | No | `specs` | Path to the specs directory inside the remote repo (git mode). |
| `specs_dir` | string | No | `./specs` | Path to event spec YAML directory tree. |
| `sources_dir` | string | No | `./sources` | Path to source definition directory. |
| `destinations_dir` | string | No | `./destinations` | Path to destination definition directory. |
| `audit.path` | string | No | `.` | Default scan path for `event-spec audit`, for a source that doesn't set its own. |
| `audit.coverage_min` | number | No | `0` | Default minimum coverage percentage, for a source that doesn't set its own. |
| `audit.report` | string | No | `text` | Default audit report format, for a source that doesn't set its own. |
| `docs.format` | string | No | `html` | Default `event-spec docs` format: `html` \| `markdown`. |
| `docs.out` | string | No | `./docs` | Default `event-spec docs` output directory. |
| `validate.format` | string | No | `text` | Default `event-spec validate` output: `text` \| `json`. The `--format` flag overrides it. |
| `validate.strict` | boolean | No | `false` | Make `event-spec validate` fail on warnings by default. `--strict` and `--strict=false` override it. |

Any other key is an error in `event-spec validate`.

## Examples

### Local mode (simplest)

```yaml
# yaml-language-server: $schema=https://event-spec.io/schemas/workspace/v1
version: 1
workspace: "my-company"
registry:
  mode: local
specs_dir: ./specs
sources_dir: ./sources
destinations_dir: ./destinations
```

### Git mode

```yaml
# yaml-language-server: $schema=https://event-spec.io/schemas/workspace/v1
version: 1
workspace: "my-company"
registry:
  mode: git
  remote: https://github.com/my-org/analytics-specs.git
  branch: main
```

### Server mode

```yaml
# yaml-language-server: $schema=https://event-spec.io/schemas/workspace/v1
version: 1
workspace: "my-company"
registry:
  mode: server
  url: https://registry.example.com
  api_key: "${REGISTRY_API_KEY}"
```

### With audit defaults

```yaml
# yaml-language-server: $schema=https://event-spec.io/schemas/workspace/v1
version: 1
workspace: "my-company"
registry:
  mode: local
specs_dir: ./specs
sources_dir: ./sources
destinations_dir: ./destinations
audit:
  path: ./src
  coverage_min: 80
  report: json
```
