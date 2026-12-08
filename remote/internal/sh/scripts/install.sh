#!/bin/sh
version=$1 launcher=$2
unset MAGI_RELEASE_URL
if [ -n "$3" ]; then
  MAGI_RELEASE_URL=$3
  export MAGI_RELEASE_URL
fi
bin=$HOME/.magi/bin
MAGI_VERSION=$version sh -c "$launcher" magi version > /dev/null || exit
work=$(mktemp -d "$bin/.link.XXXXXX") || exit
ln -s "magi-$version" "$work/magi" && mv -f "$work/magi" "$bin/magi"
status=$?
rmdir "$work"
exit "$status"
