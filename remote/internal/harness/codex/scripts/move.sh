#!/bin/sh
codex_resuming() {
  resumers "${codex_programs-}|^codex\.js$" " resume $1" | awk -v holding=" $(codex_held | awk '{ printf "%s ", $2 }')" '!index(holding, " " $1 " ")'
}
codex_end_tuis() {
  for codex_pid in $(codex_resuming "$1"); do kill -TERM "$codex_pid" 2>/dev/null; done
  codex_wait "${codex_patience-}" codex_shown "$1"
}
codex_shown() {
  [ -n "$(codex_resuming "$1")" ]
}
codex_wait() {
  codex_until=$(($(date +%s) + $1))
  shift
  while "$@" && [ "$(date +%s)" -le "$codex_until" ]; do sleep 0.2; done
}
codex_measure() {
  codex_size=$(wc -c < "$1") || return
  codex_size=$((codex_size))
}
codex_taken() {
  [ -n "$(codex_holders "$1")" ]
}
codex_several() {
  [ "$(codex_holders "$1" | wc -l)" -gt 1 ]
}
codex_settled() {
  codex_wait 2 codex_several "$1"
  codex_pids=$(codex_holders "$1")
  if [ -z "$codex_pids" ]; then return; fi
  # shellcheck disable=SC2086
  codex_holder_of $codex_pids
  case $codex_pids in *"
"*) if [ "${codex_holder-}" != daemon ]; then exit 24; fi ;; esac
}
codex_free() {
  if codex_taken "$1"; then exit 10; fi
}
codex_others() {
  codex_held | (
    while read -r codex_other codex_other_pid; do
      if [ "$codex_other_pid" != "$1" ] || [ "$codex_other" = "$2" ]; then continue; fi
      codex_other_file=$(codex_located "$(codex_rollout "$codex_other")")
      if [ -z "$codex_other_file" ]; then exit 23; fi
      case $(head -n 1 "$codex_other_file" | codex_string thread_source) in '' | '"user"') exit 23 ;; esac
      if ! codex_measure "$codex_other_file"; then continue; fi
      codex_last_turn "$codex_other_file" "$codex_size"
      case $codex_hit in *'"type":"task_started"'*) exit 10 ;; esac
    done
  )
}
codex_refuse() {
  case ${codex_holder-} in
    app) exit 11 ;;
    other) exit 19 ;;
    tui-outside-rex) exit 20 ;;
  esac
}
codex_last_turn() {
  codex_skip=$(($2 > 262144 ? $2 - 262144 : 0))
  codex_hit=$(tail -c +"$((codex_skip + 1))" "$1" | head -c "$(($2 - codex_skip))" | codex_events 'task_started|task_complete|turn_aborted' | tail -n 1)
  if [ -z "$codex_hit" ] && [ "$codex_skip" -gt 0 ]; then
    codex_hit=$(head -c "$2" "$1" | codex_events 'task_started|task_complete|turn_aborted' | tail -n 1)
  fi
}
codex_holds() {
  codex_holders "$2" | grep -qx "$1"
}
codex_alive() {
  [ -n "$(alive "$1")" ]
}
codex_turned() {
  [ -n "$(tail -c +"$(($2 + 1))" "$1" | codex_events "${3:-task_started}")" ]
}
codex_rex() {
  codex_rex_pid=$1 codex_rex_id=$2
  shift 2
  codex_out=$(rex --autostart=false --timeout=5s "$@" 2>&1) && return
  codex_rex_exit=$?
  if codex_holds "$codex_rex_pid" "$codex_rex_id"; then
    printf '%s\n' "$codex_out" >&2
    if [ "$codex_rex_exit" = "${codex_rex_missing-}" ]; then exit 20; fi
    exit 22
  fi
  return 1
}
codex_in_front() {
  codex_front=$(printf '%s\n' "$2" | sed -n 's/.*"foreground": *{[^{}]*"pid": *\([0-9]*\).*/\1/p')
  [ -n "$codex_front" ] && [ "$codex_front" = "$(pgid_of "$1")" ]
}
codex_editing() {
  codex_term=$(stdin_of "$1")
  for codex_child in $(children_of "$1"); do
    if [ "$(stdin_of "$codex_child")" = "$codex_term" ]; then return; fi
  done
  return 1
}
codex_presses() {
  for codex_mark in "$HOME"/.magi/codex-quit/*; do
    if [ -s "$codex_mark" ] && same "${codex_mark##*/}" "$(head -n 1 "$codex_mark")"; then continue; fi
    rm -f "$codex_mark"
  done
  codex_mark=$HOME/.magi/codex-quit/$1
}
codex_pressed_enough() {
  [ -f "$codex_mark" ] && [ "$(wc -l < "$codex_mark")" -gt 5 ]
}
codex_marked() {
  if [ -f "$codex_mark" ]; then return; fi
  codex_start=$(started "$1")
  if [ -z "$codex_start" ]; then return 1; fi
  mkdir -p "${codex_mark%/*}" && printf '%s\n' "$codex_start" > "$codex_mark" || exit
}
codex_quit() {
  codex_presses "$1"
  codex_pressed=0
  while codex_holds "$1" "$2"; do
    if codex_pressed_enough; then exit 21; fi
    codex_others "$1" "$2" || exit
    if [ -n "${4-}" ] && codex_turned "$4" "$5"; then
      if [ "$codex_pressed" -gt 0 ] && codex_turned "$4" "$5" turn_aborted; then exit 12; fi
      exit 10
    fi
    if codex_editing "$1"; then exit 25; fi
    codex_marked "$1" || break
    codex_rex "$1" "$2" block call -b "$3" process || break
    if ! codex_in_front "$1" "$codex_out"; then
      if codex_holds "$1" "$2"; then exit 20; fi
      break
    fi
    echo ctrl+c >> "$codex_mark" || exit
    codex_rex "$1" "$2" block send-key -b "$3" ctrl+c || break
    codex_pressed=$((codex_pressed + 1))
    codex_wait "${codex_patience-}" codex_holds "$1" "$2"
  done
  if [ "$codex_pressed" -gt 0 ]; then codex_wait "${codex_patience-}" codex_alive "$1"; fi
}
codex_stop() {
  codex_settled "$2"
  if [ -z "$codex_pids" ]; then return; fi
  codex_refuse
  codex_file=$(codex_located "$(codex_rollout "$2")")
  codex_measure "$codex_file" || exit
  codex_last_turn "$codex_file" "$codex_size"
  case $codex_hit in *'"type":"task_started"'*) exit 10 ;; esac
  if [ "${codex_holder-}" = tui ]; then
    codex_quit "${codex_holder_pid-}" "$2" "${codex_block-}" "$codex_file" "$codex_size"
    echo stopped
    if codex_turned "$codex_file" "$codex_size"; then
      codex_measure "$codex_file" || exit
      codex_last_turn "$codex_file" "$codex_size"
      case $codex_hit in *'"type":"task_complete"'*) ;; *) exit 18 ;; esac
    fi
    return
  fi
  codex_why=$("$1" archive "$2" 2>&1 > /dev/null) || codex_failed=1
  if [ -n "${codex_failed-}" ]; then
    codex_wait $((${codex_patience-} * 2)) codex_taken "$2"
    if codex_taken "$2"; then
      printf '%s\n' "$codex_why" >&2
      exit 16
    fi
  fi
  codex_file=$(codex_located "$codex_file")
  case $codex_file in */archived_sessions/*)
    if codex_turned "$codex_file" "$codex_size"; then
      if ! codex_why=$("$1" unarchive "$2" 2>&1 > /dev/null); then
        echo stopped
        printf '%s\n' "$codex_why" >&2
        exit 14
      fi
      exit 12
    fi
    ;;
  esac
  codex_end_tuis "$2"
  echo stopped
  if [ -n "${codex_failed-}" ]; then
    printf '%s\n' "$codex_why" >&2
    exit 13
  fi
}
codex_end() {
  codex_program=$1
  shift
  while [ $# -gt 1 ]; do
    codex_id=$1 codex_listed=$2
    shift 2
    codex_settled "$codex_id"
    if [ -n "$codex_pids" ]; then
      if [ "${codex_holder_pid-}" != "$codex_listed" ]; then continue; fi
      codex_refuse
      if [ "${codex_holder-}" = tui ]; then
        codex_quit "${codex_holder_pid-}" "$codex_id" "${codex_block-}"
      else
        "$codex_program" archive "$codex_id" > /dev/null || exit 1
      fi
    fi
    codex_end_tuis "$codex_id"
  done
}
codex_running() {
  if codex_taken "$1" || codex_shown "$1"; then exit 10; fi
}
codex_copy_of() {
  for codex_zst in "$(codex_live_path "$1").zst" "$(codex_archived_path "$1").zst"; do
    if [ -f "$codex_zst" ]; then exit 17; fi
  done
  codex_live_path "$1"
  codex_file=$(codex_located "$1")
  if [ -n "$codex_file" ]; then cksum < "$codex_file"; fi
}
codex_check() {
  codex_free "$1"
  codex_target=${3:-$(codex_live_path "$2")}
  printf '%s\n' "$codex_target"
  if [ -f "$codex_target" ]; then cksum < "$codex_target"; fi
}
codex_prefix() {
  head -c "$2" "$(codex_located "$1")" | cksum
}
codex_send() {
  codex_file=$(codex_located "$1")
  codex_measure "$codex_file" || exit
  if [ -n "$(head -c "$codex_size" "$codex_file" | tail -c 1 | tr -d '\n')" ]; then
    codex_size=$((codex_size - $(head -c "$codex_size" "$codex_file" | tail -n 1 | wc -c)))
  fi
  echo "$codex_size"
  head -c "$codex_size" "$codex_file"
}
codex_receive() {
  umask 077
  read -r codex_want || exit
  mkdir -p "${3%/*}" || exit
  codex_part=${3%/*}/.magi-$$
  trap 'rm -f "$codex_part"' EXIT
  head -c "$codex_want" > "$codex_part" || exit
  codex_measure "$codex_part" || exit
  if [ "$codex_size" -ne "$codex_want" ]; then
    echo "the history arrived cut short" >&2
    exit 1
  fi
  codex_free "$2"
  mv -f "$codex_part" "$3" || exit
  case $3 in */archived_sessions/*) "$1" -c analytics.enabled=false unarchive "$2" > /dev/null || exit ;; esac
  echo "$codex_size"
}
codex_retire() {
  if [ "$4" -gt 0 ] && codex_taken "$2"; then exit 15; fi
  codex_file=$(codex_located "$3")
  case $codex_file in '' | */archived_sessions/*) return ;; esac
  if [ "$4" -gt 0 ] && [ "$(tail -c +"$(($4 + 1))" "$codex_file" | wc -l)" -gt 0 ]; then exit 15; fi
  "$1" archive "$2" > /dev/null
}
codex_unretire() {
  if [ -f "$(codex_live_path "$3")" ] || [ ! -f "$(codex_archived_path "$3")" ]; then return; fi
  "$1" unarchive "$2" > /dev/null
}
codex_server_version() {
  if codex_server=$("$1" app-server daemon version 2>&1); then
    printf '%s\n' "$codex_server"
    return
  fi
  case $codex_server in
    *'failed to connect to '*) ;;
    *) printf '%s\n' "$codex_server" >&2; return 1 ;;
  esac
}
codex_turns() {
  codex_file=$(codex_located "$1")
  if [ -z "$codex_file" ]; then
    echo 0
    return
  fi
  codex_events 'user_message|item_completed' < "$codex_file" | grep -E '"type":"user_message"|"item":[{]"type":"UserMessage"' | grep -cvF -e "$2" || true
}
codex_root() {
  codex_common=$(git -C "$1" rev-parse --path-format=absolute --git-common-dir 2> /dev/null)
  case $codex_common in */.git) codex_top=${codex_common%/.git} ;; *) codex_top=$1 ;; esac
  (cd -- "$codex_top" 2> /dev/null && pwd -P) || printf '%s\n' "$codex_top"
}
