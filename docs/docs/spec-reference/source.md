---
sidebar_position: 2
---

# Source Reference

Source definitions describe a consuming application — which events it tracks, which language it uses, and where generated code should be written.

## File location

```
sources/<source_name>.yaml
```

## Fields

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `$schema` | string | No | The file's [JSON Schema](../editors/index.md): `"https://event-spec.io/schemas/source/v1"`. Editors complete and check the file from it. `validate` reports any other value. |
| `name` | string | Yes | Machine-readable source name. Used as the CLI argument to `generate`, `audit`, `diff`. |
| `platform` | string | No | Platform hint: `web`, `mobile`, `server`, `cli`. Informational. |
| `language` | string | Yes | Target language for codegen: `go` \| `typescript` \| `swift` \| `kotlin` \| `python` |
| `events` | list[string] | No | Event patterns to include. Supports glob syntax. Empty = all events. |
| `destinations` | list[string] | No | Destinations this source's events go to, by `name`, from the generated code and from the registry server's relay alike. Each must be a destination in the workspace, or on the server. An event that lists its own `destinations` goes only to those of them. The code generated for the source declares a `Destinations` type to register one provider per destination by name. With no list, an event goes to its own `destinations`, or to every provider. See [Registering a source's destinations](../concepts/providers.md#registering-a-sources-destinations). |
| `output.path` | string | No | Output directory for generated files. Default: `./generated`. |
| `output.package` | string | No | Package / module name for generated files (TypeScript: npm scope, Go: module path). |
| `version_pinning` | map | No | Pin specific events to a version: `namespace/name: "1-0-0"`. `validate` fails on a pin to a version that doesn't exist. |
| `audit.path` | string | No | Directory to scan with `event-spec audit <source>`, relative to where you run it. Default: the workspace file's `audit.path`, or `.`. |
| `audit.coverage_min` | number | No | Minimum coverage percentage (0 = disabled). Default: the workspace file's `audit.coverage_min`, or 0. |
| `audit.report` | string | No | Audit report format: `text` \| `json` \| `html`. Default: the workspace file's `audit.report`, or `text`. |

Any other key is an error in `event-spec validate`.

To send an app's events through the registry server instead of straight to each provider, register the [event-spec provider](../providers/event-spec.md) in the app.

To validate events in the app before they're sent, add the [validation hook](../hooks/validation.md) to the client. It takes the schema lookup from the [generated event catalog](../concepts/codegen.md#event-catalog), or in Go a lookup that reads specs from the registry.

## Event patterns

Patterns use glob syntax matching `namespace/event_name`:

```yaml
events:
  - ecommerce/**          # all events in the ecommerce namespace
  - auth/user_signed_up   # exact match
  - auth/*                # all events directly in auth (not nested)
  - shop*/**              # all events in every namespace that starts with shop
  - "**"                  # every event
```

## Complete example

```yaml title="sources/web-app.yaml"
$schema: "https://event-spec.io/schemas/source/v1"
name: web-app
platform: web
language: typescript
events:
  - ecommerce/**
  - auth/user_signed_up
  - auth/user_logged_out
destinations:
  - amplitude
output:
  path: ./src/analytics/generated
  package: "@my-company/analytics"
version_pinning:
  ecommerce/product_viewed: "1-0-0"
audit:
  path: ./src
  coverage_min: 80
  report: text
```
