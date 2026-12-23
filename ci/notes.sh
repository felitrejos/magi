#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
notes=$(awk -v v="$1," '/^## / { found = $2 == v; next } found' CHANGELOG.md | sed '/./,$!d')
[ -n "$notes" ] || { echo "CHANGELOG.md has no section for $1" >&2; exit 1; }
printf '%s\n' "$notes"
