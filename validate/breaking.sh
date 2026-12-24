#!/usr/bin/env bash
# Compares every spec version file a change touches with the base, using `event-spec diff`
# on file pairs:
#
#   - a new version file is diffed against the latest earlier version of the same event, which
#     checks that the declared SchemaVer bump covers the changes;
#   - an edited version file is diffed against its base copy: a published version may change
#     status or wording, but a breaking edit in place is an error. A version that is a draft
#     at the base may be edited in any way, since nothing can rely on it yet; that includes
#     the edit that makes it active;
#   - a removed version file is reported as breaking, since sources can pin it.
#
# Run from the workspace directory. Used by the validate action.
#
# Env:
#   BASE        base commit or ref to compare with. Empty: the pull request's base branch
#               (BASE_REF), or on a push the commit before it (BEFORE)
#   SPECS_DIR   specs directory, relative to the workspace (default: specs_dir from
#               event-spec.yaml, or ./specs)
#   FAIL_ON     breaking: fail on errors and on unapproved breaking changes;
#               errors (default): fail only on errors; never: report only
#   APPROVED    true when the breaking changes are approved (the allow label is set)
#   COMMENT     true to comment on the pull request PR in REPO, with GH_TOKEN
set -euo pipefail

# actions/checkout fetches one commit by default; the diff needs the history back to the
# merge base.
if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
  git fetch --no-tags --quiet --unshallow origin
fi
base="${BASE:-}"
if [ -z "$base" ] && [ -n "${BASE_REF:-}" ]; then
  git fetch --no-tags --quiet origin "+refs/heads/$BASE_REF:refs/remotes/origin/$BASE_REF"
  base="origin/$BASE_REF"
elif [ -z "$base" ] && [ -n "${BEFORE:-}" ] && ! [[ "$BEFORE" =~ ^0+$ ]]; then
  base="$BEFORE"
fi
if [ -z "$base" ]; then
  echo "::notice::No base to compare with (a new branch, or not a pull request or push); nothing to diff."
  exit 0
fi
specs_dir="${SPECS_DIR:-}"
if [ -z "$specs_dir" ] && [ -f event-spec.yaml ]; then
  specs_dir=$(sed -n 's/^specs_dir: *["'\'']\{0,1\}\([^"'\'' #]*\).*/\1/p' event-spec.yaml | head -n 1)
fi
specs_dir="${specs_dir:-./specs}"
specs_dir="${specs_dir#./}"
specs_dir="${specs_dir%/}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
report="$tmp/report.md"
: > "$report"
errors=0
breaking=0

section() { # title, text
  printf '### %s\n\n```\n%s\n```\n\n' "$1" "$2" >> "$report"
}

# Path of the highest SchemaVer file in an event directory at the base, other than $2.
previous_version() {
  git ls-tree --name-only "$base" -- "$1/" 2> /dev/null |
    grep -E '/[0-9]+-[0-9]+-[0-9]+\.yaml$' |
    grep -vxF "$2" |
    sed -E 's#.*/([0-9]+)-([0-9]+)-([0-9]+)\.yaml$#\1 \2 \3 &#' |
    sort -k1,1n -k2,2n -k3,3n |
    tail -n 1 |
    cut -d' ' -f4
}

pattern="^${specs_dir//./\\.}/[^/]+/[^/]+/[0-9]+-[0-9]+-[0-9]+\.yaml$"
while IFS=$'\t' read -r status path; do
  [[ "$path" =~ $pattern ]] || continue
  out=""
  case "$status" in
    A*)
      prev="$(previous_version "$(dirname "$path")" "$path")"
      if [ -z "$prev" ]; then
        section "$path (new event)" "First version; nothing to compare."
        continue
      fi
      git show "$base:./$prev" > "$tmp/from.yaml"
      out="$(event-spec diff "$tmp/from.yaml" "$path" 2>&1)" || errors=$((errors + 1))
      section "$path (new version, compared with $prev)" "$out"
      ;;
    M*)
      git show "$base:./$path" > "$tmp/from.yaml"
      out="$(event-spec diff "$tmp/from.yaml" "$path" 2>&1 || true)"
      # [[:space:]] also takes the \r of a file with CRLF line endings.
      if grep -qE '^status:[[:space:]]*["'\'']?draft["'\'']?[[:space:]]*(#.*)?$' "$tmp/from.yaml"; then
        # A draft isn't published to anyone yet: report the changes, but neither as an
        # error nor as breaking.
        out="$(grep -vE '^(Version:|Error: version must strictly increase)' <<< "$out" | sed '/^$/N;/^\n$/D' || true)
A draft: allowed as an edit in place, breaking or not."
        section "$path (draft, edited in place)" "$out"
        continue
      fi
      if grep -q '^BREAKING' <<< "$out"; then
        errors=$((errors + 1))
        out="$out
A published version was changed in a breaking way. Add a new version file instead."
      else
        # The CLI asks for a bump for any change, but a published version may be edited in
        # place when nothing breaks, so drop its version verdict and error.
        out="$(grep -vE '^(Version:|Error: version must strictly increase)' <<< "$out" | sed '/^$/N;/^\n$/D' || true)
Not breaking: allowed as an edit to a published version."
      fi
      section "$path (edited in place)" "$out"
      ;;
    D*)
      breaking=$((breaking + 1))
      section "$path (removed)" "This version was removed; sources that pin it will fail. Set its status to deleted instead."
      ;;
  esac
  if grep -q '^BREAKING' <<< "$out"; then breaking=$((breaking + 1)); fi
done < <(git diff --name-status --no-renames --relative "$base"...HEAD -- "$specs_dir")

if [ -n "${GITHUB_OUTPUT:-}" ]; then
  echo "breaking=$breaking" >> "$GITHUB_OUTPUT"
  echo "errors=$errors" >> "$GITHUB_OUTPUT"
fi

if [ -s "$report" ]; then cat "$report"; else echo "No spec version files changed."; fi

if [ "$errors" -ne 0 ]; then
  verdict="**Some changes need a different version.** Fix the versions below before merging."
elif [ "$breaking" -ne 0 ] && [ "${APPROVED:-false}" = true ]; then
  verdict="**This pull request makes breaking changes**, approved with a label."
elif [ "$breaking" -ne 0 ]; then
  verdict="**This pull request makes breaking changes.** Consumers must move to the new versions before this is merged."
else
  verdict="No breaking changes."
fi

# Comments, updating this action's earlier comment rather than adding one per push. A token
# that can't comment (a fork's pull request, or no pull-requests: write) only warns.
comment() {
  local marker='<!-- event-spec/validate breaking changes -->' existing
  existing=$(gh api "repos/$REPO/issues/$PR/comments" --paginate \
    --jq ".[] | select(.body | contains(\"$marker\")) | .id" | tail -n 1) || return 1
  if [ "$errors" -ne 0 ] || [ "$breaking" -ne 0 ] || [ -n "$existing" ]; then
    {
      echo "$marker"
      echo "## Spec changes"
      echo
      echo "$verdict"
      echo
      cat "$report"
      echo "---"
      echo "*Posted by [event-spec/validate](https://github.com/dejanradmanovic/event-spec/tree/main/validate)*"
    } > "$tmp/comment.md"
    if [ -n "$existing" ]; then
      gh api -X PATCH "repos/$REPO/issues/comments/$existing" -F "body=@$tmp/comment.md" > /dev/null
    else
      gh api "repos/$REPO/issues/$PR/comments" -F "body=@$tmp/comment.md" > /dev/null
    fi
  fi
}
if [ "${COMMENT:-false}" = true ] && [ -n "${PR:-}" ]; then
  comment || echo "::warning::Could not comment on the pull request; the report is in this job's log."
fi

case "${FAIL_ON:-errors}" in
  never) exit 0 ;;
  errors | breaking) ;;
  *) echo "::error::fail-on must be breaking, errors or never, got '${FAIL_ON}'"; exit 1 ;;
esac
if [ "$errors" -ne 0 ]; then
  echo "::error::$errors spec change(s) need a different version."
  exit 1
fi
if [ "${FAIL_ON:-errors}" = breaking ] && [ "$breaking" -ne 0 ] && [ "${APPROVED:-false}" != true ]; then
  echo "::error::$breaking breaking spec change(s) not approved."
  exit 1
fi
