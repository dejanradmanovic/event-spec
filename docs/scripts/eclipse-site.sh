#!/usr/bin/env bash
# Puts the Eclipse plugin's update site into the built docs, for https://event-spec.io/eclipse/.
#
# Each release has the plugin's p2 repository attached, as event-spec-eclipse-<version>.zip. This
# unpacks each into <out>/<version>/ and lists them in a composite repository, so that the one URL
# has every version. The releases are the only copy that counts: the site is made from them on
# every deployment, so a deployment can't lose or change a version.
#
# Usage: docs/scripts/eclipse-site.sh <out>    (needs gh, with GH_TOKEN and GH_REPO, and unzip)
set -euo pipefail

out=${1:?usage: eclipse-site.sh <out>}
# The releases up to this one stay on GitHub only: they aren't signed, and can bring an LSP4E that
# needs a later Java than Eclipse runs on.
unsigned=0.22.0

rm -rf "$out"
mkdir -p "$out"
zips=$(mktemp -d)
trap 'rm -rf "$zips"' EXIT

# A release that is still being made doesn't have its zip yet. The docs are deployed again when
# it's finished.
# shellcheck disable=SC2016 # $tag is a variable of jq
assets=$(gh api --paginate "repos/$GH_REPO/releases" --jq '.[]
  | select(.draft or .prerelease | not) | .tag_name as $tag | .assets[]
  | select(.name == "event-spec-eclipse-\($tag | ltrimstr("v")).zip") | $tag | ltrimstr("v")')

versions=()
while read -r version; do
  [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || continue
  [ "$(printf '%s\n' "$unsigned" "$version" | sort -V | tail -n 1)" != "$unsigned" ] || continue
  versions+=("$version")
done < <(sort -V <<<"$assets")

if [ "${#versions[@]}" -eq 0 ]; then
  echo "no release has a signed Eclipse plugin yet, so there is no update site"
  rmdir "$out"
  exit 0
fi

for version in "${versions[@]}"; do
  gh release download "v$version" --repo "$GH_REPO" --pattern "event-spec-eclipse-$version.zip" --dir "$zips"
  mkdir "$out/$version"
  unzip -q "$zips/event-spec-eclipse-$version.zip" -d "$out/$version"
  echo "added $version"
done

# composite <file> <processing instruction> <repository type>
composite() {
  {
    echo "<?xml version='1.0' encoding='UTF-8'?>"
    echo "<?$2 version='1.0.0'?>"
    echo "<repository name='Event Spec' type='$3' version='1.0.0'>"
    echo "  <properties size='2'>"
    echo "    <property name='p2.timestamp' value='$(date +%s)000'/>"
    # A version that can't be read is an error, instead of missing without a word.
    echo "    <property name='p2.atomic.composite.loading' value='true'/>"
    echo "  </properties>"
    echo "  <children size='${#versions[@]}'>"
    printf "    <child location='%s'/>\n" "${versions[@]}"
    echo "  </children>"
    echo "</repository>"
  } >"$out/$1"
}
composite compositeContent.xml compositeMetadataRepository \
  org.eclipse.equinox.internal.p2.metadata.repository.CompositeMetadataRepository
composite compositeArtifacts.xml compositeArtifactRepository \
  org.eclipse.equinox.internal.p2.artifact.repository.CompositeArtifactRepository

# Tells p2 which files to ask for, so that it doesn't try others first.
cat >"$out/p2.index" <<'INDEX'
version=1
metadata.repository.factory.order=compositeContent.xml,!
artifact.repository.factory.order=compositeArtifacts.xml,!
INDEX

# For people who open the URL in a browser.
cat >"$out/index.html" <<'HTML'
<!doctype html>
<html lang="en">
  <meta charset="utf-8">
  <title>Event Spec for Eclipse: update site</title>
  <meta http-equiv="refresh" content="0; url=/docs/editors/eclipse">
  <p>This is an update site for Eclipse. <a href="/docs/editors/eclipse">How to install the plugin</a></p>
</html>
HTML
