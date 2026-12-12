#!/bin/sh
umask 077
f="$HOME/$1"
case $2 in
  read)
    if [ -e "$f" ]; then
      cksum < "$f" && cat "$f"
    else
      echo missing
    fi
    ;;
  write)
    t="$f.magi-$$"
    mkdir -p "${f%/*}" && cat > "$t" || exit 1
    now=missing
    if [ -e "$f" ]; then now=$(cksum < "$f"); fi
    if [ "$now" != "$3" ]; then
      rm -f "$t"
      echo "it changed while magi was updating it" >&2
      exit 3
    fi
    mv "$t" "$f"
    ;;
esac
