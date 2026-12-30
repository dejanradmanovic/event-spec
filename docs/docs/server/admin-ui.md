---
sidebar_position: 6
---

# Admin UI

The web admin interface is served at `/ui/` on the same port as the API. Opening the root URL redirects there automatically:

```
http://localhost:8080/
```

## Dashboard

The dashboard gives a live snapshot of the registry — event counts by status and a recent activity feed showing the last 10 audit entries.

![Dashboard](/img/ui/dashboard.png)

## Event catalog

Browse all published event specs. Filter by namespace, status, or free-text search. Each row shows the display name, machine name, namespace, latest version, status badge, owner, tags, and whether it is marked required.

![Event catalog](/img/ui/events.png)

Clicking an event opens the detail view: full property table with types, required flags, enum constraints, and descriptions; version history with diff links; delivery config (sampling rate, priority, strategy); destination overrides; and context properties.

![Event detail](/img/ui/events-details.png)

### Publishing events

Use **+ Publish Event** (top-right in the catalog) to create a new event spec. A structured form guides you through all required fields:

![New event form](/img/ui/event-new.png)

A raw YAML editor is also available for direct editing with live syntax validation:

![New event YAML editor](/img/ui/event-new-yaml.png)

To change an event, use **Publish New Version** on its detail page. The form starts from the latest version. Every change, including a status change such as deprecating or deleting the event, is published as a new version: the version must be newer than the latest, by a bump that covers the changes. A published version can't be changed. When the version is wrong, the form says so and suggests one.

### Diffing versions

Click **Diff** next to any version in the version history to compare it against another version. Breaking changes are highlighted in red; additions in green.

![Event diff](/img/ui/event-diff.png)

### Where events are used

When your apps [upload their audit reports](../cli/audit.md#upload-the-report), the catalog has a **Used in** column with the apps whose code has the event, and a filter for events that are **not found in the code**: the ones you may be able to deprecate. An event that no report checked is listed there too, as **In no report**.

An event's page shows each app with the files and lines of the calls, and the commit they are from. It also shows calls that send the event without the generated code, and names the apps that haven't uploaded a report. An app's page sums up its last report.

The server doesn't count the events it relays, so it can't say whether one still arrives.

## Audit log

A chronological log of every mutating operation — event publishes, key creations, source and destination changes. Filterable by time range, entity type, and user.

![Audit log](/img/ui/audit.png)

## Destinations

Create, view, edit, and delete analytics provider destinations. Each row shows the destination name, provider type, and number of config keys set.

![Destinations](/img/ui/destinations.png)

Use **+ Add Destination** to register a new provider. Provider-specific config fields are shown as a structured YAML editor:

![New destination form](/img/ui/destination-new.png)

## Apps

Register and manage app sources. Each app declares its platform, language, and the destinations the relay sends its events to.

![Apps](/img/ui/apps.png)

Use **+ Add App** to register a new source:

![New app form](/img/ui/apps-new.png)

## API Keys

Create and revoke API keys. The inline form lets you set an identity, label, role, and optional expiry. Raw key values are displayed once on creation and never stored.

![API Keys](/img/ui/api-keys.png)

## Status page

A public status page at `/status` (no authentication required) shows server uptime and the live reachability of every configured destination. Safe to bookmark or link from a runbook.

![Status page](/img/ui/status.png)

## See also

- [`event-spec admin`](../cli/admin.md) — CLI alternative for all admin operations
- [Authentication](./authentication.md) — API key roles required for admin operations
