#!/usr/bin/env bash
# Takes the README screenshots again (assets/screenshots/*.webp, English and Turkish) from the
# panel in this checkout: `make screenshots`. Starts control + origin on their own ports with a
# temporary data directory; needs `make deps` and Playwright's Chromium.
set -euo pipefail
cd "$(dirname "$0")/.."
export E2E_CONTROL_PORT=${E2E_CONTROL_PORT:-19680}
export E2E_ORIGIN_PORT=${E2E_ORIGIN_PORT:-19681}
export E2E_FORMS_PORT=${E2E_FORMS_PORT:-19682}
export E2E_DNS_PORT=${E2E_DNS_PORT:-19683}
export E2E_ADMIN_PORT=${E2E_ADMIN_PORT:-19691}
export E2E_PASSWORD=${E2E_PASSWORD:-e2e test password}
export ZEROSTACK_BUSINESS_TZ=UTC

work=$(mktemp -d)
server=
trap '[ -z "$server" ] || { kill "$server" 2>/dev/null; wait "$server" 2>/dev/null; } || true; rm -rf "$work"' EXIT

# The same archive as test-site.zip in a release.
export TEST_SITE_ZIP="$work/test-site.zip"
git archive --format=zip HEAD:examples/test-site > "$TEST_SITE_ZIP"

scripts/e2e-server.sh > "$work/server.log" 2>&1 &
server=$!
for _ in $(seq 60); do
  curl -fsS "http://localhost:$E2E_CONTROL_PORT/api/health" > /dev/null 2>&1 && break
  kill -0 "$server" 2>/dev/null || break
  sleep 0.5
done
node scripts/readme-screenshots.mjs || { tail -n 20 "$work/server.log" >&2; exit 1; }
