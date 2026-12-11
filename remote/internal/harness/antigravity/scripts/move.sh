#!/bin/sh
agy_readable() {
  if ! command -v sqlite3 >/dev/null 2>&1 && ! command -v python3 >/dev/null 2>&1; then
    echo "magi needs sqlite3 or Python here to read agy's conversations" >&2
    exit 1
  fi
}
agy_open() {
  [ -n "$(agy_holders "$1")" ] || [ -n "$(resumers '^agy$' "$1")" ]
}
agy_ours() {
  kill -0 "$1" 2>/dev/null || return 1
  case $(args_of "$1") in *agy*) same "$1" "$2" ;; *) return 1 ;; esac
}
agy_state() {
  agy_sql "${agy_cli-}/conversation_summaries.db" "select $2 from conversation_summaries where conversation_id = '$1'"
}
agy_stop() {
  if ! agy_ours "$1" "$3"; then
    if agy_open "$2"; then
      echo "another process has the conversation open" >&2
      exit 1
    fi
    return
  fi
  agy_input=$(agy_state "$2" last_user_input_time)
  case $(agy_state "$2" status) in
    CASCADE_RUN_STATUS_IDLE) ;;
    '')
      echo "magi couldn't read whether the conversation is in a turn here" >&2
      exit 1
      ;;
    *) exit 10 ;;
  esac
  end "$1" || exit
  if [ "$(agy_state "$2" last_user_input_time)" != "$agy_input" ]; then exit 11; fi
  if agy_open "$2"; then
    echo "another process still has the conversation open" >&2
    exit 1
  fi
  echo stopped
}
agy_turns() {
  if [ ! -f "$1" ]; then
    echo 0
    return
  fi
  agy_sql "$1" "select count(*) from steps where step_type = 14 and instr(step_payload, cast('$(printf '%s' "$2" | sed "s/'/''/g")' as blob)) = 0"
}
