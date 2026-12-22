#!/bin/sh
# Prints CHANGELOG.md's section for one version (the text under "## VERSION", up to the next "## "), for the GitHub
# release. Fails when the section is missing or empty, so a release can't go out without notes.
# Usage: scripts/release-notes.sh VERSION [CHANGELOG]
set -eu
version="${1:?usage: scripts/release-notes.sh VERSION [CHANGELOG]}"
changelog="${2:-$(dirname "$0")/../CHANGELOG.md}"
notes=$(awk -v v="## $version" '
	$0 == v { on = 1; next }
	on && /^## / { exit }
	on { print }
' "$changelog" | sed -e '/./,$!d')
if [ -z "$(printf '%s' "$notes" | tr -d '[:space:]')" ]; then
	echo "release-notes: no \"## $version\" section with text in $changelog" >&2
	exit 1
fi
printf '%s\n' "$notes"
