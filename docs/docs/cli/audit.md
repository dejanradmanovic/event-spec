---
sidebar_position: 7
---

# audit

Scan a codebase and report which events from the spec registry are actually used in the code.

## Synopsis

```
event-spec audit [source] [flags]
```

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--path` | `.` | Directory to scan |
| `--strict` | `false` | Exit 1 if any required events are unused |
| `--coverage-min` | `0` | Minimum coverage percentage required (0 = disabled) |
| `--report` | `text` | Output format: `text` \| `json` \| `html` |
| `--upload` | `false` | Send the report to the server (see [Upload the report](#upload-the-report)). Needs a source |
| `--branch` | the current one | With `--upload`, the branch of the code |

`--path`, `--coverage-min` and `--report` fall back to the source's `audit` settings, then to the workspace file's (see [Audit settings](#audit-settings)), and only then to the defaults above.

## Supported languages

| Language | How it reads the code |
|----------|-----------------------|
| Go | Parses each file, and finds calls to the generated wrapper methods |
| TypeScript and JavaScript | Tokenizes each file, skipping comments, strings and template literals, and finds calls by their shape |
| Swift | Tokenizes each file, skipping comments and every kind of string literal, and finds calls by their shape |
| Kotlin | Tokenizes each file, skipping comments and every kind of string literal, and finds calls by their shape |
| Python | Tokenizes each file, skipping comments, strings and docstrings, and finds calls to the generated functions, bare or through their module |

Sources in other languages can't be audited yet.

The scanner knows each language's generated wrapper names, so the code needs no annotations. It matches calls by name: it doesn't know the type of the object a method is called on. So it can miss or overcount:

- **Same-named methods.** A method on another object with the same name as a wrapper, such as `cart.productViewed()`, counts as a use.
- **Indirect calls.** A wrapper called through a variable, a callback or a dynamically built name isn't found.
- **Raw calls with a computed name.** A raw `track` call whose event name isn't a string literal isn't reported.

Generated files are never scanned, so the scanned path can include the generated code.

## Used, unused and rogue events

- **Used:** the code calls the event's generated wrapper.
- **Unused:** no call to the wrapper was found.
- **Rogue:** the code sends an event with a raw `track` call and a literal name, such as `client.track({ name: "Promo Clicked" })`, past the typed wrappers. That event may not be in the spec at all, and even one that is gets none of the wrapper's checks, so a raw call is rogue whatever its name. Other method calls are just methods, and aren't reported.

## Usage

```bash
# Scan current directory, infer language from source config
event-spec audit

# Scan using a specific source's event list and language
event-spec audit web-app

# Custom path
event-spec audit --path ./src

# HTML report
event-spec audit --report html > audit-report.html

# CI enforcement: fail if coverage < 80%
event-spec audit --coverage-min 80 --strict
```

## Output (text)

```
Event Coverage Report: web-app
================================================================================
Source:     web-app (typescript)
Scanned:    2 files
Events:     3 defined, 2 used (66.7% coverage)

✅ USED (2 events)
  ecommerce/checkout_started                          src/pages/pdp.ts:2
  ecommerce/product_viewed                            src/pages/home.ts:1

⚠️  UNUSED (1 events - defined in spec but not found in code)
  auth/user_signed_up                                Declared in specs/auth/user_signed_up/1-0-0.yaml

❌ ROGUE EVENTS (1 - sent but not in spec)
  Promo Clicked                                       src/pages/pdp.ts:3
```

A used event shows the first call found, and a required unused event is marked `[required]`.

## Output (JSON)

```json
{
  "source": "web-app",
  "language": "typescript",
  "scanned_files": 2,
  "coverage": {
    "total_events": 3,
    "used_events": 2,
    "unused_events": 1,
    "rogue_events": 1,
    "coverage_pct": 66.66666666666666
  },
  "used": [
    {
      "event": "ecommerce/checkout_started",
      "version": "1-0-0",
      "locations": [{ "file": "src/pages/pdp.ts", "line": 2 }]
    },
    {
      "event": "ecommerce/product_viewed",
      "version": "1-0-0",
      "locations": [
        { "file": "src/pages/home.ts", "line": 1 },
        { "file": "src/pages/pdp.ts", "line": 1 }
      ]
    }
  ],
  "unused": [
    { "event": "auth/user_signed_up", "version": "1-0-0", "spec_file": "specs/auth/user_signed_up/1-0-0.yaml" }
  ],
  "rogue": [
    { "event_name": "Promo Clicked", "locations": [{ "file": "src/pages/pdp.ts", "line": 3 }] }
  ]
}
```

An unused event that's [required](../spec-reference/event.md) has `"required": true`. The JSON lists every call of each used event.

## Audit settings

A source can set its own audit settings, for example where its app's code lives:

```yaml title="sources/web-app.yaml"
# ... other config ...
audit:
  path: ./apps/web/src
  coverage_min: 80
  report: text
```

The workspace file can set defaults for every source, and for `event-spec audit` run without a source:

```yaml title="event-spec.yaml"
# ... other config ...
audit:
  path: ./src
  coverage_min: 80
  report: json
```

Each setting is taken from the first place that sets it: the CLI flag, then the source's `audit` block (when you name a source), then the workspace file's. Paths are relative to the directory you run `event-spec` in.

## With a server registry

With a [server registry](../registry/server.md), `audit` reads the event specs from the server, with `registry.api_key`. Any role can read the server, so a `viewer` key is enough. If the server can't be reached, `audit` fails.

- **With a source**, it uses the source's file in the workspace. Without one, it uses the source of that name on the server, with its `audit` settings.
- **Without a source**, it checks every event on the server. The language is that of the first source in the workspace, or else of the first one on the server.

An unused event is listed with its version, since its spec isn't a file here. In the JSON report, its `spec_file` is empty.

## Upload the report

A server knows the events, but not the code. With `--upload`, `audit` sends its report to the [server registry](../registry/server.md) of `event-spec.yaml`, whose [admin UI](../server/admin-ui.md#where-events-are-used) then shows for each event which apps use it and where, and which events no app uses:

```bash
event-spec audit web-app --upload
```

It needs a source that is [on the server](../cli/admin.md), a `publisher` key in `registry.api_key`, and code that is in a git repository.

- **What is sent:** the [JSON report](#output-json), with the file paths and line numbers of the calls, the commit, its time, the branch, and the version of the CLI. Paths are relative to the root of the repository. The code itself isn't sent.
- **What is kept:** the last report of each source. The same report of the same commit changes nothing. On the same branch, an older commit doesn't replace a newer one, so running an old CI job again does no harm.
- **Which branch:** the server takes the report of any branch, and the last one counts. So upload from one branch only, the one you release from. The [GitHub Action](../ci-integrations/github-actions.md#audit-inputs) does that by itself. In other CI systems, set it in the job's conditions.

The branch is the one that is checked out. If only a commit is, as in many CI jobs, it's taken from GitHub Actions or GitLab CI, and elsewhere you name it with `--branch`.

What the scanner [can't see](#supported-languages), the server doesn't know either: "not found in the code" is a hint, not proof. Older versions of an app can also still send an event that is no longer in its code, so look at what arrives before you delete one.

## Exit codes

| Code | Meaning |
|------|---------|
| `0` | The audit passed, and the report is on the server if you asked for that |
| `1` | The audit failed: `--strict` or `--coverage-min` wasn't met, or it couldn't run |
| `2` | The audit passed, but `--upload` failed. The message says why |

`--upload` doesn't change when `--strict` and `--coverage-min` fail. A report that fails them is uploaded too.

## CI usage

```bash
# Fail if coverage drops below 80% or required events are unused
event-spec audit web-app --coverage-min 80 --strict

# The same, on the branch you release from
event-spec audit web-app --coverage-min 80 --strict --upload
```
