#!/bin/sh
cd -- "$1" || exit
shift
missing=
while IFS= read -r line && [ "$line" != -- ]; do
  git cat-file -e "$line^{commit}" 2>/dev/null </dev/null || missing="$missing $line"
done
git index-pack --stdin --fix-thin >/dev/null || exit
orphans=
for id in $missing; do
  for parent in $(git cat-file commit "$id" 2>/dev/null | sed -n '/^$/q; s/^parent //p'); do
    if ! git cat-file -e "$parent" 2>/dev/null; then
      orphans="$orphans $id"
      break
    fi
  done
done
while [ $# -gt 0 ]; do
  printf 'update %s %s\n' "$1" "$2"
  shift 2
done | git update-ref --stdin || exit
[ -n "$orphans" ] || exit 0
shallow=$(git rev-parse --git-path shallow) || exit
(set -C; : > "$shallow.lock") || exit
trap 'rm -f -- "$shallow.lock"' EXIT
{
  if [ -f "$shallow" ]; then cat -- "$shallow" || exit; fi
  for id in $orphans; do
    grep -qx "$id" "$shallow" 2>/dev/null || printf '%s\n' "$id"
  done
} > "$shallow.lock" && mv -- "$shallow.lock" "$shallow"
