#!/bin/sh

newest_transcript() {
  claude_newest=
  for claude_f in "$HOME"/.claude/projects/*/"$1.jsonl"; do
    if [ -f "$claude_f" ] && { [ -z "$claude_newest" ] || [ -n "$(find "$claude_f" -prune -newer "$claude_newest")" ]; }; then claude_newest=$claude_f; fi
  done
  printf '%s\n' "$claude_newest"
}
