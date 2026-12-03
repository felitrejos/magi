#!/bin/sh
cd -- "$1" || exit
shift
shallow=$(git rev-parse --git-path shallow) || exit
if [ -f "$shallow" ]; then cat -- "$shallow" || exit; fi
echo --
theirs=$(cat) || exit
{
  printf '%s\n' "$@"
  printf '%s\n' "$theirs" | grep '^--shallow '
  printf '%s\n' "$theirs" | grep -v '^--shallow ' | git cat-file --batch-check='%(objectname) %(objecttype)' | awk '$2 == "commit" { print "^" $1 }'
} | git pack-objects --stdout --revs --thin --quiet
