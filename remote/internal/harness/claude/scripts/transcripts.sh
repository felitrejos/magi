#!/bin/sh
claude_registered() {
  for claude_pid in $(alive "$@"); do
    claude_entry=
    IFS= read -r claude_entry < "$HOME/.claude/sessions/$claude_pid.json"
    claude_start=
    case $claude_entry in *'"procStart":'*) claude_start=${claude_entry#*'"procStart":'} claude_start=${claude_start#'"'} claude_start=${claude_start%%[\",\}]*} ;; esac
    if [ -n "$claude_entry" ] && same "$claude_pid" "$claude_start"; then echo "$claude_pid"; fi
  done
}

newest_transcript() {
  claude_newest=
  for claude_f in "$HOME"/.claude/projects/*/"$1.jsonl"; do
    if [ -f "$claude_f" ] && { [ -z "$claude_newest" ] || [ -n "$(find "$claude_f" -prune -newer "$claude_newest")" ]; }; then claude_newest=$claude_f; fi
  done
  printf '%s\n' "$claude_newest"
}
