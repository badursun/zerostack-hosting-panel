#!/usr/bin/env bash
# Every target scripts/install-smoke.sh runs by default runs in exactly one part of the install job.
set -euo pipefail
cd "$(dirname "$0")/.."
want=$(sed -n 's/^for proxy in \${SMOKE_ONLY:-\(.*\)}; do$/\1/p' scripts/install-smoke.sh | tr ' ' '\n' | sed '/^$/d' | sort)
have=$(sed -n 's/^ *targets: *//p' .github/workflows/ci.yml | tr ' ' '\n' | sed '/^$/d' | sort)
[ -n "$want" ] || { echo "the default targets of scripts/install-smoke.sh were not found" >&2; exit 1; }
if [ "$want" != "$have" ]; then
  echo "targets of scripts/install-smoke.sh:" $want >&2
  echo "targets in .github/workflows/ci.yml:" $have >&2
  exit 1
fi
echo "every install target runs in one part:" $want
