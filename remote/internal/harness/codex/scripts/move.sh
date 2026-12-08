#!/bin/sh
codex_daemon() {
  codex_args=$(args_of "$1")
  case $codex_args in *--managed-daemon*) ;; *) return 1 ;; esac
  case $codex_args in *' app-server '*) ;; *) return 1 ;; esac
}
codex_holders() {
  codex_held | awk -v id="$1" '$1 == id { print $2 }'
}
codex_resuming() {
  processes | codex_id=" resume $1" awk '{
    program = $2
    if (program ~ /(^|\/)(sh|bash|dash|zsh|node)$/) program = $3
    sub(/.*\//, "", program)
    if ((program == "codex" || program == "codex.js") && index($0, ENVIRON["codex_id"])) print $1
  }'
}
codex_end_tuis() {
  for codex_pid in $(codex_resuming "$1"); do kill -TERM "$codex_pid" 2>/dev/null; done
  codex_waited=0
  while [ -n "$(codex_resuming "$1")" ] && [ "$codex_waited" -lt 25 ]; do
    sleep 0.2
    codex_waited=$((codex_waited + 1))
  done
}
codex_measure() {
  codex_size=$(wc -c < "$1") || return
  codex_size=$((codex_size))
}
codex_free() {
  if [ -n "$(codex_holders "$1")" ]; then exit 10; fi
}
codex_last_turn() {
  codex_skip=$(($2 > 262144 ? $2 - 262144 : 0))
  codex_hit=$(tail -c +"$((codex_skip + 1))" "$1" | head -c "$(($2 - codex_skip))" | codex_events 'task_started|task_complete|turn_aborted' | tail -n 1)
  if [ -z "$codex_hit" ] && [ "$codex_skip" -gt 0 ]; then
    codex_hit=$(head -c "$2" "$1" | codex_events 'task_started|task_complete|turn_aborted' | tail -n 1)
  fi
}
codex_stop() {
  codex_pids=$(codex_holders "$2")
  if [ -z "$codex_pids" ]; then return; fi
  for codex_pid in $codex_pids; do
    if ! codex_daemon "$codex_pid"; then
      echo "$codex_pid"
      exit 11
    fi
  done
  codex_file=$(codex_located "$(codex_rollout "$2")")
  codex_measure "$codex_file" || exit
  codex_last_turn "$codex_file" "$codex_size"
  case $codex_hit in *'"type":"task_started"'*) exit 10 ;; esac
  codex_why=$("$1" archive "$2" 2>&1 > /dev/null) || codex_failed=1
  if [ -n "${codex_failed-}" ]; then
    codex_waited=0
    while [ -n "$(codex_holders "$2")" ]; do
      if [ "$codex_waited" -ge 50 ]; then
        printf '%s\n' "$codex_why" >&2
        exit 16
      fi
      sleep 0.2
      codex_waited=$((codex_waited + 1))
    done
  fi
  codex_file=$(codex_located "$codex_file")
  case $codex_file in */archived_sessions/*)
    if [ -n "$(tail -c +"$((codex_size + 1))" "$codex_file" | codex_events task_started)" ]; then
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
  for codex_id; do
    if [ -n "$(codex_holders "$codex_id")" ]; then "$codex_program" archive "$codex_id" > /dev/null || exit; fi
    codex_end_tuis "$codex_id"
  done
}
codex_running() {
  if [ -n "$(codex_holders "$1")" ] || [ -n "$(codex_resuming "$1")" ]; then exit 10; fi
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
  if [ "$4" -gt 0 ] && [ -n "$(codex_holders "$2")" ]; then exit 15; fi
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
