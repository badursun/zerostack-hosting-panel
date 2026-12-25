#!/usr/bin/env bash
# Every project of web/playwright.config.ts runs in exactly one part of the e2e job in CI, and every
# part of the matrix has its projects (a part without them would run every project).
set -euo pipefail
cd "$(dirname "$0")/.."
want=$(cd web && pnpm exec playwright test --list --reporter=json | python3 -c 'import json, sys; print("\n".join(sorted(p["name"] for p in json.load(sys.stdin)["config"]["projects"])))')
have=$(sed -n 's/^ *projects: *//p' .github/workflows/ci.yml | tr ' ' '\n' | sort)
if [ "$want" != "$have" ]; then
  echo "projects in playwright.config.ts:" $want >&2
  echo "projects in .github/workflows/ci.yml:" $have >&2
  exit 1
fi
parts=$(sed -n 's/^ *part: *\[\(.*\)\] *$/\1/p' .github/workflows/ci.yml | tr -d ' ' | tr ',' '\n' | sort)
included=$(sed -n '/^  e2e:/,/^  [a-z-]*:$/s/^ *- part: *//p' .github/workflows/ci.yml | sort)
if [ -z "$parts" ] || [ "$parts" != "$included" ]; then
  echo "e2e matrix parts:" $parts >&2
  echo "e2e parts with projects:" $included >&2
  exit 1
fi
echo "all browser test projects are run:" $want
