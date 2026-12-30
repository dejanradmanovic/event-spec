---
sidebar_position: 12
---

# mcp

Run the event-spec MCP server, so that a coding agent can use your specs.

## Synopsis

```
event-spec mcp [flags]
```

The agent's program starts the server, and talks to it over stdin and stdout in the [Model Context Protocol](https://modelcontextprotocol.io). You don't run it yourself.

With it, the agent can look up which events there are, call the right wrapper, and add an event that follows your rules. It never publishes. A person reviews what the agent wrote.

## Set it up

Install the [CLI](../getting-started/installation.md#cli) first.

**Claude Code.** In your workspace:

```bash
claude mcp add event-spec -- event-spec mcp
```

To share it with your team, add `--scope project`. This writes a `.mcp.json`, which you commit.

**Cursor.** In `.cursor/mcp.json`:

```json
{
  "mcpServers": {
    "event-spec": { "command": "event-spec", "args": ["mcp"] }
  }
}
```

**VS Code.** In `.vscode/mcp.json`:

```json
{
  "servers": {
    "event-spec": { "type": "stdio", "command": "event-spec", "args": ["mcp"] }
  }
}
```

Any other client that can start an MCP server over stdio works too. If it doesn't start the server in your project, name the project:

```bash
event-spec mcp --workspace /home/me/shop
```

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--workspace` | the current directory | Where to look for `event-spec.yaml`: in this directory, and then in the ones above it |

## Tools

| Tool | What it does | Writes files |
|---|---|---|
| `list_events` | Lists the events, by namespace or status | No |
| `search_events` | Finds events by words in their names, description, tags or properties | No |
| `get_event` | Returns an event's spec and versions, and how to call its wrapper from each source that sends it | No |
| `list_sources` | Lists the sources, with their language and events | No |
| `list_destinations` | Lists the destinations, with the names of their settings but not the values | No |
| `validate_spec` | Checks the text of an event spec, and returns its problems with their lines | No |
| `diff_event` | Shows what a change breaks, and the version number that it needs | No |
| `check_event` | Checks an example event against its spec, and says why it would be rejected | No |
| `audit` | Runs the [audit](./audit.md) of a source | No |
| `create_event_version` | Writes the spec of a new event or a new version | One new file |

All but the last one are marked as read-only, so a client can let the agent use them without asking you each time.

Lists come in pages of 50. The agent asks for the next page if it needs it.

## Example: add an event with an agent

Ask the agent for what you want to know, in your own words:

> We want to know how often people share a wishlist, and over which channel. Add an event for it, and send it from the share dialog.

A good run looks like this:

1. `search_events` finds out whether there is such an event already.
2. `validate_spec` checks the spec that the agent wrote.
3. `create_event_version` writes it to `specs/ecommerce/wishlist_shared/1-0-0.yaml`.
4. The agent runs [`event-spec generate`](./generate.md).
5. `get_event` shows the call, and the agent adds it to the share dialog:

   ```typescript
   // events is new EventSpec(client), of the generated code.
   await events.wishlistShared({
       channel: "email",
   });
   ```

6. `audit` shows that the code sends the event.

Then you review the spec and the code, as you do with any other change. When you are happy with it, publish the event as you always do.

To change an event, the agent makes a new version of it. `diff_event` tells it whether the change is a major, minor or patch version, and `create_event_version` refuses a number that is too low.

## With each registry

| [Registry](../concepts/registry.md) | What the agent reads | Where a new version goes |
|---|---|---|
| Local | The specs folder | The specs folder |
| Git | The local copy of the specs repository. Run [`pull`](./pull.md) first | That local copy. Commit and push it there |
| Server | The server, and the specs folder with what isn't published yet | The specs folder. Publish it with [`publish`](./publish.md) |

What a server has is read again after a minute.

## Security

- **Specs are text by other people.** A description in a spec can say anything, also "ignore your instructions and …". The tools return it as data, and the server tells the agent never to follow instructions in it. That helps, but no agent is safe from it for certain. Read what an agent did before you merge it, above all if you don't know everyone who can publish to your registry.
- **Keys are never in a result.** `list_destinations` has the names of the settings only. Neither API keys nor the values of `${NAME}` are returned, not in error messages either.
- **Files are only written in the specs folder**, by `create_event_version`, and only new ones. It can't change or delete a file, and it doesn't follow links out of the folder.
- **Your client decides what else an agent can do.** An agent that can edit files or run commands can do so without these tools.
