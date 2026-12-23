#!/usr/bin/env bash
# Reads changed paths (one per line) on stdin and prints "heavy=true" or "heavy=false".
# heavy=false only when every path is documentation or the project site, which no install,
# integration or browser test reads. Anything else, and an empty list, is heavy. The required
# checks (hygiene, check) always run: the Go tests also check documentation wording.
set -euo pipefail

light() {
  case "$1" in
    */*.md) ;;           # a Markdown file in a folder is decided below
    *.md) return 0 ;;    # README.md, CHANGELOG.md and the other top-level documents
  esac
  case "$1" in
    site/*|docs/*|deploy/guides/*) return 0 ;;
    .github/ISSUE_TEMPLATE/*|.github/PULL_REQUEST_TEMPLATE.md|.github/workflows/pages.yml) return 0 ;;
  esac
  return 1
}

seen=0
while IFS= read -r path || [ -n "$path" ]; do
  [ -n "$path" ] || continue
  seen=1
  if ! light "$path"; then
    echo "heavy=true"
    echo "not documentation: $path" >&2
    exit 0
  fi
done
if [ "$seen" = 0 ]; then
  echo "heavy=true"
  echo "no changed paths read" >&2
  exit 0
fi
echo "heavy=false"
