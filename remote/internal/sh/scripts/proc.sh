#!/bin/sh
started() {
  if [ -r "/proc/$1/stat" ]; then
    sed 's/.*) //' "/proc/$1/stat" | cut -d ' ' -f 20
  else
    LC_ALL=C TZ=UTC ps -o lstart= -p "$1" 2>/dev/null | tr -s ' ' | sed 's/^ //;s/ $//'
  fi
}

pgid_of() {
  if [ -r "/proc/$1/stat" ]; then
    sed 's/.*) //' "/proc/$1/stat" 2> /dev/null | cut -d ' ' -f 3
  else
    ps -o pgid= -p "$1" 2> /dev/null | tr -d ' '
  fi
}

children_of() {
  if [ -d /proc/self ]; then
    cat /proc/[0-9]*/stat 2> /dev/null | awk -v parent="$1" '{ pid = $1; sub(/.*\) /, ""); if ($2 == parent) print pid }'
  else
    ps -axo pid=,ppid= | awk -v parent="$1" '$2 == parent { print $1 }'
  fi
}

stdin_of() {
  if [ -d /proc/self ]; then
    readlink "/proc/$1/fd/0" 2> /dev/null
  else
    lsof -a -p "$1" -d 0 -F n 2> /dev/null | sed -n 's/^n//p'
  fi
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

same() {
  [ -z "$2" ] || [ "$(started "$1")" = "$(printf '%s' "$2" | tr -s ' ')" ]
}

args_of() {
  if [ -r "/proc/$1/cmdline" ]; then
    tr '\0\n' '  ' < "/proc/$1/cmdline"
  else
    ps -o args= -p "$1"
  fi
}

env_of() {
  if [ -d /proc/self ]; then
    tr '\0\n' '\n ' 2> /dev/null < "/proc/$1/environ"
  else
    env_of_all=$(ps -E -ww -o command= -p "$1" 2> /dev/null)
    env_of_args=$(ps -ww -o command= -p "$1" 2> /dev/null)
    printf '%s\n' "${env_of_all#"$env_of_args"}" | tr ' ' '\n'
  fi | awk -v name="$2=" 'index($0, name) == 1 { print substr($0, length(name) + 1); exit }'
}

rex_block() {
  rex_block=$(env_of "$1" REX_BLOCK)
  case ${rex_block#block:} in "$rex_block" | '' | *[!0-9a-f-]*) ;; *) printf '%s\n' "$rex_block" ;; esac
}

resumers() {
  processes | resumers_program=$1 resumers_needle=$2 awk '{
    program = $2
    if (program ~ /(^|\/)(sh|bash|dash|zsh|node)$/) program = $3
    sub(/.*\//, "", program)
    if (program ~ ENVIRON["resumers_program"] && index($0, ENVIRON["resumers_needle"])) print $1
  }'
}

processes() {
  if [ -d /proc/self ]; then
    for dir in /proc/[0-9]*; do
      args=$(args_of "${dir#/proc/}" 2>/dev/null)
      if [ -n "$args" ]; then printf '%s %s\n' "${dir#/proc/}" "$args"; fi
    done
  else
    ps -axo pid=,args=
  fi
}

living() {
  [ -n "$(alive "$1")" ]
}

lock_holders() {
  set -- "$1"/*.lock
  if [ ! -f "$1" ]; then return; fi
  if [ -d /proc/self/fdinfo ]; then
    { stat -c '%i %n' -- "$@" 2>/dev/null; echo; grep -r '^lock:' /proc/[0-9]*/fdinfo 2>/dev/null; } | awk '
      !held && $0 == "" { held = 1; next }
      !held { inode = $1; sub(/^ *[0-9]+ /, ""); file[inode] = $0; next }
      { split($1, path, "/"); n = split($7, at, ":"); if (at[n] in file) print path[3], file[at[n]] }'
  else
    lsof -F pn -- "$@" 2>/dev/null | awk '/^p/ { pid = substr($0, 2) } /^n/ { print pid, substr($0, 2) }'
  fi | while read -r lock_pid lock_file; do
    lock_id=${lock_file##*/}
    lock_id=${lock_id%.lock}
    case $lock_id in '' | *[!0-9a-f-]*) ;; *) printf '%s %s\n' "$lock_id" "$lock_pid" ;; esac
  done | sort -u
}

bounded() {
  if command -v timeout >/dev/null 2>&1; then timeout 3 "$@"; else perl -e '
    $pid = fork;
    if (!$pid) { setpgrp; exec @ARGV; exit 127 }
    $SIG{ALRM} = sub { kill -15, $pid };
    alarm 3;
    waitpid $pid, 0;
    exit($? ? 1 : 0)' "$@"; fi
}

wait_while() {
  wait_until=$(($(date +%s) + $1))
  shift
  while "$@" && [ "$(date +%s)" -le "$wait_until" ]; do sleep 0.2; done
}

end() {
  kill -TERM "$1" 2>/dev/null
  wait_while 10 living "$1"
  if living "$1"; then
    echo "the session on this machine didn't stop" >&2
    return 1
  fi
}
