---
sidebar_position: 1
---

# Editor Support

event-spec publishes a JSON Schema for each kind of file in a workspace. An editor that runs a YAML language server uses them to complete keys and values, show each field's description on hover, and mark a key or value the file can't have, as you type.

## Naming a file's schema

Each file names its schema in a `$schema` key. A YAML language server reads it and loads the schema from it, with nothing else to set up.

```yaml title="specs/ecommerce/product_viewed/1-0-0.yaml"
$schema: "https://event-spec.io/schemas/event/v1"
name: product_viewed
```

```yaml title="sources/web-app.yaml"
$schema: "https://event-spec.io/schemas/source/v1"
name: web-app
language: typescript
```

An event spec must have the key: a file without it isn't read as one. Specs created with [`event-spec new`](../cli/new.md) already have it. In a source, a destination and `event-spec.yaml` the key is optional, and [`event-spec validate`](../cli/validate.md) reports a value other than that file's own schema.

## Without the key

To leave the key out of sources, destinations and `event-spec.yaml`, map the files to their schemas once in your editor's settings instead. With the YAML language server's `yaml.schemas` setting:

```json
{
  "yaml.schemas": {
    "https://event-spec.io/schemas/source/v1": "sources/*.yaml",
    "https://event-spec.io/schemas/destination/v1": "destinations/*.yaml",
    "https://event-spec.io/schemas/workspace/v1": "event-spec.yaml"
  }
}
```

Adjust the globs if your workspace sets `sources_dir` or `destinations_dir`.

For a destination, the schema knows the `config` keys of each built-in provider, so it completes and describes them once `provider` is set. It doesn't reject other keys there: a provider of your own can read any.

## Schemas

| File | Schema |
|------|--------|
| Event spec | `https://event-spec.io/schemas/event/v1` |
| Source | `https://event-spec.io/schemas/source/v1` |
| Destination | `https://event-spec.io/schemas/destination/v1` |
| `event-spec.yaml` | `https://event-spec.io/schemas/workspace/v1` |

Each is also served with a `.json` extension, such as `https://event-spec.io/schemas/event/v1.json`, for tools that go by the extension. They are JSON Schema draft-07.

## What the schemas don't check

A schema checks one file at a time: its keys, their types and their allowed values. [`event-spec validate`](../cli/validate.md) also checks what spans files, such as a source that pins a version no spec defines, a destination name nothing defines, or a `provider_overrides` entry that renames a property the event doesn't have. Run it in CI.
