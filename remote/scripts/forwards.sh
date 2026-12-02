#!/bin/sh
[ -f "$HOME/.magi/forwards/$1.json" ] || grep -qs "\"$1\"" "$HOME"/.magi/agents/*.json || exit 0
exec "$HOME/.magi/bin/magi" forwards close "$1"
