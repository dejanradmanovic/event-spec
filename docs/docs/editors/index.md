---
sidebar_position: 1
---

# Editor Support

event-spec publishes a JSON Schema for each kind of file in a workspace. An editor that runs a YAML language server uses them to complete keys and values, show each field's description on hover, and mark a key or value the file can't have, as you type.

## Event specs

Nothing to set up. Every event spec starts with:

```yaml
$schema: "https://event-spec.io/schemas/event/v1"
```

A YAML language server reads that key and loads the schema from it. Specs created with [`event-spec new`](../cli/new.md) already have it.

## Sources, destinations and `event-spec.yaml`

These files have no `$schema` key. Name the schema in a comment on the file's first line:

```yaml title="sources/web-app.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/source/v1
name: web-app
language: typescript
```

Or map the files to their schemas once in your editor's settings. With the YAML language server's `yaml.schemas` setting:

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
