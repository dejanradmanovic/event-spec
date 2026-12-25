---
sidebar_position: 10
---

# publish

Publish one or more local event specs to a running registry server.

## Synopsis

```
event-spec publish <spec-file> [<spec-file>...] [flags]
```

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--dry-run` | `false` | Check each spec against the server and list its changes, without writing |

## Usage

Configure the server registry in `event-spec.yaml`:

```yaml title="event-spec.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/workspace/v1
version: 1
workspace: "my-company"
registry:
  mode: server
  url: https://registry.example.com
  api_key: ${REGISTRY_API_KEY}
```

Then publish a spec:

```bash
event-spec publish specs/ecommerce/product_viewed/1-0-0.yaml
```

Publish multiple specs at once:

```bash
event-spec publish specs/ecommerce/product_viewed/2-0-0.yaml \
                   specs/auth/user_signed_up/1-1-0.yaml
```

Every change is a new version. A version the server already has can't be changed, and a new version must be newer than the latest, by a bump that covers its changes (see [`POST /v1/events`](../server/api-reference.md#post-v1events)). Publishing a spec that is already published unchanged does nothing, so it's safe to publish every spec each time.

The specs are published oldest version first, whatever order they're given in.

Check what publishing would do, without writing:

```bash
event-spec publish --dry-run specs/ecommerce/product_viewed/*.yaml
```

```
ecommerce/product_viewed@1-0-0: no changes
ecommerce/product_viewed@1-1-0: new version, 1 change(s) from 1-0-0
  add_optional_prop        coupon
ecommerce/product_viewed@2-0-0: new version, 1 change(s) from 1-1-0
  remove_prop              coupon [BREAKING]
```

Each spec is checked as if the ones before it had been published. A spec the server would refuse is marked `rejected:` with the reason, and the command then exits with an error.

The CLI sends each spec to the server's `POST /v1/events` endpoint with the API key from the workspace config (or `REGISTRY_API_KEY` environment variable).

## Publish in CI

```yaml title=".github/workflows/publish-specs.yml"
on:
  push:
    branches: [main]
    paths: ['specs/**']

jobs:
  publish:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - run: go install github.com/dejanradmanovic/event-spec/cmd/event-spec@latest
      # Specs already published unchanged are skipped, so publishing all of them is safe.
      - run: event-spec publish $(find specs -name '*.yaml')
        env:
          REGISTRY_API_KEY: ${{ secrets.REGISTRY_API_KEY }}
```

## See also

- [Registry — Server](../registry/server.md) for running the server and managing API keys.
- [`serve`](./serve.md) for starting the server locally.
