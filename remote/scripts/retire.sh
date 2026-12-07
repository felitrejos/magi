#!/bin/sh
session_id=$1 rex_block=$2 journal=$3 discard=$4
PATH=$HOME/.local/bin:$PATH
record=$HOME/.magi/tabs/$session_id
if [ -f "$record" ]; then
  { read -r tab_session; read -r tab_window; read -r tab_created; } < "$record"
  rm -f "$record" "$record.block"
  printf '%s' "$discard" | rex --autostart=false "do" - --args "{\"op\":\"discard\",\"session\":\"$tab_session\",\"window\":\"$tab_window\",\"created\":$tab_created}"
elif [ -n "$rex_block" ]; then
  rex --autostart=false block close "$rex_block"
fi
rm -f -- "$journal"
