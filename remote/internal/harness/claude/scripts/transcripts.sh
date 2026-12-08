#!/bin/sh

newest_transcript() {
  newest=
  for f in "$HOME"/.claude/projects/*/"$1.jsonl"; do
    if [ -f "$f" ] && { [ -z "$newest" ] || [ -n "$(find "$f" -prune -newer "$newest")" ]; }; then newest=$f; fi
  done
  printf '%s\n' "$newest"
}

claude_holders() {
  alive "$2"
}
