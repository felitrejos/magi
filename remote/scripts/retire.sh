#!/bin/sh
pid=$1 transcript=$2 host=$3 session_id=$4 rex_block=$5 journal=$6 delay=$7 discard=$8
PATH=$HOME/.local/bin:$PATH
if [ -n "$pid" ]; then
  sleep "$delay"
  kill -TERM "$pid" 2>/dev/null
  i=0
  while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 300 ]; do sleep 0.2; i=$((i + 1)); done
  if kill -0 "$pid" 2>/dev/null; then kill -KILL "$pid"; fi
fi
mv -- "$transcript" "$transcript.handed-off-to-$host" || exit
record=$HOME/.magi/tabs/$session_id
if [ -f "$record" ]; then
  { read -r tab_session; read -r tab_window; read -r tab_created; } < "$record"
  rm -f "$record"
  [ "$tab_created" = true ] || tab_created=false
  printf '%s' "$discard" | rex --autostart=false "do" - --args "{\"op\":\"discard\",\"session\":\"$tab_session\",\"window\":\"$tab_window\",\"created\":$tab_created}"
elif [ -n "$rex_block" ]; then
  rex --autostart=false block close "$rex_block"
fi
rm -f -- "$journal"
