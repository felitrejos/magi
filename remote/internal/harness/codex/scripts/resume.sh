#!/bin/sh
case ${SSH_AUTH_SOCK##*/} in
t-*)
  if [ -f "${SSH_AUTH_SOCK%/*}/ambient" ]; then
    SSH_AUTH_SOCK=$(cat "${SSH_AUTH_SOCK%/*}/ambient")
    if [ -n "$SSH_AUTH_SOCK" ]; then export SSH_AUTH_SOCK; else unset SSH_AUTH_SOCK; fi
  fi
  ;;
esac
exec "$@"
