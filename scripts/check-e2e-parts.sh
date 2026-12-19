#!/usr/bin/env bash
# Every project of web/playwright.config.ts runs in exactly one part of the e2e job in CI.
set -euo pipefail
cd "$(dirname "$0")/.."
want=$(cd web && pnpm exec playwright test --list --reporter=json | python3 -c 'import json, sys; print("\n".join(sorted(p["name"] for p in json.load(sys.stdin)["config"]["projects"])))')
have=$(sed -n 's/^ *projects: *//p' .github/workflows/ci.yml | tr ' ' '\n' | sort)
if [ "$want" != "$have" ]; then
  echo "projects in playwright.config.ts:" $want >&2
  echo "projects in .github/workflows/ci.yml:" $have >&2
  exit 1
fi
echo "all browser test projects are run:" $want
