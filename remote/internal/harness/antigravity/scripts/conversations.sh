#!/bin/sh
agy_cli=$HOME/.gemini/antigravity-cli
agy_app=$HOME/.gemini/antigravity
agy_tab='	'
agy_sep=$(printf '\037')
agy_sqlite3() {
  sqlite3 -readonly "$1" "$2" 2>/dev/null
}
agy_python3() {
  python3 -I -c 'import sqlite3, sys
for row in sqlite3.connect(sys.argv[1], uri=True).execute(sys.argv[2]):
    print("|".join(map(str, row)))' "$1" "$2" 2>/dev/null
}
agy_sql() {
  agy_uri="file:$1?mode=ro"
  if [ ! -f "$1-shm" ]; then agy_uri="file:$1?immutable=1"; fi
  if command -v sqlite3 >/dev/null 2>&1; then
    agy_sqlite3 "$agy_uri" "$2"
  elif command -v python3 >/dev/null 2>&1; then
    agy_python3 "$agy_uri" "$2"
  fi
}
agy_cwd() {
  if [ -d "/proc/$1" ]; then
    readlink "/proc/$1/cwd"
  else
    lsof -a -p "$1" -d cwd -Fn 2>/dev/null | sed -n 's/^n//p'
  fi
}
agy_find() {
  agy_known=$({
    lock_holders "$agy_cli/presence" | awk '!seen[$1]++' | while read -r agy_id agy_pid; do
      printf '%s\n' "$agy_id$agy_sep$agy_cli$agy_sep$agy_pid$agy_sep$(started "$agy_pid")$agy_sep$(agy_cwd "$agy_pid")"
    done
    lock_holders "$agy_app/presence" | awk -v sep="$agy_sep" -v dir="$agy_app" '!seen[$1]++ { print $1 sep dir sep 0 sep sep }'
  })
  # shellcheck disable=SC2034
  agy_own=$(printf '%s\n' "$agy_known" | awk -F "$agy_sep" '$3 > 0 && !seen[$3]++ { printf " %s", $3 }')
}
agy_line() {
  IFS=$agy_sep read -r agy_id agy_dir agy_pid agy_started agy_cwd <<EOT
$1
EOT
  IFS='|' read -r agy_run agy_at agy_turn agy_workspaces agy_title <<EOT
$(agy_sql "$agy_dir/conversation_summaries.db" "select status, last_modified_time, last_user_input_time, workspace_uris, replace(replace(replace(title, char(9), ' '), char(10), ' '), char(13), ' ') from conversation_summaries where conversation_id = '$agy_id'")
EOT
  case $agy_run in
    CASCADE_RUN_STATUS_RUNNING)
      agy_status=busy
      if [ "$(agy_sql "$agy_dir/conversations/$agy_id.db" 'select count(*) from steps where status = 9')" -gt 0 ] 2>/dev/null; then agy_status=waiting; fi
      ;;
    ?*) agy_status=idle ;;
    *) agy_status='' agy_at='' agy_turn='' agy_workspaces='' agy_title='' ;;
  esac
  if [ "$agy_dir" = "$agy_cli" ]; then agy_workspaces=''; fi
  printf '%s\n' "$agy_id$agy_tab$agy_pid$agy_tab$agy_status$agy_tab$agy_at$agy_tab$agy_turn$agy_tab$agy_started$agy_tab$agy_cwd$agy_tab$agy_workspaces$agy_tab$agy_title"
}
agy_lines() {
  printf '%s\n' "$agy_known" | while IFS= read -r agy_held; do
    if [ -n "$agy_held" ]; then agy_line "$agy_held"; fi
  done
}
agy_stamps() {
  set -- "$agy_cli/conversation_summaries.db" "$agy_cli/conversation_summaries.db-wal" "$agy_app/conversation_summaries.db" "$agy_app/conversation_summaries.db-wal"
  while IFS=$agy_sep read -r agy_id agy_dir _; do
    if [ -n "$agy_id" ]; then set -- "$@" "$agy_dir/conversations/$agy_id.db" "$agy_dir/conversations/$agy_id.db-wal"; fi
  done <<EOT
$agy_known
EOT
  if [ -d /proc/self ]; then
    stat -c '%n %s %y' -- "$@" 2>/dev/null
  else
    stat -f '%N %z %Fm' -- "$@" 2>/dev/null
  fi
}
agy_watch() {
  agy_names=$(ls "$agy_cli/presence" "$agy_app/presence" 2>/dev/null)
  if [ $(($1 % 15)) -eq 0 ] || [ "$agy_names" != "${agy_listed-}" ]; then
    agy_listed=$agy_names
    agy_find
  fi
  agy_now="$agy_known
$(agy_stamps)"
  if [ "$agy_now" != "${agy_seen-}" ]; then
    agy_seen=$agy_now
    agy=$(agy_lines | sed 's/^/agy /')
    if [ -n "$agy" ]; then agy="$agy
"; fi
  fi
  live="$live${agy-}" roots="$roots${agy_own-}"
}
agy_places() {
  printf '%s\n' "${agy_known-}" | awk -F "$agy_sep" -v dir="$agy_app" '$2 == dir { print "place", $1, "app com.google.antigravity" }'
}
agy_live() {
  agy_find
  agy_lines
}
agy_one() {
  for agy_dir in "$agy_cli" "$agy_app"; do
    if [ -f "$agy_dir/conversations/$1.db" ]; then
      printf '%s\n' "$agy_dir/conversations/$1.db"
      agy_find
      agy_known=$(printf '%s\n' "$agy_known" | awk -F "$agy_sep" -v id="$1" '$1 == id')
      agy_lines
      return
    fi
  done
}
agy_holders() {
  lock_holders "$agy_cli/presence" | awk -v id="$1" '$1 == id { print $2 }'
}
