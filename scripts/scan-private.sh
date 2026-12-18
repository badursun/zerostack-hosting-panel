#!/usr/bin/env bash
# Fails if tracked files contain personal or installation-specific data.
# Generic checks run everywhere (CI included). Extra private patterns, one regex per line,
# can be kept in the untracked file .project/private-patterns.txt for local runs.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

status=0
# LICENSE and THIRD_PARTY_NOTICES hold third-party copyright notices, including the authors'
# contact addresses; they are generated from public dependency metadata (make notices).
files=$(git ls-files -z | xargs -0 -n1 sh -c 'case "$1" in LICENSE|THIRD_PARTY_NOTICES|*.png|*.jpg|*.jpeg|*.gif|*.webp|*.ico|*.woff|*.woff2|*.zip|*.lock|pnpm-lock.yaml|go.sum) ;; *) echo "$1";; esac' _)
[ -z "$files" ] && exit 0

report() { echo "scan-private: $1"; echo "$2" | sed 's/^/  /'; status=1; }

# E-mail addresses other than documentation/noreply ones (git@host is an SSH remote, not mail).
hits=$(echo "$files" | xargs grep -HnIEo '[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}' 2>/dev/null \
  | grep -viE '@(([a-z0-9-]+\.)*example\.(com|org|net)|users\.noreply\.github\.com|localhost)' \
  | grep -vE ':[^:]*@(v[0-9]|[0-9a-f]{40})' \
  | grep -vE ':[0-9]+:git@' || true)
[ -n "$hits" ] && report "e-mail addresses found" "$hits"

# Public IPv4 addresses (private, loopback and documentation ranges are allowed). Lines with
# the marker "scan-private:allow" hold published third-party data (e.g. Cloudflare ranges).
hits=$(echo "$files" | xargs grep -HnIE '\b([0-9]{1,3}\.){3}[0-9]{1,3}\b' 2>/dev/null \
  | grep -v 'scan-private:allow' \
  | while IFS= read -r line; do
      loc=$(echo "$line" | cut -d: -f1-2)
      echo "$line" | cut -d: -f3- | grep -oE '\b([0-9]{1,3}\.){3}[0-9]{1,3}\b' | sed "s#^#$loc:#"
    done \
  | grep -vE ':(0\.0\.0\.0|127\.|10\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.|192\.0\.2\.|198\.51\.100\.|203\.0\.113\.|100\.(6[4-9]|[7-9][0-9]|1[01][0-9]|12[0-7])\.|255\.)' \
  | awk -F: '{split($NF,o,"."); if (o[1]<=255&&o[2]<=255&&o[3]<=255&&o[4]<=255) print}' || true)
[ -n "$hits" ] && report "public IPv4 addresses found" "$hits"

# Private planning material must never be tracked.
hits=$(echo "$files" | grep -E '^(\.project/|docs/|CLAUDE\.md$)' || true)
[ -n "$hits" ] && report "private files are tracked" "$hits"

# Local-only extra patterns.
if [ -f .project/private-patterns.txt ]; then
  while IFS= read -r pattern; do
    [ -z "$pattern" ] && continue
    case "$pattern" in \#*) continue;; esac
    hits=$(echo "$files" | xargs grep -HnIiE "$pattern" 2>/dev/null || true)
    [ -n "$hits" ] && report "private pattern matched" "$hits"
  done < .project/private-patterns.txt
fi

exit $status
