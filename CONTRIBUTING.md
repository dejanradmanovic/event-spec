# Contributing to event-spec

Thank you for your interest in contributing. This document covers the development setup, workflow, and conventions.

## Prerequisites

- Go 1.26+
- [golangci-lint](https://golangci-lint.run/usage/install/)
- [lefthook](https://github.com/evilmartians/lefthook) (for git hooks)
- [uv](https://docs.astral.sh/uv/getting-started/installation/), only for the Python SDK; it installs the Python version the SDK pins. `make install-tools` installs it with Homebrew, winget or pipx, whichever it finds first

Install all dev tools at once:

```bash
make install-tools
```

## Setup

```bash
git clone https://github.com/dejanradmanovic/event-spec.git
cd event-spec
go mod download
make hooks   # install pre-commit and pre-push hooks
```

## Development workflow

| Command | What it does |
|---|---|
| `make build` | Compile the CLI binary |
| `make test` | Run Go, Kotlin, Swift and Python tests |
| `make test-kotlin` / `make test-swift` / `make test-python` | Run one SDK's tests (Swift is skipped without a Swift toolchain, Python without uv) |
| `make test-cover` | Run Go tests and open HTML coverage report |
| `make lint` | Run golangci-lint plus the Kotlin and Swift format checks and the Python format, lint and type checks, and the check of the GitHub workflows |
| `make lint-workflows` | Check the GitHub workflows with [actionlint](https://github.com/rhysd/actionlint) (skipped without it), and their scripts and the repository's with [shellcheck](https://www.shellcheck.net), which you install yourself |
| `make lint-kotlin` / `make lint-swift` / `make lint-python` | Check one SDK (Swift is skipped without `swift-format`, Python without uv) |
| `make fmt` | Format all Go source files |
| `make fmt-kotlin` / `make fmt-swift` / `make fmt-python` | Format one SDK's sources |
| `make vet` | Run go vet |
| `make tidy` | Tidy and verify go modules |
| `make install-tools` | Install golangci-lint, lefthook, actionlint, pnpm + TypeScript dependencies, swift-format (macOS with Homebrew), uv (Homebrew, winget or pipx) and the Python SDK's dependencies |
| `make hooks` | Install the git hooks with lefthook |

The race detector is not part of `make test`; run `go test -race ./...` for it.

The Swift SDK is built and tested from the repository root (`swift build`, `swift test`), where `Package.swift` lives. It builds on macOS and on Linux with a Swift 6 toolchain; on Windows, use WSL.

- Never exec `git` with the environment as it is. Git exports `GIT_DIR` into hook environments, and it overrides `cmd.Dir` and `-C`, so an unguarded test operates on your own checkout under `pre-push`
  - In tests, use `testutil.GitCommand` / `testutil.RunGit`
  - In production code, don't import `testutil`: its git commits as a test user and ignores the user's git config. Give the package its own `gitEnv()`, as in `registry/git/resolver.go`, and add the file to `guardAllowedFiles` in `testutil/gitexec_guard_test.go`
  - `TestNoUnguardedGitExec` fails when a new direct call site appears, and the linter refuses `testutil` outside tests
- Running the Go tests needs git >= 2.32 (`GIT_CONFIG_GLOBAL`)

## Pre-commit hooks

After running `make hooks`, the following checks run automatically:

- **pre-commit** — `gofmt` (auto-formats staged Go files), `go vet`; when their files are staged, `pnpm format:check && pnpm typecheck && pnpm lint` (TypeScript), `ktfmtCheck` (Kotlin), `swift format lint --strict` (Swift), and `ruff format --check` and `ruff check` (Python)
- **pre-push** — `go test ./...`, `golangci-lint run`; when their files changed, `pnpm test` (TypeScript), Gradle `test` (Kotlin), `swift test` (Swift), and `mypy --strict` and `pytest` (Python)

The Swift hooks skip with a message when no Swift toolchain is installed, so you can push without one; CI runs them on macOS and Linux. The Python hooks do the same without [uv](https://docs.astral.sh/uv/); CI runs them on the oldest supported Python and the newest release.

## Adding a new analytics provider

1. Create `provider/{name}/provider.go` implementing the `provider.Provider` interface
2. Create `provider/{name}/config.go` for any provider-specific config
3. Register the provider in `provider/{name}/mapper.go` if property coercion is needed
4. Add the provider to the acceptance criteria checklist in the relevant GitHub issue
5. Add integration tests using `testutil.CaptureProvider`

## Adding a new codegen language

1. Create `codegen/templates/{lang}/wrapper.{ext}.tmpl`
2. Add a `LangConfig` entry in `codegen/languages.go`
3. Implement a `Namer` in `codegen/namer.go` if a new naming style is needed
4. Add golden file tests under `codegen/testdata/golden/{lang}/`

## Commit style

```
[scope] short imperative description

Optional body explaining WHY, not what. Reference issues with #N.
```

Examples:
```
[spec] add PropertyDef aliases for backwards-compatible property names
[provider/amplitude] fix batch payload encoding for integer properties
[codegen] generate enum const block for Go wrappers
```

## Pull requests

- One PR per issue
- Link the issue in the description: `Closes #N`
- Keep PRs focused; refactors unrelated to the issue go in separate PRs
- A user-visible behaviour change adds a `CHANGELOG.md` entry under `## [Unreleased]` in
  the same PR (see **Changelog** below)
- All CI checks must pass before merge

## Changelog

`CHANGELOG.md` follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

- If a PR changes something a user can observe — CLI behaviour, flags, config keys,
  generated code, SDK or provider APIs, an error message someone scripts against — it adds
  a bullet under `## [Unreleased]`, in the same PR, under `### Added`, `### Changed`,
  `### Deprecated`, `### Removed`, `### Fixed`, `### Security` or `### Breaking`.
- Internal refactors, test-only changes and typo fixes need no entry.
- A `### Breaking` entry says what to do, not only what changed: name the old setting and
  the new one, and link the issue or PR.
- Links in `CHANGELOG.md` must be absolute. The file is mirrored to
  `docs/docs/changelog.md` for [event-spec.io](https://event-spec.io/docs/changelog),
  which builds with `onBrokenLinks: 'throw'`. After editing `CHANGELOG.md`, regenerate the
  mirror and commit it:

  ```bash
  go test ./internal/changelog -update
  ```

## Versions in the docs

Don't write a release number into a docs page: it goes stale with the next release. Write
`@@VERSION@@` instead (`from: "@@VERSION@@"`, `event-spec-cli:v@@VERSION@@`). The docs build
replaces it with the latest GitHub release, in prose, inline code, code blocks and link URLs,
and the docs are rebuilt after every successful release. Offline, the build falls back to the
newest released section of `CHANGELOG.md`; `EVENT_SPEC_VERSION=1.2.3 npm run build` overrides
both.

Numbers that aren't "the current release" stay literal, such as a minimum version a feature
needs ("requires 0.5.2 or later") or a provider's own `Version` in an example.

## Releasing

Dispatch **Release** (`release.yml`) from `main` with the version **without** a leading `v`
(`1.2.3`). Nothing is tagged or published until a gate has passed:

- **preflight** — the version is `MAJOR.MINOR.PATCH`, the tag `v{version}` doesn't exist
  yet, and `CHANGELOG.md` has a section for the version
- **tests** — Go (with `-race`), TypeScript, Kotlin, Swift and Python, with the same commands as CI

Then the `tag` job pushes `v{version}`, which releases the Go module and the Swift package.
After that, the GitHub Release with binaries and Docker images, the npm packages, the
Maven artifacts and the PyPI packages are published in parallel, and the VS Code extension
and the JetBrains plugin once the GitHub Release is there. A failure anywhere in the gate leaves nothing
published. A failure after it, in one publish job, doesn't undo the others.

The Kotlin job publishes to GitHub Packages first and Maven Central second. A GitHub
Packages version can be deleted and republished; a Maven Central version can't. If Maven
Central fails, the job fails, but the release is still installable from GitHub Packages.

The Python job sets the version in every `pyproject.toml` under `sdk/python`, pins each
provider package (the uv workspace members under `sdk/python/packages/`) to the `event-spec`
of the same version, builds the wheels, installs them into a clean virtual environment and imports them, and only then
uploads to PyPI. A PyPI version can never be uploaded again, even after it is deleted, so
nothing is uploaded unless the wheels pass that check. If the upload itself fails, rerun the
failed job: the version is still free.

PyPI uploads use [Trusted Publishing](https://docs.pypi.org/trusted-publishers/), so there
is no token secret. Each distribution needs a publisher on pypi.org naming this repository,
the `release.yml` workflow and the `pypi` environment. A new distribution needs one added (as
a pending publisher, before its first release) or its upload fails.

The npm packages use [Trusted Publishing](https://docs.npmjs.com/trusted-publishers/) too, which
adds provenance by itself. npm only lets a workflow publish a package that exists, so each new
package under `sdk/typescript/packages` has to be registered before its first release. An owner
of the `event-spec` organization on npmjs runs `npm login` and then, in `sdk/typescript`,
`node scripts/register-packages.mjs`. It publishes an empty 0.0.0 and trusts the `release.yml`
workflow, and the release has to follow within 2 days. If publishing fails halfway, rerun the
failed job: it skips the versions that npmjs already has. If the job itself needs a fix, a rerun
wouldn't have it: merge the fix, and dispatch **Release** with the same version and `npm-only`.
That publishes only the npm packages, from the tag that is there.

The VS Code extension is attached to the GitHub release, and the same file is then published
to the Visual Studio Marketplace, with
[Trusted Publishing](https://code.visualstudio.com/api/working-with-extensions/publishing-extension)
too. The policy, on the `event-spec` publisher's Trusted Publishing page, names this
repository and the `release.yml` workflow, and no environment. If publishing fails, rerun the
failed job: it skips a version that the Marketplace already has.

The same file goes to [Open VSX](https://open-vsx.org/extension/event-spec/event-spec), where
VSCodium, Cursor and other editors built on VS Code look for extensions, also with
[Trusted Publishing](https://github.com/eclipse-openvsx/openvsx/wiki/Trusted-Publishing). The
trusted publisher, in the settings of an account that owns the `event-spec` namespace, names
this repository and the `release.yml` workflow, and no environment. Open VSX only accepts one
for an extension that exists, so the first version is published by hand with an access token. If
publishing fails, rerun the failed job: it skips a version that Open VSX already has.

The JetBrains plugin is signed and attached to the GitHub release, and the same file is then
uploaded to the JetBrains Marketplace, where JetBrains reviews each version before it's listed.
This takes three repository secrets:

- `JETBRAINS_MARKETPLACE_TOKEN` — a token from **My Tokens** in the Marketplace profile that
  owns the plugin
- `JETBRAINS_PRIVATE_KEY` and `JETBRAINS_CERTIFICATE_CHAIN` — the key that signs the plugin, in
  PEM form without a password, and its self-signed certificate. To make them:
  `openssl req -x509 -newkey rsa:4096 -nodes -days 3650 -subj "/CN=event-spec" -keyout key.pem -out chain.crt`

The Eclipse plugin's update site is signed with `GPG_PRIVATE_KEY` and `GPG_PASSPHRASE`, as the
Kotlin packages are, and attached to the GitHub release as a zip. When the release is finished,
`deploy-docs.yml` puts the zips of every release on <https://event-spec.io/eclipse/>, with
`docs/scripts/eclipse-site.sh`. The site is made from the releases each time, so deleting a release
takes its version off the site. If you change the key, change its fingerprint in
`docs/docs/editors/eclipse.md` too.

The release body comes from the version's `CHANGELOG.md` section, so a release needs a
promoted section. The promotion is an ordinary PR, merged before the release workflow is
dispatched:

1. Rename `## [Unreleased]` to `## [x.y.z] - YYYY-MM-DD`.
2. Add a fresh `## [Unreleased]` heading above it. Leaving it empty until the next change
   lands is fine; nothing fails on an empty `## [Unreleased]`.
3. Regenerate and commit the docs mirror: `go test ./internal/changelog -update`.
4. Preview the body the release will carry:
   `go run ./internal/changelog/cmd/release-notes -version x.y.z`.

Dispatching a version with no section fails the run in preflight, before anything is tagged
or published.

## Issue triage

Issues are tagged by phase (`phase-1` through `phase-4`) and layer (`spec-layer`, `sdk-runtime`, `codegen`, `governance`, `provider`, `hooks`, `registry`, `cli`). Pick something from `phase-1` if you want to start contributing.

## License

By contributing to event-spec you agree that your contributions will be licensed under the [GNU General Public License v3.0](LICENSE).

This means:
- You may use, copy, modify, and distribute the software under the same GPL v3 terms.
- Any derivative work or project that incorporates event-spec source code must also be distributed under GPL v3.
- You retain copyright on your own contributions; the CLA simply grants the project the right to include them.

See the full [LICENSE](LICENSE) file for the exact terms.
