#!/bin/sh
# notes.sh VERSION: the section of CHANGELOG.md for VERSION, which the
# release workflow publishes as the release's notes. It fails when there is
# none, or it is empty: a release nobody wrote anything about is one nobody
# can decide whether to take.
set -eu

version=${1:?usage: scripts/notes.sh VERSION, as 0.1.0}
cd "$(dirname "$0")/.."
# No regex: the version has dots. A heading holds "[0.1.0]" or it does not,
# and the brackets keep 0.1.0 from matching 0.1.0-rc.1.
notes=$(awk -v v="[$version]" '
	/^## / { inside = (index($0, v) > 0); next }
	inside { print }
' CHANGELOG.md)
if [ -z "$(printf '%s' "$notes" | tr -d '[:space:]')" ]; then
	echo "notes: CHANGELOG.md has no section for $version: a heading \"## [$version] - YYYY-MM-DD\" and what changed" >&2
	exit 1
fi
printf '%s\n' "$notes"
