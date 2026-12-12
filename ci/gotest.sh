#!/bin/sh
set -eu
if [ $# -gt 0 ]; then
  echo "usage: ci/gotest.sh, run from remote/; GOTEST_WORKERS sets how many tests run at once" >&2
  exit 2
fi
workers=${GOTEST_WORKERS:-$(($(getconf _NPROCESSORS_ONLN) * 2))}
if [ -z "${GOTEST_WORKERS:-}" ] && [ "$workers" -gt 16 ]; then workers=16; fi
work=$(mktemp -d)
queue=
trap 'rm -rf "$work"' EXIT
trap 'if [ -n "$queue" ]; then kill "$queue" 2>/dev/null; wait; fi; rm -rf "$work"; exit 130' INT TERM
start=$(date +%s)

go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}} {{.Dir}}{{end}}' ./... > "$work/packages"
package=0
while read -r pkg dir; do
  package=$((package + 1))
  printf '%s\n' "$dir" > "$work/dir$package"
  go test -c -o "$work/$package.test" "$pkg"
  (cd "$dir" && "$work/$package.test" -test.list '.*') > "$work/list"
  grep -E '^(Test|Example|Fuzz)' "$work/list" | sed "s/^/$package /"
done < "$work/packages" > "$work/tests"
total=$(($(wc -l < "$work/tests")))

cat > "$work/one" <<'EOF'
package=$1 name=$2 out=$work/out.$1.$2
tmp=$(mktemp -d "$work/tmp.XXXXXX")
if (cd "$(cat "$work/dir$package")" && TMPDIR=$tmp "$work/$package.test" -test.run "^$name\$" -test.timeout=10m -test.v < /dev/null) > "$out" 2>&1; then
  seconds=$(sed -n "s/^--- PASS: $name (\(.*\)s)\$/\1/p" "$out")
  rm -rf "$tmp" "$out"
  echo "ok $name ${seconds:-0}"
else
  echo "FAIL $name"
fi
EOF
export work
xargs -P "$workers" -n 2 sh "$work/one" < "$work/tests" > "$work/results" &
queue=$!
wait "$queue" || true
queue=

for out in "$work"/out.*; do
  if [ -e "$out" ]; then cat "$out"; fi
done
echo "slowest tests:"
grep '^ok ' "$work/results" | sort -k3 -rn | head -20 | awk '{ printf "  %6.1fs %s\n", $3, $2 }'
failed=$(grep -c '^FAIL ' "$work/results" || true)
ran=$(($(wc -l < "$work/results")))
if [ "$failed" = 0 ] && [ "$ran" -eq "$total" ]; then
  echo "ok: $total tests on $workers workers in $(($(date +%s) - start))s"
else
  grep '^FAIL ' "$work/results" || true
  echo "FAIL: $failed of $total tests failed, $ran ran"
  exit 1
fi
