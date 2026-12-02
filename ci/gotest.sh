#!/bin/sh
# Runs the Go tests of the module in the current directory in parallel
# processes: each package's test binary is built once, its tests are dealt
# round-robin into groups, and every group runs in a copy of the binary of its
# own. The tests mostly wait on processes they start, so there are two groups
# per CPU, at most 16, unless GOTEST_SHARDS says how many. Arguments are passed
# to each test binary (for example -test.v).
set -eu
shards=${GOTEST_SHARDS:-$(($(getconf _NPROCESSORS_ONLN) * 2))}
if [ -z "${GOTEST_SHARDS:-}" ] && [ "$shards" -gt 16 ]; then shards=16; fi
work=$(mktemp -d)
pids=
trap 'rm -rf "$work"' EXIT
trap 'kill $pids 2>/dev/null; exit 130' INT TERM

go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}} {{.Dir}}{{end}}' ./... > "$work/packages"
p=0
while read -r pkg dir; do
  p=$((p + 1))
  go test -c -o "$work/$p.test" "$pkg"
  (cd "$dir" && "$work/$p.test" -test.list '.*') > "$work/list"
  grep -E '^(Test|Example|Fuzz)' "$work/list" | sed "s/^/$p /"
done < "$work/packages" > "$work/tests"
total=$(($(wc -l < "$work/tests")))
if [ "$shards" -gt "$total" ]; then shards=$total; fi
awk -v n="$shards" -v work="$work" '{ print > (work "/group" (NR - 1) % n) }' "$work/tests"

group() {
  g=$1 start=$(date +%s) status=0
  shift
  mkdir "$work/tmp$g"
  p=0
  while read -r pkg dir; do
    p=$((p + 1))
    names=$(awk -v p="$p" '$1 == p { print $2 }' "$work/group$g" | paste -sd '|' -)
    if [ -z "$names" ]; then continue; fi
    (cd "$dir" && TMPDIR="$work/tmp$g" "$work/$p.test" -test.run "^($names)$" -test.timeout=10m "$@") || status=1
  done < "$work/packages"
  if [ "$status" = 0 ]; then result=ok; else result=FAIL; fi
  echo "$result group $g: $(wc -l < "$work/group$g" | tr -d ' ') tests in $(($(date +%s) - start))s"
  return "$status"
}

g=0
while [ "$g" -lt "$shards" ]; do
  group "$g" "$@" > "$work/log$g" 2>&1 &
  pids="$pids $!"
  g=$((g + 1))
done
failed=0 g=0
for pid in $pids; do
  wait "$pid" || failed=$((failed + 1))
  cat "$work/log$g"
  g=$((g + 1))
done
if [ "$failed" = 0 ]; then
  echo "ok: $total tests in $shards groups"
else
  echo "FAIL: $failed of $shards groups failed"
  exit 1
fi
