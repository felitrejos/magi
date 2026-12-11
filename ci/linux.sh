#!/bin/sh
set -eu
uid=$(id -u)
cache=${MAGI_CI_CACHE:-$HOME/.cache/magi-ci}
mkdir -p "$cache"
setup='git config --global user.email ci@example.com; git config --global user.name ci; git config --global init.defaultBranch main; export GOMODCACHE=/cache/mod GOCACHE=/cache/build GOFLAGS=-buildvcs=false'
if [ $# = 0 ]; then set -- gnu busybox; fi
for job; do
  case $job in
    gnu)
      echo "== GNU"
      docker run --rm -e GOTEST_SHARDS -v "$PWD":/src -v "$cache":/cache -w /src/remote golang:1.27 sh -ec "
        apt-get update -qq >/dev/null && apt-get install -y -qq fish tcsh git-lfs shellcheck sqlite3 >/dev/null
        useradd -m -u $uid ci
        su ci -c 'export PATH=/usr/local/go/bin:\$PATH GOTOOLCHAIN=auto; $setup; shellcheck --severity=style scripts/*.sh internal/*/scripts/*.sh internal/*/*/scripts/*.sh ../ci/*.sh ../mac/release.sh ../plugin/bin/magi && go vet ./... && ../ci/gotest.sh'
      "
      ;;
    busybox)
      echo "== BusyBox"
      docker run --rm -e GOTEST_SHARDS -v "$PWD":/src -v "$cache":/cache -w /src/remote golang:1.27-alpine sh -ec "
        apk add --no-cache git git-lfs curl sqlite >/dev/null
        adduser -D -u $uid ci
        su ci -c 'export PATH=/usr/local/go/bin:\$PATH GOTOOLCHAIN=local; $setup; ../ci/gotest.sh'
      "
      ;;
    *)
      echo "usage: ci/linux.sh [gnu] [busybox]" >&2
      exit 2
      ;;
  esac
done
