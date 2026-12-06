#!/bin/sh
codex_dir=${CODEX_HOME:-$HOME/.codex}
codex_line='^[{]"timestamp":"[^"]*",("ordinal":[0-9]+,)?"type":'
codex_context="$codex_line\"turn_context\""
codex_turn="$codex_line\"event_msg\",\"payload\":[{]\"type\":\"(task_started|task_complete|turn_aborted)\""
codex_held() {
  set --
  for codex_lock in "$codex_dir"/thread-writer-locks/*.lock; do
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
    codex_lock=${codex_lock%.lock}
    case $codex_lock in '' | *[!0-9a-f-]*) ;; *) printf '%s\n' "$codex_lock" ;; esac
  done | sort -u
}
codex_rollout() {
  find -H "$codex_dir/sessions" -name "rollout-*-$1.jsonl" 2>/dev/null | head -n 1
}
codex_string() {
  grep -oE "\"$1\":\"([^\"\\\\]|\\\\.)*\"" | head -n 1 | cut -d: -f2-
}
codex_last() {
  printf '%s\n' "$codex_hits" | grep -E "$1" | tail -n 1
}
codex_thread() {
  codex_size=$(($(wc -c < "$2")))
  codex_old=$4
  if [ -n "$codex_old" ] && [ "$codex_size" -ge "$3" ]; then
    codex_hits=$(tail -c +"$(($3 + 1))" "$2" | grep -E "$codex_context|$codex_turn")
  else
    codex_old=
    codex_hits=$(tail -c 262144 "$2" | grep -E "$codex_context|$codex_turn")
    if [ -z "$(codex_last "$codex_context")" ] || [ -z "$(codex_last "$codex_turn")" ]; then
      codex_hits=$(grep -E "$codex_context|$codex_turn" "$2")
    fi
  fi
  codex_cwd=$(codex_last "$codex_context" | codex_string cwd)
  if [ -z "$codex_cwd" ]; then codex_cwd=$(printf '%s\n' "$codex_old" | codex_string cwd); fi
  if [ -z "$codex_cwd" ]; then codex_cwd=$(head -n 1 "$2" | codex_string cwd); fi
  codex_turned=$(codex_last "$codex_turn")
  if [ -n "$codex_turned" ]; then
    codex_at=$(printf '%s\n' "$codex_turned" | codex_string timestamp)
    codex_status=idle
    case $codex_turned in *'"type":"task_started"'*) codex_status=busy ;; esac
  else
    codex_at=$(printf '%s\n' "$codex_old" | codex_string at)
    codex_status=idle
    case $codex_old in *'"status":"busy"'*) codex_status=busy ;; esac
  fi
  codex_name=$(grep -F "\"id\":\"$1\"" "$codex_dir/session_index.jsonl" 2>/dev/null | tail -n 1 | codex_string thread_name)
  codex_json=$(printf '{"id":"%s","cwd":%s,"status":"%s","at":%s,"name":%s}' "$1" "${codex_cwd:-\"\"}" "$codex_status" "${codex_at:-\"\"}" "${codex_name:-\"\"}")
}
codex_find() {
  codex_known=$(codex_held | while read -r codex_id; do
    codex_file=$(printf '%s\n' "${codex_known-}" | while read -r codex_was codex_path; do
      if [ "$codex_was" = "$codex_id" ]; then printf '%s' "$codex_path"; fi
    done)
    if [ ! -f "$codex_file" ]; then codex_file=$(codex_rollout "$codex_id"); fi
    if [ -n "$codex_file" ]; then printf '%s %s\n' "$codex_id" "$codex_file"; fi
  done)
}
codex_changed() {
  codex_now=
  if [ -n "${codex_known-}" ]; then codex_now=$(
    set -- "$codex_dir/session_index.jsonl"
    while read -r _ codex_file; do set -- "$@" "$codex_file"; done <<EOT
$codex_known
EOT
    ls -ln -- "$@" 2>/dev/null
  ); fi
  if [ "$codex_now" = "${codex_seen-}" ]; then return 1; fi
  codex_seen=$codex_now
}
codex_scan() {
  codex_was=${codex_cache-} codex_cache='' codex=''
  while read -r codex_id codex_file; do
    if [ ! -f "$codex_file" ]; then continue; fi
    codex_from=0 codex_before=''
    while read -r codex_was_id codex_was_size codex_was_json; do
      if [ "$codex_was_id" = "$codex_id" ]; then codex_from=$codex_was_size codex_before=$codex_was_json; fi
    done <<EOT
$codex_was
EOT
    codex_thread "$codex_id" "$codex_file" "$codex_from" "$codex_before"
    codex_cache="$codex_cache$codex_id $codex_size $codex_json
"
    codex="${codex}codex $codex_json
"
  done <<EOT
${codex_known-}
EOT
}
codex_watch() {
  if [ $(($1 % 15)) -eq 0 ]; then codex_find; fi
  if codex_changed; then codex_scan; fi
}
codex_live() {
  codex_find
  codex_scan
  printf '%s' "$codex" | sed 's/^codex //'
}
codex_one() {
  codex_file=$(codex_rollout "$1")
  if [ -z "$codex_file" ]; then return; fi
  codex_thread "$1" "$codex_file" 0 ""
  printf '%s\n%s\n' "$codex_file" "$codex_json"
  if codex_held | grep -qx -- "$1"; then echo held; fi
}
