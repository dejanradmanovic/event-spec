#!/usr/bin/env bash
# Installs an event-spec CLI release and adds it to PATH for the rest of the job.
# Used by the setup action, and by the validate, generate and audit actions.
#
# Usage: install.sh [version]   version: MAJOR.MINOR.PATCH, with or without a leading v,
#                               or "latest" (the default)
# Env:   GH_TOKEN               optional; avoids the API rate limit when resolving "latest"
set -euo pipefail

repo="dejanradmanovic/event-spec"
version="${1:-latest}"
version="${version#v}"

if [ "$version" = "latest" ]; then
  auth=()
  [ -n "${GH_TOKEN:-}" ] && auth=(-H "Authorization: Bearer $GH_TOKEN")
  version=$(curl -fsSL -H "Accept: application/vnd.github+json" "${auth[@]}" \
    "https://api.github.com/repos/${repo}/releases/latest" |
    sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p' | head -n 1)
fi
if ! [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-.+][0-9A-Za-z.-]+)?$ ]]; then
  echo "::error::event-spec version must be MAJOR.MINOR.PATCH or latest, got '${version}'"
  exit 1
fi

case "${RUNNER_OS:-$(uname -s)}" in
  Linux) os=linux ext=tar.gz bin=event-spec ;;
  macOS | Darwin) os=darwin ext=tar.gz bin=event-spec ;;
  Windows | MINGW* | MSYS* | CYGWIN*) os=windows ext=zip bin=event-spec.exe ;;
  *) echo "::error::unsupported runner OS: ${RUNNER_OS:-$(uname -s)}"; exit 1 ;;
esac
case "${RUNNER_ARCH:-$(uname -m)}" in
  X64 | x86_64 | amd64) arch=amd64 ;;
  ARM64 | arm64 | aarch64) arch=arm64 ;;
  *) echo "::error::unsupported runner architecture: ${RUNNER_ARCH:-$(uname -m)}"; exit 1 ;;
esac

# The runner's tool cache, so a later step or action in the same job reuses the download.
dir="${RUNNER_TOOL_CACHE:-${HOME}/.cache}/event-spec/${version}/${arch}"
[ "$os" = windows ] && command -v cygpath > /dev/null && dir=$(cygpath -u "$dir")

if [ ! -x "${dir}/${bin}" ]; then
  asset="event-spec_v${version}_${os}_${arch}.${ext}"
  url="https://github.com/${repo}/releases/download/v${version}/${asset}"
  echo "Installing event-spec v${version} from ${url}"
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  if ! curl -fsSL -o "${tmp}/${asset}" "$url"; then
    echo "::error::no event-spec release asset ${asset} (version v${version}, ${os}/${arch})"
    exit 1
  fi
  mkdir -p "${tmp}/x" "$dir"
  if [ "$ext" = zip ]; then
    # unzip where Git Bash has it; otherwise Windows' own tar, which reads zip files.
    systar="${SYSTEMROOT:-C:\\Windows}\\System32\\tar.exe"
    if command -v unzip > /dev/null; then
      unzip -q -o "${tmp}/${asset}" -d "${tmp}/x"
    elif [ -x "$(cygpath -u "$systar")" ]; then
      "$(cygpath -u "$systar")" -xf "$(cygpath -w "${tmp}/${asset}")" -C "$(cygpath -w "${tmp}/x")"
    else
      powershell -NoProfile -Command "Expand-Archive -Force '$(cygpath -w "${tmp}/${asset}")' '$(cygpath -w "${tmp}/x")'"
    fi
  else
    tar -xzf "${tmp}/${asset}" -C "${tmp}/x"
  fi
  found=$(find "${tmp}/x" -type f -name "$bin" | head -n 1)
  [ -n "$found" ] || { echo "::error::${asset} holds no ${bin}"; exit 1; }
  mv "$found" "${dir}/${bin}"
  chmod +x "${dir}/${bin}"
fi

if [ -n "${GITHUB_PATH:-}" ]; then
  if [ "$os" = windows ] && command -v cygpath > /dev/null; then cygpath -w "$dir"; else echo "$dir"; fi >> "$GITHUB_PATH"
fi
if [ -n "${GITHUB_OUTPUT:-}" ]; then
  echo "version=${version}" >> "$GITHUB_OUTPUT"
  path="${dir}/${bin}"
  [ "$os" = windows ] && command -v cygpath > /dev/null && path=$(cygpath -w "$path")
  echo "path=${path}" >> "$GITHUB_OUTPUT"
fi
"${dir}/${bin}" --version
