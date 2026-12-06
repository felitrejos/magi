#!/bin/sh
codex_home() {
  printf '%s' "${CODEX_HOME:-$HOME/.codex}"
}
codex_held() {
  set --
  for codex_lock in "$(codex_home)"/thread-writer-locks/*.lock; do
    if [ -f "$codex_lock" ]; then set -- "$@" "$codex_lock"; fi
  done
  if [ $# -eq 0 ]; then return; fi
  if [ -r /proc/locks ]; then
    stat -c '%i %n' -- "$@" | awk '
      NR == FNR { inode = $1; sub(/^ *[0-9]+ /, ""); file[inode] = $0; next }
      $2 != "->" { n = split($6, at, ":"); if (at[n] in file) print file[at[n]] }' - /proc/locks
  else
    lsof -F n -- "$@" 2>/dev/null | sed -n 's/^n//p'
  fi | while read -r codex_lock; do
    codex_lock=${codex_lock##*/}
    printf '%s\n' "${codex_lock%.lock}"
  done | sort -u
}
codex_rollout() {
  find "$(codex_home)/sessions" -name "rollout-*-$1.jsonl" 2>/dev/null | head -n 1
}
codex_string() {
  grep -o "\"$1\":\"\\([^\"\\\\]\\|\\\\.\\)*\"" | head -n 1 | cut -d: -f2-
}
codex_thread() {
  codex_cwd=$(grep -F '"type":"turn_context"' "$2" | tail -n 1 | codex_string cwd)
  if [ -z "$codex_cwd" ]; then codex_cwd=$(head -n 1 "$2" | codex_string cwd); fi
  codex_turn=$(grep -E '"type":"(task_started|task_complete|turn_aborted)"' "$2" | tail -n 1)
  codex_at=$(printf '%s\n' "$codex_turn" | codex_string timestamp)
  codex_status=idle
  case $codex_turn in *'"type":"task_started"'*) codex_status=busy ;; esac
  codex_name=$(grep -F "\"id\":\"$1\"" "$(codex_home)/session_index.jsonl" 2>/dev/null | tail -n 1 | codex_string thread_name)
  printf '{"id":"%s","cwd":%s,"status":"%s","at":%s,"name":%s}\n' "$1" "${codex_cwd:-\"\"}" "$codex_status" "${codex_at:-\"\"}" "${codex_name:-\"\"}"
}
codex_find() {
  codex_known=$(codex_held | while read -r codex_id; do
    codex_file=$(codex_rollout "$codex_id")
    if [ -n "$codex_file" ]; then printf '%s %s\n' "$codex_id" "$codex_file"; fi
  done)
}
codex_read() {
  printf '%s\n' "$codex_known" | while read -r codex_id codex_file; do
    if [ -n "$codex_file" ]; then codex_thread "$codex_id" "$codex_file"; fi
  done
}
codex_changed() {
  codex_now=$(printf '%s\n' "$codex_known" | while read -r _ codex_file; do
    if [ -n "$codex_file" ]; then ls -ln "$codex_file" 2>/dev/null; fi
  done)
  if [ "$codex_now" = "${codex_seen-}" ]; then return 1; fi
  codex_seen=$codex_now
}
codex_live() {
  codex_find
  codex_read
}
