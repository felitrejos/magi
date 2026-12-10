#!/bin/sh
claude_watch() {
  claude_tick=$1
  set --
  for claude_file in "$HOME"/.claude/sessions/*.json; do
    claude_pid=${claude_file##*/}
    claude_pid=${claude_pid%.json}
    if kill -0 "$claude_pid" 2>/dev/null; then set -- "$@" "$claude_pid"; fi
  done
  if [ "$*" != "${claude_listed-}" ] || [ $((claude_tick % 15)) -eq 0 ]; then
    claude_listed=$* claude_living=$(alive "$@")
  fi
  claude_pids=
  for claude_pid in $claude_living; do
    claude_entry=
    IFS= read -r claude_entry < "$HOME/.claude/sessions/$claude_pid.json"
    live="${live}claude $claude_entry
"
    claude_pids="$claude_pids $claude_pid"
  done
  roots="$roots$claude_pids"
}
claude_holders() {
  alive "$2"
}
claude_archived() {
  case $1 in *'"bridgeSessionId":null'*) ;; *) return 1 ;; esac
  case $1 in *'"status":"idle"'*) ;; *) return 1 ;; esac
  case $1 in *'"kind":"interactive"'*) ;; *) return 1 ;; esac
  claude_id=${1#*'"sessionId":"'}
  claude_transcript=$(newest_transcript "${claude_id%%'"'*}")
  [ -n "$claude_transcript" ] && tail -c 262144 "$claude_transcript" | awk '
    index($0, "\"parentUuid\":") { last = $0 }
    END { exit !(last ~ /"type":"system","subtype":"informational","content":"Remote Control disconnected[^"]* from another device or app [(]code 4090[)]"/) }'
}
claude_report() {
  printf '%s' "$live" | while IFS= read -r claude_entry; do
    case $claude_entry in claude\ *) if claude_archived "${claude_entry#claude }"; then printf 'archived %s\n' "${claude_entry#claude }"; fi ;; esac
  done
}
claude_places() {
  for claude_pid in $claude_pids; do
    [ -f "$HOME/.magi/rex/$claude_pid" ] || continue
    read -r claude_id claude_block < "$HOME/.magi/rex/$claude_pid"
    claude_entry=
    IFS= read -r claude_entry < "$HOME/.claude/sessions/$claude_pid.json"
    case $claude_entry in *"\"sessionId\":\"$claude_id\""*) printf 'place %s rex %s\n' "$claude_pid" "$claude_block" ;; esac
  done
}
claude_extra() {
  case $live in *'"status":"waiting"'*) live="${live}waiting $("${claude_program-}" agents --json | tr -d '\n')
" ;; esac
}
