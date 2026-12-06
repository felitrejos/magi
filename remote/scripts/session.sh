#!/bin/sh
command=$1
shift

case $command in
  moved)
    dir=$HOME/.magi/moved
    case $1 in
      clear) rm -f "$dir/$2" ;;
      mark) mkdir -p "$dir" && printf '%s\n' "$3" > "$dir/$2" ;;
    esac
    ;;
  diff)
    cd -- "$1" || exit
    git diff HEAD -- 2>/dev/null || git diff --
    git ls-files --others --exclude-standard | sed 's/^/new file: /'
    ;;
esac
