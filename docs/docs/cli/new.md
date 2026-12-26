---
sidebar_position: 2
---

# new

Scaffold a new event spec, source or destination file, or the next version of an event spec. Every file it writes starts with its `$schema` key, passes `event-spec validate`, and is never written over an existing one.

## Synopsis

```
event-spec new [<namespace/event_name>] [flags]
event-spec new source [<name> --language <language>]
event-spec new destination [<name> --provider <provider>]
event-spec new version <namespace/event_name> [--major | --minor | --patch] [--status <status>]
```

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--type` | `track` | Event type: `track` \| `page` \| `identify` \| `group` \| `alias` |
| `--status` | `draft` | Initial status: `draft` \| `active` |
| `--owner` | `""` | Team or person responsible for this event |
| `--description` | `""` | Short description written into the generated file |
| `--display-name` | `""` | Human-readable display name (defaults to title-cased event name) |
| `--workspace` | `""` | Path to `event-spec.yaml` (defaults to auto-discovery) |

## Usage

### Interactive mode

Running `new` without arguments launches an interactive prompt:

```bash
event-spec new
```

The prompt walks through namespace, event name, type, and owner.

### Non-interactive

```bash
event-spec new ecommerce/product_viewed
# Creates: specs/ecommerce/product_viewed/1-0-0.yaml
```

```bash
event-spec new ecommerce/product_viewed \
  --type track \
  --status draft \
  --owner "growth-team" \
  --description "Fired when a user views a product detail page"
```

## Generated output

For `event-spec new ecommerce/product_viewed --owner growth-team --description "Fired when a user views a product detail page"`:

```yaml title="specs/ecommerce/product_viewed/1-0-0.yaml"
$schema: https://event-spec.io/schemas/event/v1
name: product_viewed
display_name: Product Viewed
description: Fired when a user views a product detail page
version: 1-0-0
changelog: Initial version
status: draft
namespace: ecommerce
owner: growth-team
type: track
event_name: Product Viewed
properties: {}
```

`description` and `owner` are left out when their flags aren't given. Add properties under `properties`; see the [event reference](../spec-reference/event.md).

Status is `draft` by default. Change to `active` when the spec is finalized and you're ready to enforce it in CI.

## Server mode

When the workspace is configured in `server` registry mode, `new` publishes the scaffold to the registry instead of writing a file:

```bash
event-spec new ecommerce/product_viewed
# Published ecommerce/product_viewed 1-0-0 to https://registry.example.com
```

## Git mode

In git mode, the file is written into the local copy of the tracking plan repository, and a reminder is printed to commit and push it:

```
Created specs/ecommerce/product_viewed/1-0-0.yaml
Note: git mode — commit the new file and push to git@github.com:acme/tracking-plan.git to publish.
```

## Sources

`new source` writes `<sources_dir>/<name>.yaml`, a source that generates code in `--language` (`go`, `typescript`, `kotlin`, `swift` or `python`) for every event:

```bash
event-spec new source web-app --language typescript
```

```yaml title="sources/web-app.yaml"
$schema: "https://event-spec.io/schemas/source/v1"
name: web-app
language: typescript
# The events this source tracks, as namespace/name patterns: ecommerce/** or auth/user_signed_up.
events:
  - "**"
output:
  path: ./generated
```

Without a name, `new source` asks for the name and, unless `--language` is set, the language.

Narrow `events` to what the app sends, and set `output`; see the [source reference](../spec-reference/source.md).

## Destinations

`new destination` writes `<destinations_dir>/<name>.yaml` for `--provider` (`amplitude`, `posthog`, `mixpanel`, `segment`, `rudderstack`, `ga4`, `generic-http`, `event-spec` or `noop`). The config keys the provider needs are written as `${VAR}` references, named after the provider and the key, so no secret goes into the file:

```bash
event-spec new destination ga4-prod --provider ga4
```

Without a name, it asks for the name and, unless `--provider` is set, the provider.

```yaml title="destinations/ga4-prod.yaml"
$schema: "https://event-spec.io/schemas/destination/v1"
name: ga4-prod
provider: ga4
config:
  api_key: "${GA4_API_KEY}"
  measurement_id: "${GA4_MEASUREMENT_ID}"
```

See the [destination reference](../spec-reference/destination.md) and each [provider's page](../providers/index.md) for the other settings.

## New versions

A published version never changes: every change is a new version. `new version` copies the event's latest version file to the next version, as a `draft` with an empty `changelog`, keeping its comments:

```bash
event-spec new version ecommerce/product_viewed           # 1-0-0 → 1-1-0
event-spec new version ecommerce/product_viewed --major   # 1-1-0 → 2-0-0
```

`--minor` is the default. Pick the bump the change needs: `--major` for a breaking change, `--minor` for one that breaks no caller, `--patch` for descriptions and metadata. [`validate`](./validate.md) and [`diff`](./diff.md) check it; see [versioning](../concepts/event-contract.md).

### Deprecating and deleting an event

An event is deprecated or deleted by a new version with that status, so the versions before it stay and sources that pin one keep working. `--status` sets the new version's status, `draft` by default. Deprecating is a minor change; deleting is a major one:

```bash
event-spec new version ecommerce/product_viewed --status deprecated        # 2-0-0 → 2-1-0
event-spec new version ecommerce/product_viewed --major --status deleted   # 2-1-0 → 3-0-0
```

## Next steps after scaffolding

1. Edit the YAML to add your properties and constraints
2. Run `event-spec validate` to check for errors
3. Run `event-spec generate` to produce typed wrappers
4. Change `status: draft` → `status: active` when ready
