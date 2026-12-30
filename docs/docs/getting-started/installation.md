---
sidebar_position: 2
---

# Installation

## CLI

The `event-spec` CLI is used to validate specs, generate typed wrappers, diff versions, audit codebases, and run the registry server.

### Via Go install

```bash
go install github.com/dejanradmanovic/event-spec/cmd/event-spec@latest
```

Requires Go 1.21+. The binary lands in `$GOPATH/bin` (ensure it's on your `$PATH`).

### From GitHub releases

Download a pre-built binary from the [releases page](https://github.com/dejanradmanovic/event-spec/releases):

```bash
# macOS (Apple Silicon)
curl -L https://github.com/dejanradmanovic/event-spec/releases/download/v@@VERSION@@/event-spec_v@@VERSION@@_darwin_arm64.tar.gz | tar xz
sudo mv event-spec /usr/local/bin/

# macOS (Intel)
curl -L https://github.com/dejanradmanovic/event-spec/releases/download/v@@VERSION@@/event-spec_v@@VERSION@@_darwin_amd64.tar.gz | tar xz
sudo mv event-spec /usr/local/bin/

# Linux (amd64)
curl -L https://github.com/dejanradmanovic/event-spec/releases/download/v@@VERSION@@/event-spec_v@@VERSION@@_linux_amd64.tar.gz | tar xz
sudo mv event-spec /usr/local/bin/
```

Linux on ARM64 has a `linux_arm64` archive, and Windows a `windows_amd64.zip`. In GitHub Actions, use the [`setup` action](../ci-integrations/github-actions.md#setup) instead.

Verify the installation:

```bash
event-spec --version
```

## Go SDK

Add the analytics runtime to your Go module:

```bash
go get github.com/dejanradmanovic/event-spec@latest
```

To use the Amplitude provider:

```bash
go get github.com/dejanradmanovic/event-spec/provider/amplitude@latest
```

## TypeScript SDK

Install from [npmjs](https://www.npmjs.com/org/event-spec):

```bash
# npm
npm install @event-spec/api

# pnpm
pnpm add @event-spec/api

# yarn
yarn add @event-spec/api
```

For the Amplitude provider:

```bash
npm install @event-spec/provider-amplitude
```

## Kotlin SDK

Published to GitHub Packages as `io.event-spec:kotlin-api`, with providers as separate artifacts. See [Kotlin SDK — Installation](../sdks/kotlin.md#installation) for the Gradle setup.

## Swift SDK

Add the package with Swift Package Manager. In Xcode choose **File → Add Package Dependencies…** and enter:

```
https://github.com/dejanradmanovic/event-spec
```

Then add the `EventSpecAnalytics` library to your target, plus `EventSpecAmplitude` or `EventSpecServerProvider` for the provider you use. See [Swift SDK — Installation](../sdks/swift.md#installation) for the `Package.swift` form.

## Browsers and mobile apps

For an anonymous ID, sessions, and events that aren't lost without a network, there is a package more: `@event-spec/browser`, `io.event-spec:kotlin-android` or the Swift library `EventSpecApple`. See [Browsers and mobile apps](../sdks/devices.md).

## Python SDK

Published to PyPI as `event-spec`, with providers as separate packages:

```bash
# uv
uv add event-spec event-spec-amplitude

# pip
pip install event-spec event-spec-amplitude
```

Use `event-spec-provider` instead of `event-spec-amplitude` for the [event-spec server provider](../providers/event-spec.md). See [Python SDK](../sdks/python.md).

## Workspace setup

Create an `event-spec.yaml` in your project root to configure the registry mode and directory layout:

```yaml title="event-spec.yaml"
$schema: "https://event-spec.io/schemas/workspace/v1"
version: 1
workspace: "my-company"
registry:
  mode: local
specs_dir: ./specs
sources_dir: ./sources
destinations_dir: ./destinations
```

See the [Workspace config reference](./workspace.md) for all options.

## Next steps

- [Quickstart](./quickstart.md) — write your first spec and generate typed wrappers
