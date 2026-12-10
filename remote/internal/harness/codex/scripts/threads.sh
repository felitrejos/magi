#!/bin/sh
codex_dir=${CODEX_HOME:-$HOME/.codex}
codex_index=$codex_dir/session_index.jsonl
codex_tab='	'
codex_line='^[{]"timestamp":"[^"]*",("ordinal":[0-9]+,)?"type":'
codex_context="$codex_line\"turn_context\""
codex_turn="$codex_line\"event_msg\",\"payload\":[{]\"type\":\"(task_started|task_complete|turn_aborted)\""
codex_started="$codex_line\"event_msg\",\"payload\":[{]\"type\":\"task_started\""
codex_held() {
  set --
  for codex_lock in "$codex_dir"/thread-writer-locks/*.lock; do
    if [ -f "$codex_lock" ]; then set -- "$@" "$codex_lock"; fi
  done
  if [ $# -eq 0 ]; then return; fi
  if [ -r /proc/locks ]; then
    stat -c '%i %n' -- "$@" | awk '
      NR == FNR { inode = $1; sub(/^ *[0-9]+ /, ""); file[inode] = $0; next }
      $2 != "->" { n = split($6, at, ":"); if (at[n] in file) print $5, file[at[n]] }' - /proc/locks
  else
    lsof -F pn -- "$@" 2>/dev/null | awk '/^p/ { pid = substr($0, 2) } /^n/ { print pid, substr($0, 2) }'
  fi | while read -r codex_pid codex_lock; do
    codex_lock=${codex_lock##*/}
    codex_lock=${codex_lock%.lock}
    case $codex_lock in '' | *[!0-9a-f-]*) ;; *) printf '%s %s\n' "$codex_lock" "$codex_pid" ;; esac
  done | sort -u
}
codex_holders() {
  codex_held | awk -v id="$1" '$1 == id { print $2 }'
}
codex_daemon() {
  codex_args=$(args_of "$1")
  case $codex_args in *--managed-daemon*) ;; *) return 1 ;; esac
  case $codex_args in *' app-server '*) ;; *) return 1 ;; esac
}
codex_programs='^codex(-(x86_64|aarch64)-.*)?$'
codex_tui() {
  printf '%s\n' "$1" | awk -v programs="$codex_programs" '{
    program = $1
    sub(/.*\//, "", program)
    if (program !~ programs) exit 1
    for (i = 2; i <= NF; i++) {
      if ($i == "--") exit 0
      if ($i ~ /^-/) {
        if ($i ~ /^(-[imspCca]|--(image|model|local-provider|profile|sandbox|cd|add-dir|config|enable|disable|remote|remote-auth-token-env|ask-for-approval|env))$/) i++
        continue
      }
      exit ($i ~ /^(tcp-tunnel|exec|e|review|login|git-credential|logout|mcp|plugin|app-server|remote-control|app|completion|update|doctor|sandbox|debug|execpolicy|apply|a|queue|archive|delete|migrate-rollouts|migrate-nfs-db|unarchive|cloud|cloud-tasks|responses-api-proxy|exec-server|features)$/)
    }
  }'
}
codex_block_of() {
  codex_block=$(env_of "$1" REX_BLOCK)
  case ${codex_block#block:} in "$codex_block" | '' | *[!0-9a-f-]*) codex_block= ;; esac
}
codex_holder_of() {
  codex_holder=daemon codex_holder_pid=0 codex_block=
  for codex_pid; do
    if codex_daemon "$codex_pid"; then return; fi
  done
  codex_holder=
  for codex_pid; do
    codex_args=$(args_of "$codex_pid")
    case $codex_args in *.app/*)
      codex_bundle=$(plutil -extract CFBundleIdentifier raw "${codex_args%%.app/*}.app/Contents/Info.plist" 2>/dev/null)
      if [ "$codex_bundle" = com.openai.codex ]; then codex_holder=app codex_holder_pid=0 codex_block=; return; fi
      ;;
    esac
    if [ -z "$codex_args" ] || ! codex_tui "$codex_args"; then
      codex_holder=other codex_holder_pid=0 codex_block=
      return
    fi
    if [ "$codex_holder_pid" = 0 ]; then
      codex_holder_pid=$codex_pid
      codex_block_of "$codex_pid"
      codex_holder=tui
      if [ -z "$codex_block" ]; then codex_holder=tui-outside-rex; fi
    fi
  done
}
codex_rollout() {
  find -H "$codex_dir/sessions" \( -name "rollout-*-$1.jsonl" -o -name "rollout-*-$1.jsonl.zst" \) 2>/dev/null | sort | head -n 1
}
codex_events() {
  grep -E "$codex_line\"event_msg\",\"payload\":[{]\"type\":\"($1)\""
}
codex_live_path() {
  codex_day=$(printf '%s\n' "${1##*/}" | sed -n 's/^rollout-\([0-9][0-9]*\)-\([0-9][0-9]*\)-\([0-9][0-9]*\)T.*/\1\/\2\/\3/p')
  printf '%s/sessions/%s/%s\n' "$codex_dir" "$codex_day" "${1##*/}"
}
codex_archived_path() {
  printf '%s/archived_sessions/%s\n' "$codex_dir" "${1##*/}"
}
codex_located() {
  for codex_at in "$(codex_live_path "$1")" "$(codex_archived_path "$1")"; do
    if [ -f "$codex_at" ]; then
      printf '%s\n' "$codex_at"
      return
    fi
  done
}
codex_about() {
  codex_files=$(find -H "$codex_dir/sessions" -name "rollout-*-$1[._]*" 2>/dev/null | sed 's/[.]zst$//' | sort -u | wc -l)
  case $2 in
  *.zst) codex_about="\"compressed\":true,\"files\":${codex_files##* }" ;;
  *)
    codex_head=$(head -n 1 "$2")
    codex_by=$(printf '%s\n' "$codex_head" | codex_string originator)
    codex_source=$(printf '%s\n' "$codex_head" | codex_string thread_source)
    codex_kind=$(printf '%s\n' "$codex_head" | codex_string source)
    codex_by=${codex_by:-'""'} codex_source=${codex_source:-'""'} codex_kind=${codex_kind:-'""'}
    codex_about="\"originator\":$codex_by,\"source\":$codex_kind,\"thread_source\":$codex_source,\"files\":${codex_files##* }"
    case $codex_head in *'"history_base":{'*) codex_about="$codex_about,\"forked\":true" ;; esac
    ;;
  esac
}
codex_string() {
  grep -oE "\"$1\":\"([^\"\\\\]|\\\\.)*\"" | head -n 1 | cut -d: -f2-
}
codex_last() {
  printf '%s\n' "$codex_hits" | grep -E "$1" | tail -n 1
}
codex_read() {
  if [ "$2" -gt 0 ]; then
    codex_hits=$(tail -c +"$(($2 + 1))" "$1" | grep -E "$codex_context|$codex_turn")
    return
  fi
  codex_hits=$(tail -c 262144 "$1" | grep -E "$codex_context|$codex_turn")
  if [ -z "$(codex_last "$codex_context")" ] || [ -z "$(codex_last "$codex_started")" ]; then
    codex_hits=$(grep -E "$codex_context|$codex_turn" "$1")
  fi
}
codex_thread() {
  if [ "${3:-0}" -lt "$codex_from" ]; then codex_from=0; fi
  if [ "$codex_from" -eq 0 ]; then
    codex_cwd='""' codex_status=idle codex_at='""' codex_turn_at='""' codex_name=
    codex_about "$1" "$2"
  fi
  if [ "$3" != "$codex_from" ] && [ "${2%.zst}" = "$2" ]; then
    codex_read "$2" "$codex_from"
    codex_hit=$(codex_last "$codex_context" | codex_string cwd)
    if [ -n "$codex_hit" ]; then codex_cwd=$codex_hit; fi
    if [ "$codex_cwd" = '""' ]; then codex_cwd=$(head -n 1 "$2" | codex_string cwd); fi
    codex_hit=$(codex_last "$codex_started" | codex_string timestamp)
    if [ -n "$codex_hit" ]; then codex_turn_at=$codex_hit; fi
    codex_hit=$(codex_last "$codex_turn")
    if [ -n "$codex_hit" ]; then
      codex_at=$(printf '%s\n' "$codex_hit" | codex_string timestamp)
      codex_status=idle
      case $codex_hit in
        *'"type":"task_started"'*) codex_status=busy ;;
        *'"type":"turn_aborted"'*) codex_status=interrupted ;;
      esac
    fi
    if [ "${3:-0}" -gt 0 ] && [ -z "$(dd if="$2" bs=1 skip=$(($3 - 1)) count=1 2>/dev/null)" ]; then codex_from=$3; fi
  fi
  if [ -z "$codex_name" ]; then
    codex_name=$(grep -F "\"id\":\"$1\"" "$codex_index" 2>/dev/null | tail -n 1 | codex_string thread_name)
  fi
  codex_cwd=${codex_cwd:-'""'} codex_at=${codex_at:-'""'} codex_turn_at=${codex_turn_at:-'""'} codex_name=${codex_name:-'""'}
  case $codex_status in
    interrupted) codex_state='"status":"idle","interrupted":true' ;;
    *) codex_state="\"status\":\"$codex_status\"" ;;
  esac
  codex_json="{\"id\":\"$1\",\"cwd\":$codex_cwd,$codex_state,\"at\":$codex_at,\"turnAt\":$codex_turn_at,\"name\":$codex_name,\"holder\":\"${codex_holder-}\",\"pid\":${codex_holder_pid:-0},$codex_about}"
}
codex_find() {
  codex_locks=$(codex_held)
  codex_known=$(printf '%s\n' "$codex_locks" | cut -d ' ' -f 1 | uniq | while read -r codex_id; do
    if [ -z "$codex_id" ]; then continue; fi
    codex_file=$(printf '%s\n' "${codex_known-}" | while read -r codex_was _ _ _ codex_path; do
      if [ "$codex_was" = "$codex_id" ]; then printf '%s' "$codex_path"; fi
    done)
    if [ ! -f "$codex_file" ]; then codex_file=$(codex_rollout "$codex_id"); fi
    # shellcheck disable=SC2046
    codex_holder_of $(printf '%s\n' "$codex_locks" | awk -v id="$codex_id" '$1 == id { print $2 }')
    if [ -n "$codex_file" ]; then printf '%s %s %s %s %s\n' "$codex_id" "$codex_holder" "$codex_holder_pid" "${codex_block:--}" "$codex_file"; fi
  done)
  # shellcheck disable=SC2034
  codex_own=$(printf '%s\n' "$codex_known" | awk '$2 ~ /^tui/ && !seen[$3]++ { printf " %s", $3 }')
}
codex_changed() {
  codex_now=
  if [ -n "${codex_known-}" ]; then codex_now=$(
    set -- "$codex_index"
    while read -r _ _ _ _ codex_file; do set -- "$@" "$codex_file"; done <<EOT
$codex_known
EOT
    printf '%s\n' "$codex_known"
    LC_ALL=C ls -ln -- "$@" 2>/dev/null
  ); fi
  if [ "$codex_now" = "${codex_seen-}" ]; then return 1; fi
  codex_seen=$codex_now
}
codex_size_of() {
  codex_size=
  while read -r _ _ _ _ codex_bytes _ _ _ codex_path; do
    case $codex_path in */"${1##*/}") codex_size=$codex_bytes ;; esac
  done <<EOT
${codex_seen-}
EOT
}
codex_scan() {
  codex_old=${codex_cache-} codex_cache='' codex=''
  codex_size_of "$codex_index"
  codex_renamed=
  if [ "$codex_size" != "${codex_indexed-}" ]; then codex_renamed=1 codex_indexed=$codex_size; fi
  while read -r codex_id codex_holder codex_holder_pid _ codex_file; do
    codex_size_of "$codex_file"
    if [ -z "$codex_size" ]; then continue; fi
    codex_from=0
    while IFS=$codex_tab read -r codex_was_id codex_was_from codex_was_cwd codex_was_status codex_was_at codex_was_turn_at codex_was_about codex_was_name; do
      if [ "$codex_was_id" = "$codex_id" ]; then
        codex_from=$codex_was_from codex_cwd=$codex_was_cwd codex_status=$codex_was_status codex_at=$codex_was_at codex_turn_at=$codex_was_turn_at codex_about=$codex_was_about codex_name=$codex_was_name
      fi
    done <<EOT
$codex_old
EOT
    if [ -n "$codex_renamed" ]; then codex_name=; fi
    codex_thread "$codex_id" "$codex_file" "$codex_size"
    codex_cache="$codex_cache$codex_id$codex_tab$codex_from$codex_tab$codex_cwd$codex_tab$codex_status$codex_tab$codex_at$codex_tab$codex_turn_at$codex_tab$codex_about$codex_tab$codex_name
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
  live="$live${codex-}" roots="$roots${codex_own-}"
}
codex_report() { :; }
codex_places() {
  printf '%s\n' "${codex_known-}" | while read -r _ codex_holder codex_pid codex_block _; do
    if [ "$codex_holder" = tui ]; then printf 'place %s rex %s\n' "$codex_pid" "$codex_block"; fi
  done
  printf '%s\n' "${codex_known-}" | while read -r codex_id _; do
    if [ ! -f "$HOME/.magi/tabs/$codex_id" ] || [ ! -f "$HOME/.magi/tabs/$codex_id.block" ]; then continue; fi
    { read -r codex_tab_session && read -r codex_tab_window; } < "$HOME/.magi/tabs/$codex_id"
    read -r codex_block_session codex_block_window codex_block < "$HOME/.magi/tabs/$codex_id.block"
    if [ "$codex_block_session $codex_block_window" = "$codex_tab_session $codex_tab_window" ] && [ -n "$codex_block" ]; then printf 'place %s rex %s\n' "$codex_id" "$codex_block"; fi
  done
}
codex_extra() { :; }
codex_live() {
  codex_find
  codex_changed || :
  codex_scan
  printf '%s' "$codex" | sed 's/^codex //'
}
codex_one() {
  codex_file=$(codex_rollout "$1")
  if [ -z "$codex_file" ]; then return; fi
  codex_from=0 codex_holder='' codex_holder_pid=0
  codex_pids=$(codex_holders "$1")
  # shellcheck disable=SC2086
  if [ -n "$codex_pids" ]; then codex_holder_of $codex_pids; fi
  codex_thread "$1" "$codex_file" ""
  printf '%s\n%s\n' "$codex_file" "$codex_json"
  if [ -n "$codex_pids" ]; then echo held; fi
}
