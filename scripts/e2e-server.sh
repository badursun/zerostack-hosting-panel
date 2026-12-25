#!/usr/bin/env bash
# Starts control + origin on a fresh data directory for the browser tests (Playwright
# webServer). Uses a development key and the dev-mode panel host "localhost".
set -euo pipefail
BIN=${BIN:-./bin/zerostack}
WORK=$(mktemp -d "${TMPDIR:-/tmp}/zerostack-e2e-server.XXXXXX")
trap 'kill $(jobs -p) 2>/dev/null; rm -rf "$WORK"' EXIT
export ZEROSTACK_DATA_DIR="$WORK/data"
export ZEROSTACK_PANEL_HOST=localhost
export ZEROSTACK_DEV=true
# Lets a browser test pause a new site's publish (X-Zerostack-Test-Hold), so a cancel lands
# during publishing every time. Refused outside development mode.
export ZEROSTACK_TEST_HOLDS=true
export ZEROSTACK_SECRET_KEY=ZGV2LW9ubHktbm90LWEtc2VjcmV0LTMyLWJ5dGVzISE=
export ZEROSTACK_CONTROL_ADDR=127.0.0.1:${E2E_CONTROL_PORT:-18580}
export ZEROSTACK_ORIGIN_ADDR=127.0.0.1:${E2E_ORIGIN_PORT:-18581}
export ZEROSTACK_ORIGIN_ADMIN_ADDR=127.0.0.1:${E2E_ADMIN_PORT:-18591}
export ZEROSTACK_FORMS_ADDR=127.0.0.1:${E2E_FORMS_PORT:-18582}
export ZEROSTACK_ORIGIN_UPSTREAM=http://127.0.0.1:${E2E_ORIGIN_PORT:-18581}
export ZEROSTACK_FORMS_UPSTREAM=http://127.0.0.1:${E2E_FORMS_PORT:-18582}
export ZEROSTACK_ORIGIN_RELOAD=200ms
export ZEROSTACK_PREVIEW_HOST=p.localhost
export ZEROSTACK_PREVIEW_URL=http://p.localhost:${E2E_ORIGIN_PORT:-18581}
export ZEROSTACK_LOG_FORMAT=text
# A documentation address: the panel shows it as the record a domain needs.
export ZEROSTACK_PUBLIC_IPS=192.0.2.10
# Domain checks ask a local DNS responder with fixed answers, never a public resolver.
export E2E_DNS_PORT=${E2E_DNS_PORT:-18583}
export ZEROSTACK_DNS_SERVER=127.0.0.1:${E2E_DNS_PORT}
printf '%s\n' "${E2E_PASSWORD:-e2e test password}" | "$BIN" admin create --username admin --password-stdin >/dev/null
python3 "$(dirname "$0")/e2e-dns.py" &
"$BIN" origin &
"$BIN" control &
wait
