#!/usr/bin/env bash
# Checks which changed paths let a pull request to develop skip the integration and install jobs.
set -euo pipefail
cd "$(dirname "$0")/.."
fail=0
expect() {
  local want=$1; shift
  local got
  got=$(printf '%s\n' "$@" | scripts/ci-integration-changes.sh | sed -n 's/^integration=//p')
  if [ "$got" != "$want" ]; then
    echo "FAIL: [$*] gave integration=$got, want $want" >&2
    fail=1
  fi
}
expect false web/src/pages/Mail.tsx
expect false web/src/pages/Mail.tsx web/src/locales/en.json web/e2e/mail.spec.ts
expect false web/e2e-pickers/pickers.spec.ts web/playwright.config.ts
expect false README.md docs/ROADMAP.md
expect true  ""
expect true  web/src/pages/Mail.tsx internal/control/api_mail.go
expect true  web/package.json
expect true  web/pnpm-lock.yaml
expect true  web/vite.config.ts
expect true  web/index.html
expect true  Dockerfile
expect true  deploy/install.sh
expect true  scripts/update-rehearsal.sh
expect true  internal/proxy/caddy_integration_test.go
expect true  .github/workflows/ci.yml
expect true  go.mod
[ "$fail" = 0 ] && echo "ci-integration-changes: all cases pass"
exit "$fail"
