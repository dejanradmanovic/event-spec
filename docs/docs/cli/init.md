---
sidebar_position: 2
---

# init

Create `event-spec.yaml` in the current directory, with the folders it names.

## Synopsis

```
event-spec init [<workspace-name>] [flags]
```

The workspace name defaults to the directory's name.

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--registry` | `local` | Where event specs live: `local` \| `git` \| `server`. See [registry modes](../concepts/registry.md). |
| `--remote` | `""` | The tracking plan repository's clone URL. Required with `--registry git`. |
| `--url` | `""` | The registry server's URL. Required with `--registry server`. |

## Usage

```bash
event-spec init shop
# Created event-spec.yaml
```

```yaml title="event-spec.yaml"
$schema: "https://event-spec.io/schemas/workspace/v1"
version: 1
workspace: shop
registry:
  mode: local
specs_dir: ./specs
sources_dir: ./sources
destinations_dir: ./destinations
```

It also creates the `specs`, `sources` and `destinations` folders. With `--registry git` the specs live in the tracking plan repository, so `specs` isn't created:

```bash
event-spec init shop --registry git --remote git@github.com:acme/tracking-plan.git
```

With `--registry server`, the API key is read from the `EVENT_SPEC_API_KEY` environment variable:

```bash
event-spec init shop --registry server --url https://registry.example.com
```

`init` never overwrites an existing `event-spec.yaml`. See the [workspace reference](../spec-reference/workspace.md) for every setting.

## Next steps

1. Add a source for each app that sends events: [`event-spec new source`](./new.md#sources)
2. Add the destinations they send to: [`event-spec new destination`](./new.md#destinations)
3. Add event specs: [`event-spec new`](./new.md)
