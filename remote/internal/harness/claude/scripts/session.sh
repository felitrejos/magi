#!/bin/sh
command=$1
shift

resuming() {
  resumers '^claude$' " --resume $1"
}

registry() {
  set --
  for registry_file in "$HOME"/.claude/sessions/*.json; do
    registry_pid=${registry_file##*/}
    if [ -f "$registry_file" ]; then set -- "$@" "${registry_pid%.json}"; fi
  done
  for registry_pid in $(alive "$@"); do
    registry_entry=
    IFS= read -r registry_entry < "$HOME/.claude/sessions/$registry_pid.json"
    registry_start=$(printf '%s\n' "$registry_entry" | sed -n 's/.*"procStart":"\{0,1\}\([^",}]*\).*/\1/p')
    if [ -n "$registry_entry" ] && same "$registry_pid" "$registry_start"; then printf '%s\n' "$registry_entry"; fi
  done
}

ours() {
  kill -0 "$1" 2>/dev/null || return 1
  case $(args_of "$1") in *claude*) same "$1" "$2" ;; *) return 1 ;; esac
}

case $command in
  running)
    id=$1
    if [ -n "$(resuming "$id")" ]; then exit 10; fi
    case $(registry) in *"\"sessionId\":\"$id\""*) exit 10 ;; esac
    ;;
  live)
    entries=$(registry)
    printf '%s\n' "$entries"
    case $entries in *'"status":"waiting"'*) printf '\0' && "$1" agents --json ;; esac
    ;;
  transcript)
    if [ ! -f "$1" ]; then
      echo "the session's transcript $1 isn't there" >&2
      exit 1
    fi
    sidecar=${1%.jsonl}
    if [ -d "$sidecar" ]; then echo sidecar; fi
    if [ -d "$sidecar/subagents" ]; then echo subagents; fi
    ;;
  find)
    newest_transcript "$1"
    ;;
  cwd)
    grep -F '"cwd":"' "$1" | tail -n 20
    ;;
  stop)
    pid=$1 id=$2 since=$3
    ours "$pid" "$since" || exit 0
    case $(cat "$HOME/.claude/sessions/$pid.json" 2>/dev/null) in *'"status":"busy"'* | *'"status":"waiting"'*) exit 10 ;; esac
    end "$pid" || exit
    if [ -n "$(resuming "$id")" ]; then
      echo "another process is still running this session" >&2
      exit 1
    fi
    echo stopped
    ;;
  kill)
    for pid in $(resuming "$1"); do kill -TERM "$pid"; done
    ;;
  end)
    while [ $# -gt 1 ]; do
      if ours "$1" "$2"; then end "$1" || exit; fi
      shift 2
    done
    ;;
  entrypoint)
    found=$(sed -n 's/.*"entrypoint":"\([^"]*\)".*/\1/p' "$1") || exit
    printf '%s\n' "$found" | tail -n 1
    ;;
  turns)
    if [ -f "$1" ]; then
      grep -F '"type":"user"' "$1" | grep -cv -e '"tool_result"' -e '"isMeta":true' -e '"type":"progress"' -F -e "$2" || true
    else
      echo 0
    fi
    ;;
esac
