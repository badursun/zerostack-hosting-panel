#!/usr/bin/env bash
# Checks which changed paths let a pull request skip the install, integration and browser tests.
set -euo pipefail
cd "$(dirname "$0")/.."
fail=0
expect() {
  local want=$1; shift
  local got
  got=$(printf '%s\n' "$@" | scripts/ci-changes.sh 2>/dev/null)
  if [ "$got" != "heavy=$want" ]; then
    echo "FAIL: [$*] gave $got, want heavy=$want" >&2
    fail=1
  fi
}
expect false README.md
expect false README.md README.tr.md CHANGELOG.md
expect false site/build.mjs site/locales/en.json
expect false docs/anything.md deploy/guides/smtp.md
expect false .github/PULL_REQUEST_TEMPLATE.md .github/workflows/pages.yml
expect true  README.md internal/backup/wording.go
expect true  deploy/OPERATIONS.md
expect true  deploy/systemd/README.md
expect true  web/src/App.svelte
expect true  examples/test-site/README.md
expect true  .github/workflows/ci.yml
expect true  scripts/ci-changes.sh
expect true  sitemap.go
expect true  ""
[ "$fail" = 0 ] && echo "ci-changes: all cases pass"
exit "$fail"
