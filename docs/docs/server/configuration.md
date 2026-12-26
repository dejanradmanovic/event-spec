---
sidebar_position: 5
---

# Configuration

## Database

The server requires a database DSN passed via the `--db` flag:

```bash
event-spec serve --db <dsn>
```

| Database | DSN format | Use case |
|----------|-----------|---------|
| SQLite | `file:./registry.db` | Development, single-node deployments |
| PostgreSQL | `postgres://user:pass@host:5432/dbname` | Production, multi-instance deployments |

The schema is applied automatically on first startup. You can safely stop the server, swap the binary, and restart — migrations are additive and applied automatically.

### PostgreSQL example

```bash
event-spec serve \
  --port 8080 \
  --db "postgres://event_spec:secret@db.internal:5432/event_spec"
```

### SQLite in CI

```bash
event-spec serve --db file:/tmp/registry.db &
```

### SQLite and concurrent requests

With SQLite, the server opens the database so concurrent requests can share it. A write that finds the database locked waits up to 5 seconds for the lock instead of failing (`busy_timeout`). Reads and the write don't block each other (`journal_mode=WAL`). WAL keeps two files next to the database, `registry.db-wal` and `registry.db-shm`, so keep them on the same volume, and back up all three together or with the server stopped. A DSN that sets either pragma keeps its own value, for example `file:./registry.db?_pragma=busy_timeout(10000)`.

## Server flags

| Flag | Default | Description |
|------|---------|-------------|
| `--port` | `8080` | HTTP listen port |
| `--db` | *(required)* | Database DSN |

## Runtime configuration

Runtime settings are stored in the database and can be changed without restarting the server. Changes take effect immediately.

### hooks_enabled

Controls whether the validation and sampling hooks run on relay events.

| Value | Behavior |
|-------|---------|
| `true` (default) | Validation and sampling hooks run on every relay event |
| `false` | All relay events pass through to providers without hook processing |

```bash
# Disable hooks (useful during migrations or debugging)
event-spec admin config set hooks_enabled false

# Re-enable
event-spec admin config set hooks_enabled true
```

Via the API:

```bash
curl -X PUT http://localhost:8080/v1/admin/config/hooks_enabled \
  -H "Authorization: Bearer <admin-key>" \
  -H "Content-Type: application/json" \
  -d '{"value": "false"}'
```

The startup value is `true` unless `HooksDisabled: true` is set in the server Config struct. The database setting overrides the startup value, so the admin endpoint persists across restarts.

## Environment variables

The server does not read environment variables directly, but destination configs support `${VAR}` expansion for provider credentials:

```yaml title="destinations/amplitude.yaml"
config:
  api_key: "${AMPLITUDE_API_KEY}"
```

The variable is read from the server process's environment when the relay sends to the destination. A value that isn't written as `${VAR}` is used as the key itself.
