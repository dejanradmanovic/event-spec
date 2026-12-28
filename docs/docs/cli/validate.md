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
| `--strict` | `false` | Exit 1 on warnings: a source that pins a deleted version, or a destination file named differently from its destination |
| `--format` | `text` | `text` writes findings to stderr and a summary to stdout; `json` writes one JSON document to stdout (see [Output](#output)) |

A flag you pass wins over the workspace's [`validate` defaults](#workspace-defaults); without either, the defaults above apply.

## Behavior

**Without arguments** — validates the entire workspace using `event-spec.yaml` for directory config:

```bash
event-spec validate
```

Validates in order:
1. `event-spec.yaml` workspace config (if present)
2. All event spec YAML files under `specs_dir`
3. All source definitions under `sources_dir`, including their `version_pinning` (see below)
4. All destination definitions under `destinations_dir`, including their `config` (see below)
5. Every destination name that sources and event specs refer to (see below)

**With a `spec-dir` argument** — validates only event specs in that directory (backward-compatible mode):

```bash
event-spec validate ./specs
event-spec validate ./specs/ecommerce
```

## With a server registry

With a [server registry](../registry/server.md), the specs are on the server, which checked them when they were published. `validate` checks the files the workspace has: `event-spec.yaml`, its sources and destinations, and the event specs in `specs_dir` that you are about to publish. It reads what the server holds, with `registry.api_key`, so that these files can refer to it:

- a source can pin a version that is only on the server
- a source or an event spec can name a destination that is only on the server

A file in the workspace counts instead of the server's copy with the same name. Any role can read the server, so a `viewer` key is enough. If the server can't be reached, `validate` fails.

## Version pins and retired versions

Deprecated and deleted versions are part of a healthy plan: keep them rather than removing the files, since sources can pin them. On their own they produce no warning, so a plan that keeps them passes `--strict`.

So is a source that stays on a deprecated version while it migrates. What `validate` checks is each entry in a source's `version_pinning`:

| Pin | Result |
|-----|--------|
| An active version | ok |
| A deprecated version | a note naming the latest active version to move to; never fails |
| A deleted version | a warning naming the latest active version; an error with `--strict` |
| A version no spec defines | an error: `generate` would leave the event out |

## Destination config

For a built-in provider, `validate` checks that a destination's `config` sets what the provider needs to send anything:

| Provider | Required keys |
|---|---|
| [Amplitude](../providers/amplitude.md), [PostHog](../providers/posthog.md), [Mixpanel](../providers/mixpanel.md), [Segment](../providers/segment.md) | `api_key` |
| [RudderStack](../providers/rudderstack.md) | `api_key`, `data_plane_url` |
| [Google Analytics 4](../providers/ga4.md) | `api_key`, and one of `measurement_id` (a web data stream) or `firebase_app_id` (an app data stream), not both |
| [Generic HTTP](../providers/generic-http.md) | `base_url` |

A `"${VAR}"` reference counts as set: the variable is read when the destination is used, not by `validate`. An empty value doesn't. Each missing key is an error at the destination's `config`. The same keys are `required` in the destination's [JSON Schema](../editors/index.md#schemas), so an editor flags them as you type.

## Destination names

A destination is known by the `name` in its file. Sources and event specs refer to it by that name, so `validate` checks every reference:

| Check | Result |
|-------|--------|
| A name in a source's `destinations` that no destination has | an error |
| A name in an event spec's `destinations` that none of the sources sending the event lists | an error |
| Two destinations with the same `name` | an error |
| A destination file named differently from its `name`, such as `amp.yaml` with `name: amplitude` | a warning; an error with `--strict` |

An event that no source sends, or whose sources list no destinations, is checked against every destination's `name` instead. A workspace with neither destinations nor source destination lists has nothing to check against.

The registry server applies the same reference checks when a source is created or updated and when an event spec is published, against the sources and destinations it has.

With a `spec-dir` argument there are no sources or destinations, so `--strict` has nothing extra to check.

## Exit codes

| Code | Meaning |
|------|---------|
| `0` | All valid |
| `1` | One or more validation errors, or strict mode warnings |

## Output

With `--format text`, the default, errors, warnings and notes are written to stderr, one per line:

```
error: specs/ecommerce/product_viewed/1-0-0.yaml: property "category" enum is empty
note: sources/web-app.yaml: pins ecommerce/product_viewed 1-0-0, which is deprecated; the latest active version is 1-1-0
warning: sources/ios-app.yaml: pins auth/user_logged_out 1-0-0, which is deleted; the latest active version is 2-0-0
```

On success:
```
validated 12 event spec(s), 3 source(s), 2 destination(s): ok
```

With a server registry, a second line says what the references were checked against:
```
checked against 54 published event version(s) at https://registry.example.com
```

### JSON

With `--format json`, `validate` writes one JSON document to stdout and nothing to stderr. The exit code is the same as with text output.

```json
{
  "ok": false,
  "errors": 1,
  "warnings": 1,
  "findings": [
    {
      "severity": "error",
      "path": "specs/ecommerce/product_viewed/1-0-0.yaml",
      "line": 12,
      "column": 5,
      "field": "properties.category.type",
      "message": "invalid value \"strin\"; must be one of: string, number, integer, boolean, object, array"
    },
    {
      "severity": "warning",
      "path": "sources/ios-app.yaml",
      "line": 9,
      "column": 3,
      "field": "version_pinning.auth/user_logged_out",
      "message": "pins auth/user_logged_out 1-0-0, which is deleted; the latest active version is 2-0-0"
    }
  ]
}
```

| Key | Description |
|-----|-------------|
| `ok` | Whether validation passed: no errors, and no warnings with `--strict` |
| `errors`, `warnings` | How many findings of each severity there are. Notes aren't counted. |
| `findings` | Every finding, in the order the checks ran; an empty list when there are none |
| `findings[].severity` | `error`, `warning` or `note` |
| `findings[].path` | The file, with forward slashes. Left out when a finding isn't about one file. |
| `findings[].line`, `findings[].column` | Where in the file, counting from 1: the setting the finding is about, or for a missing setting the closest one above it. Left out when the position isn't known; a file that doesn't parse has a line but no column. |
| `findings[].field` | The setting the finding is about, as a dotted path such as `properties.category.type`. Left out when there is none. |
| `findings[].message` | What is wrong, without the path and field |

## Workspace defaults

A `validate` block in `event-spec.yaml` sets the defaults, so CI, pre-commit hooks and Makefile targets don't each need the flags:

```yaml
validate:
  format: json
  strict: true
```

They apply with a `spec-dir` argument too. A `format` other than `text` or `json` is reported as an error in the workspace config, written as text. See [Workspace config](../spec-reference/workspace.md).

## CI usage

```bash
# Fail on validation errors, a source that pins a deleted version, or a misnamed destination file
event-spec validate --strict
```

The GitHub Actions workflow at `.github/workflows/validate-specs.yml` runs this automatically on pushes that modify spec files.
