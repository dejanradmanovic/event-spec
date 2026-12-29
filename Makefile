.PHONY: build run test lint fmt vet tidy install-tools hooks help factory test-kotlin lint-kotlin fmt-kotlin test-swift lint-swift fmt-swift test-python lint-python fmt-python lint-workflows

BIN := event-spec
PORT ?= 8080
DB_DSN ?= file:./registry.db

# Python interpreter for `make factory`. Resolved from make's own environment
# rather than a shell conditional: launched from PowerShell or cmd, make uses
# cmd.exe as its shell, where `command -v` is a syntax error. Override with
# `make factory PY=...` if your interpreter is named something else.
# The Python SDK targets deliberately don't use PY: they run under the interpreter uv
# resolves from sdk/python/.python-version, the same one CI tests.
ifeq ($(OS),Windows_NT)
PY ?= py
else
PY ?= python3
endif

## build: compile the CLI binary
build:
	go build -o $(BIN) ./cmd/event-spec

## run: build and start the registry server (PORT and DB_DSN env vars override defaults)
run: build
	./$(BIN) serve --port $(PORT) --db $(DB_DSN)

## test: run all tests (Go, including the hooks/otel module, + Kotlin + Swift + Python)
test:
	go test ./...
	cd hooks/otel && go test ./...
	$(MAKE) test-kotlin
	$(MAKE) test-swift
	$(MAKE) test-python

## test-cover: run tests and open coverage report
test-cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out

# The Kotlin targets name sh, since make on Windows starts a plain command without one, and
# Windows can't run the gradlew script itself.

## test-kotlin: run Kotlin SDK tests
test-kotlin:
	sh ./sdk/kotlin/gradlew -p sdk/kotlin test

## test-swift: run Swift SDK tests (skipped when no Swift toolchain is present)
test-swift:
	@if ! command -v swift >/dev/null 2>&1; then \
		echo "swift not found - skipping Swift tests"; \
	elif [ ! -f Package.swift ]; then \
		echo "Package.swift not found - skipping Swift tests"; \
	else \
		swift test --enable-all-traits; \
	fi

# The Python targets are guarded like the Swift ones, in a single if/fi recipe line: make
# runs every recipe line in its own shell, so an `exit 0` on one line can't skip the next.

## test-python: run Python SDK tests (skipped when uv or the Python SDK is not present)
test-python:
	@if ! command -v uv >/dev/null 2>&1; then \
		echo "uv not found - skipping Python tests"; \
	elif [ ! -f sdk/python/pyproject.toml ]; then \
		echo "sdk/python/pyproject.toml not found - skipping Python tests"; \
	else \
		uv run --directory sdk/python --locked pytest; \
	fi

## lint: run all linters (Go + Kotlin + Swift + Python + workflows)
lint:
	golangci-lint run --timeout=5m
	cd hooks/otel && golangci-lint run --timeout=5m
	$(MAKE) lint-kotlin
	$(MAKE) lint-swift
	$(MAKE) lint-python
	$(MAKE) lint-workflows

## lint-kotlin: check Kotlin source formatting
lint-kotlin:
	sh ./sdk/kotlin/gradlew -p sdk/kotlin ktfmtCheck

## lint-swift: check Swift source formatting (skipped when no Swift toolchain is present)
lint-swift:
	@if ! command -v swift-format >/dev/null 2>&1; then \
		echo "swift-format not found - skipping Swift lint"; \
	elif [ ! -f Package.swift ]; then \
		echo "Package.swift not found - skipping Swift lint"; \
	else \
		swift-format lint --recursive --strict sdk/swift Package.swift; \
	fi

## lint-workflows: check the GitHub workflows and shell scripts (skipped without actionlint; needs shellcheck for the scripts)
lint-workflows:
	@if ! command -v actionlint >/dev/null 2>&1; then \
		echo "actionlint not found - skipping workflow lint"; \
	elif ! command -v shellcheck >/dev/null 2>&1; then \
		echo "shellcheck not found - checking the workflows without their scripts"; \
		actionlint; \
	else \
		actionlint && git ls-files -z '*.sh' | xargs -0 shellcheck; \
	fi

## lint-python: check Python SDK formatting, lint and types, as CI does (skipped when uv or the Python SDK is not present)
lint-python:
	@if ! command -v uv >/dev/null 2>&1; then \
		echo "uv not found - skipping Python lint"; \
	elif [ ! -f sdk/python/pyproject.toml ]; then \
		echo "sdk/python/pyproject.toml not found - skipping Python lint"; \
	else \
		cd sdk/python && \
		uv run --locked ruff format --check . && \
		uv run --locked ruff check . && \
		uv run --locked mypy --strict event_spec tests packages; \
	fi

## fmt: format Go source files (see fmt-kotlin, fmt-swift, fmt-python for the SDKs)
fmt:
	gofmt -w .

## fmt-kotlin: format Kotlin source files
fmt-kotlin:
	sh ./sdk/kotlin/gradlew -p sdk/kotlin ktfmtFormat

## fmt-swift: format Swift source files (skipped when no Swift toolchain is present)
fmt-swift:
	@if ! command -v swift-format >/dev/null 2>&1; then \
		echo "swift-format not found - skipping Swift format"; \
	elif [ ! -f Package.swift ]; then \
		echo "Package.swift not found - skipping Swift format"; \
	else \
		swift-format format --in-place --recursive sdk/swift Package.swift; \
	fi

## fmt-python: format Python SDK sources and apply safe lint fixes (skipped when uv or the Python SDK is not present)
fmt-python:
	@if ! command -v uv >/dev/null 2>&1; then \
		echo "uv not found - skipping Python format"; \
	elif [ ! -f sdk/python/pyproject.toml ]; then \
		echo "sdk/python/pyproject.toml not found - skipping Python format"; \
	else \
		cd sdk/python && \
		uv run --locked ruff check --fix . && \
		uv run --locked ruff format .; \
	fi

## factory: serve the software factory dashboard (board, backlog and merged PRs)
factory:
	$(PY) factory/serve.py

## vet: run go vet
vet:
	go vet ./...
	cd hooks/otel && go vet ./...

## tidy: tidy and verify go modules
tidy:
	go mod tidy
	go mod verify
	cd hooks/otel && go mod tidy && go mod verify

## install-tools: install dev tools (golangci-lint, lefthook, actionlint, swift-format, uv) and the TypeScript and Python SDK dependencies
install-tools:
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
	go install github.com/evilmartians/lefthook@latest
	go install github.com/rhysd/actionlint/cmd/actionlint@latest
	@command -v pnpm >/dev/null 2>&1 || npm install -g pnpm
	cd sdk/typescript && pnpm install
	@if command -v swift-format >/dev/null 2>&1; then \
		echo "swift-format already installed"; \
	elif [ "$$(uname -s)" = "Darwin" ] && command -v brew >/dev/null 2>&1; then \
		brew install swift-format; \
	else \
		echo "swift-format: skipped (needs macOS + Homebrew); see https://github.com/swiftlang/swift-format"; \
	fi
	@# uv comes from a package manager, never a downloaded install script. winget reports a
	@# non-zero exit when uv is already installed but not yet on this shell's PATH, so its
	@# failure is reported rather than fatal.
	@if command -v uv >/dev/null 2>&1; then \
		echo "uv already installed"; \
	elif command -v brew >/dev/null 2>&1; then \
		brew install uv; \
	elif command -v winget >/dev/null 2>&1; then \
		winget install --exact --id astral-sh.uv --accept-source-agreements --accept-package-agreements || \
			echo "uv: winget did not install it - see https://docs.astral.sh/uv/getting-started/installation/"; \
	elif command -v pipx >/dev/null 2>&1; then \
		pipx install uv; \
	else \
		echo "uv: skipped (needs Homebrew, winget or pipx); see https://docs.astral.sh/uv/getting-started/installation/"; \
	fi
	@if [ ! -f sdk/python/pyproject.toml ]; then \
		echo "sdk/python/pyproject.toml not found - skipping Python SDK dependencies"; \
	elif ! command -v uv >/dev/null 2>&1; then \
		echo "uv not found in this shell - skipping Python SDK dependencies (if it was just installed, open a new shell and run make install-tools again)"; \
	else \
		uv sync --directory sdk/python --locked; \
	fi

## hooks: install git hooks via lefthook (covers Go, TypeScript, Kotlin, Swift and Python)
hooks:
	lefthook install

## help: list available targets
help:
	@grep -E '^## ' Makefile | sed 's/## //'