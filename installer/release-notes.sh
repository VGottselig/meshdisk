#!/bin/sh
# Release notes for version X.Y.Z: its section "## X.Y.Z …" from CHANGELOG.md, without the
# heading. Fails if the section is missing or empty – a release needs its changelog entry.
#   installer/release-notes.sh 0.5.0 > notes.md
set -e
v=$1
root=$(dirname "$0")/..
notes=$(awk -v v="$v" '
  { sub(/[[:cntrl:]]+$/, "") }
  /^## / { p = ($2 == v); next }
  p' "$root/CHANGELOG.md")
if [ -z "$(printf '%s' "$notes" | tr -d '[:space:]')" ]; then
  echo "CHANGELOG.md has no section '## $v' – add it before tagging v$v" >&2
  exit 1
fi
printf '%s\n' "$notes"
