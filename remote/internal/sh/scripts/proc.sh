#!/bin/sh
started() {
  if [ -r "/proc/$1/stat" ]; then
    sed 's/.*) //' "/proc/$1/stat" | cut -d ' ' -f 20
  else
    LC_ALL=C TZ=UTC ps -o lstart= -p "$1" 2>/dev/null | tr -s ' ' | sed 's/^ //;s/ $//'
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

end() {
  kill -TERM "$1" 2>/dev/null
  i=0
  while [ -n "$(alive "$1")" ] && [ "$i" -lt 50 ]; do sleep 0.2; i=$((i + 1)); done
  if [ -n "$(alive "$1")" ]; then
    echo "the session on this machine didn't stop" >&2
    return 1
  fi
}
