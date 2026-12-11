#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
scripts=$(git ls-files --cached --others --exclude-standard '*.sh')
if [ -z "$scripts" ]; then
  echo "found no shell scripts to check" >&2
  exit 1
fi
# shellcheck disable=SC2086
shellcheck --severity=style $scripts plugin/bin/magi
cd remote
unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
  echo "not gofmt'd: $unformatted" >&2
  exit 1
fi
tools=$(mktemp -d)
trap 'rm -rf "$tools"' EXIT
GOBIN=$tools go install honnef.co/go/tools/cmd/staticcheck@v0.8.2
GOBIN=$tools go install golang.org/x/vuln/cmd/govulncheck@v1.9.0
for os in linux darwin; do
  for tags in '' contract; do
    GOOS=$os go vet -tags "$tags" ./...
    GOOS=$os "$tools/staticcheck" -tags "$tags" ./...
  done
  GOOS=$os "$tools/govulncheck" ./...
done
