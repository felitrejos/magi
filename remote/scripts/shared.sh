#!/bin/sh
started() {
  if [ -r "/proc/$1/stat" ]; then
    sed 's/.*) //' "/proc/$1/stat" | cut -d ' ' -f 20
  else
    LC_ALL=C TZ=UTC ps -o lstart= -p "$1" 2>/dev/null | tr -s ' ' | sed 's/^ //;s/ $//'
  fi
}

newest_transcript() {
  newest=
  for f in "$HOME"/.claude/projects/*/"$1.jsonl"; do
    if [ -f "$f" ] && { [ -z "$newest" ] || [ -n "$(find "$f" -prune -newer "$newest")" ]; }; then newest=$f; fi
  done
  printf '%s\n' "$newest"
}

alive() {
  if [ -d /proc/self ]; then
    for pid; do
      state=
      { read -r state < "/proc/$pid/stat"; } 2>/dev/null
      case ${state##*') '} in '' | Z*) ;; *) echo "$pid" ;; esac
    done
  elif [ $# -gt 0 ]; then
    ps -o pid= -o stat= -p "$(IFS=,; echo "$*")" 2>/dev/null | while read -r pid state; do
      case $state in Z*) ;; *) echo "$pid" ;; esac
    done
  fi
}
