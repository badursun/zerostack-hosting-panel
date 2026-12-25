#!/usr/bin/env bash
# Reads the changed paths of a pull request to develop (one per line) on stdin and prints whether
# the integration and install jobs must run, for $GITHUB_OUTPUT:
#   integration=true|false
#   reason=<one line for the job summary>
# Those jobs drive the image, Compose, the proxies and the install script through the API and the
# shell, never through the panel's screens. They are skipped only when every path is panel screen
# code, its browser tests or documentation. Anything else, and an empty list, runs them; so does
# every pull request to main (the workflow decides that).
set -euo pipefail

skip() {
  case "$1" in
    web/src/*|web/e2e/*|web/e2e-pickers/*|web/pickers.html|web/vite.pickers.config.ts|web/playwright.config.ts|web/playwright.pickers.config.ts) return 0 ;;
    *.md|docs/*|site/*|assets/*) return 0 ;;
  esac
  return 1
}

seen=0
while IFS= read -r path || [ -n "$path" ]; do
  [ -n "$path" ] || continue
  seen=1
  if ! skip "$path"; then
    echo "integration=true"
    echo "reason=run: touched $path"
    exit 0
  fi
done
if [ "$seen" = 0 ]; then
  echo "integration=true"
  echo "reason=run: no changed paths read"
  exit 0
fi
echo "integration=false"
echo "reason=skipped: only panel screens, browser tests or documentation changed"
