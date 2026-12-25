#!/usr/bin/env bash
# Reads the changed paths of a pull request to develop (one per line) on stdin and prints which
# browser tests it needs, for $GITHUB_OUTPUT:
#   e2e=full|some|none
#   specs=<e2e/a.spec.ts e2e/b.spec.ts>   (with some)
#   pickers=true|false
#   reason=<one line for the job summary>
# The rules are in scripts/e2e-map.txt. Anything unknown, and an empty list, runs the full suite.
# BASE=<git ref> is the target branch, needed to tell a locale file with only new keys from one
# whose keys changed; without it a locale file runs the full suite. HEAD_REF=<ref> instead of HEAD
# lets a past merge be measured.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
map="${E2E_MAP:-$root/scripts/e2e-map.txt}"
base="${BASE:-}"
head="${HEAD_REF:-HEAD}" # the change; HEAD in CI

full() {
  echo "e2e=full"
  echo "specs="
  echo "pickers=true"
  echo "reason=full: $1"
  exit 0
}

# rule <path> prints the targets of the first rule that matches, or nothing.
rule() {
  local pattern targets
  while read -r pattern targets; do
    case "$pattern" in '' | '#'*) continue ;; esac
    # shellcheck disable=SC2254 # the pattern is meant to be a pattern
    case "$1" in $pattern) echo "$targets"; return ;; esac
  done < "$map"
}

# keys_only_added <file>: every line the change removed comes back unchanged (a comma added after
# what was the last key counts as unchanged).
keys_only_added() {
  [ -n "$base" ] || return 1
  local diff removed added
  diff="$(git -C "$root" diff -U0 "$base" "$head" -- "$1")" || return 1
  removed="$(printf '%s\n' "$diff" | sed -n '/^---/d; s/^-//p' | sed 's/,[[:space:]]*$//')"
  added="$(printf '%s\n' "$diff" | sed -n '/^+++/d; s/^+//p' | sed 's/,[[:space:]]*$//')"
  [ -z "$removed" ] && return 0
  local line
  while IFS= read -r line; do
    printf '%s\n' "$added" | grep -Fxq -- "$line" || return 1
  done <<< "$removed"
}

specs=()
pickers=false
seen=0
while IFS= read -r path || [ -n "$path" ]; do
  [ -n "$path" ] || continue
  seen=1
  targets="$(rule "$path")"
  case "$targets" in
    '') full "no rule for $path" ;;
    full) full "touched $path" ;;
    none) ;;
    pickers) pickers=true ;;
    self) [ -f "$root/$path" ] && specs+=("${path#web/}") ;; # a deleted spec runs nothing
    locale) keys_only_added "$path" || full "a key changed in $path" ;;
    *) for name in $targets; do specs+=("e2e/$name.spec.ts"); done ;;
  esac
done
[ "$seen" = 1 ] || full "no changed paths read"

if [ ${#specs[@]} -eq 0 ]; then
  echo "e2e=$([ "$pickers" = true ] && echo some || echo none)"
  echo "specs="
  echo "pickers=$pickers"
  echo "reason=$([ "$pickers" = true ] && echo "selected: picker tests" || echo "none: no change a browser test reads")"
  exit 0
fi
list="$(printf '%s\n' "${specs[@]}" | sort -u | tr '\n' ' ' | sed 's/ $//')"
for spec in $list; do
  # A rule that names a spec which is not there is out of date: run everything.
  [ -f "$root/web/$spec" ] || full "$spec in scripts/e2e-map.txt is not there"
done
echo "e2e=some"
echo "specs=$list"
echo "pickers=$pickers"
echo "reason=selected: $list$([ "$pickers" = true ] && echo " + picker tests")"
