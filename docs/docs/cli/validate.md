---
sidebar_position: 3
---

# validate

Validate event specs, sources, destinations, and workspace config against their JSON Schemas.

## Synopsis

```
event-spec validate [spec-dir] [flags]
```

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--strict` | `false` | Exit 1 on warnings: a source that pins a deprecated or deleted version |

## Behavior

**Without arguments** — validates the entire workspace using `event-spec.yaml` for directory config:

```bash
event-spec validate
```

Validates in order:
1. `event-spec.yaml` workspace config (if present)
2. All event spec YAML files under `specs_dir`
3. All source definitions under `sources_dir`, including their `version_pinning` (see below)
4. All destination definitions under `destinations_dir`

**With a `spec-dir` argument** — validates only event specs in that directory (backward-compatible mode):

```bash
event-spec validate ./specs
event-spec validate ./specs/ecommerce
```

## Version pins and retired versions

Deprecated and deleted versions are part of a healthy plan: keep them rather than removing the files, since sources can pin them. On their own they produce no warning, so a plan that keeps them passes `--strict`.

What `validate` checks is whether a source still uses one. Every entry in a source's `version_pinning` must name a version that exists:

| Pin | Result |
|-----|--------|
| An active version | ok |
| A deprecated or deleted version | warning, which names the latest active version to move to; an error with `--strict` |
| A version no spec defines | error: `generate` would leave the event out |

With a `spec-dir` argument there are no sources, so `--strict` has nothing extra to check.

## Exit codes

| Code | Meaning |
|------|---------|
| `0` | All valid |
| `1` | One or more validation errors, or strict mode warnings |

## Output

Errors and warnings are written to stderr, one per line:

```
error: specs/ecommerce/product_viewed/1-0-0.yaml: property "category" enum is empty
warning: sources/web-app.yaml: pins auth/user_logged_out 1-0-0, which is deprecated; the latest active version is 2-0-0
```

On success:
```
validated 12 event spec(s), 3 source(s), 2 destination(s): ok
```

## CI usage

```bash
# Fail on validation errors, or on a source that pins a deprecated or deleted version
event-spec validate --strict
```

The GitHub Actions workflow at `.github/workflows/validate-specs.yml` runs this automatically on pushes that modify spec files.
