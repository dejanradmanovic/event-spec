#!/usr/bin/env bash
# Compares every spec version file a change touches with the base, using `event-spec diff`
# on file pairs:
#
#   - a new version file is diffed against the latest earlier version of the same event, which
#     checks that the declared SchemaVer bump covers the changes;
#   - an edited version file is diffed against its base copy: every change is a new version,
#     so any change to the spec (status and wording included) is an error;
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

if ! command -v jq > /dev/null; then
  echo "::error::The breaking-change check needs jq on the runner."
  exit 1
fi

section() { # title, text
  # shellcheck disable=SC2016 # The backticks are Markdown.
  printf '### %s\n\n```\n%s\n```\n\n' "$1" "$2" >> "$report"
}

# Writes `event-spec diff --format json` for the file pair $1 → $2 to $tmp/diff.json, and
# returns diff's exit status: 0, 1 for a version error (the JSON is still written), or 2 when
# the files couldn't be compared, with the reason in $tmp/diff.err.
diff_json() {
  local status=0
  event-spec diff --format json "$1" "$2" > "$tmp/diff.json" 2> "$tmp/diff.err" || status=$?
  if [ "$status" -le 1 ] && ! jq -e 'type == "object"' "$tmp/diff.json" > /dev/null 2>&1; then
    status=2
  fi
  return "$status"
}

# Appends a section for $tmp/diff.json: a table of its changes, with what callers must do
# about each breaking one, then the text $2.
table() { # title, text
  {
    printf '### %s\n\n' "$1"
    jq -r '
      def cell: tostring | gsub("\\|"; "\\|") | gsub("\n"; " ");
      def code: if . == null or . == "" then "—" else "`" + cell + "`" end;
      def hint: {
        rename_event: "Update reports and funnels built on the old name.",
        event_type_changed: "Update the call sites: the event is sent with a different call.",
        rename_prop: "Send the property under its new name.",
        remove_prop: "Stop sending it; reports using it get no new values.",
        add_required_prop: "Send it on every call.",
        make_required: "Send it on every call.",
        type_changed: "Send values of the new type.",
        remove_enum_value: "Stop sending the removed values."
      }[.kind] // "";
      if (.changes // []) == [] then "No changes."
      else
        "| Change | Field | Before | After | Breaking | Migration |",
        "| --- | --- | --- | --- | --- | --- |",
        (.changes[] | "| `\(.kind)` | \(.property | code) | \(.from | code) | \(.to | code) | \(if .breaking then "**Yes**" else "No" end) | \(if .breaking then hint else "" end) |")
      end' "$tmp/diff.json"
    printf '\n%s\n\n' "$2"
  } >> "$report"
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
  case "$status" in
    A*)
      prev="$(previous_version "$(dirname "$path")" "$path")"
      if [ -z "$prev" ]; then
        section "$path (new event)" "First version; nothing to compare."
        continue
      fi
      title="$path (new version, compared with $prev)"
      git show "$base:./$prev" > "$tmp/from.yaml"
      rc=0
      diff_json "$tmp/from.yaml" "$path" || rc=$?
      if [ "$rc" -eq 2 ]; then
        errors=$((errors + 1))
        section "$title" "$(cat "$tmp/diff.err")"
        continue
      fi
      if [ "$rc" -eq 1 ]; then
        errors=$((errors + 1))
        verdict_line="$(jq -r '"**Use version `\(.required_version)` instead of `\(.to_version)`:** the changes need at least that bump."' "$tmp/diff.json")"
      elif jq -e '(.changes // []) != []' "$tmp/diff.json" > /dev/null; then
        verdict_line="$(jq -r '"Version `\(.to_version)` covers these changes."' "$tmp/diff.json")"
      else
        verdict_line=""
      fi
      table "$title" "$verdict_line"
      ;;
    M*)
      title="$path (edited in place)"
      git show "$base:./$path" > "$tmp/from.yaml"
      rc=0
      diff_json "$tmp/from.yaml" "$path" || rc=$?
      if [ "$rc" -eq 2 ]; then
        errors=$((errors + 1))
        section "$title" "$(cat "$tmp/diff.err")"
        continue
      fi
      if jq -e '(.changes // []) == []' "$tmp/diff.json" > /dev/null; then
        section "$title" "The spec is unchanged (only its formatting or comments changed)."
        continue
      fi
      errors=$((errors + 1))
      # diff's version verdict is about bumping in place, which isn't the fix: leave it out.
      table "$title" "A published version can't be changed. Add a new version file with the change instead."
      ;;
    D*)
      breaking=$((breaking + 1))
      section "$path (removed)" "This version was removed; sources that pin it will fail. Keep it, and add a new version with status deleted instead."
      continue
      ;;
  esac
  if jq -e 'any(.changes[]?; .breaking)' "$tmp/diff.json" > /dev/null; then breaking=$((breaking + 1)); fi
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
