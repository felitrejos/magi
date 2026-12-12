#!/bin/sh
name=$1 copies=$2
shift 2
agents=
while [ $# -gt 1 ]; do
  agents="$agents $1"
  eval "$1_program=\$2"
  shift 2
done
PATH=$HOME/.local/bin:$PATH
wanted=$HOME/.magi/wanted
if [ -n "$name" ]; then
  mkdir -p "$HOME/.magi/watchers" "$wanted"
  find "$HOME/.magi/watchers" -type f -mtime +6 -exec rm -f {} \;
  printf '%s\n' "$copies" > "$HOME/.magi/.watcher-$name" && mv -f "$HOME/.magi/.watcher-$name" "$HOME/.magi/watchers/$name"
  ps -A -o pid= -o ppid= -o args= | loop="set -- \\047$name\\047 " awk '
    index($0, ENVIRON["loop"]) && index($0, ".magi/watchers") { parent[$1] = $2 }
    END { for (p in parent) { top = p; while (parent[top] in parent) top = parent[top]; if (parent[top] == 1) print p } }' | while read -r pid; do kill "$pid"; done
fi
tick=0 registry=- placed=''
while :; do
  if [ -n "$name" ]; then
    touch "$HOME/.magi/watchers/$name"
    for f in "$wanted"/*.json; do
      [ -f "$f" ] || continue
      grep -qF "\"to\":\"$name\"" "$f" || continue
      id=${f##*/}
      id=${id%.json}
      agent=$(sed -n 's/.*"harness":"\([a-z]*\)".*/\1/p' "$f")
      command -v "${agent:=claude}_holders" >/dev/null || continue
      held=$("${agent}_holders" "$id" "$(sed -n 's/.*"pid":\([0-9]*\).*/\1/p' "$f")")
      if [ -n "$held" ]; then
        printf '%s\n' "$id"
      else
        rm -f "$f"
      fi
    done
  fi
  live='' roots=''
  for agent in $agents; do "${agent}_watch" "$tick"; done
  if [ "$live" != "$registry" ] || [ $((tick % 15)) -eq 0 ]; then
    for agent in $agents; do if command -v "${agent}_report" >/dev/null; then "${agent}_report"; fi; done
    found=$(
      for agent in $agents; do if command -v "${agent}_places" >/dev/null; then "${agent}_places"; fi; done
      places "$roots"
    )
    if [ "$live$found" != "$registry$placed" ]; then
      registry=$live placed=$found
      for agent in $agents; do if command -v "${agent}_extra" >/dev/null; then "${agent}_extra"; fi; done
      if [ -n "$found" ]; then live="$live$found
"; fi
      printf '%s' "$live"
      echo sessions
    fi
  fi
  if [ $((tick % 15)) -eq 0 ]; then stats "$roots"; fi
  tick=$((tick + 1))
  sleep 2
done
