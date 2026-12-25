#!/usr/bin/env bash
# End-to-end smoke test of the real binary: control + origin on a temporary data directory.
# Creates the administrator with the CLI, signs in, publishes a site from a ZIP through the
# API, edits a file, suspends and resumes it, and checks what origin serves at each step.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=scripts/api-version.sh
. "$ROOT/scripts/api-version.sh"
BIN=${BIN:-./bin/zerostack}
WORK=$(mktemp -d "${TMPDIR:-/tmp}/zerostack-smoke.XXXXXX")
CONTROL_PORT=${CONTROL_PORT:-18480}
ORIGIN_PORT=${ORIGIN_PORT:-18481}
ADMIN_PORT=${ADMIN_PORT:-18491}
PIDS=()
cleanup() {
  for p in "${PIDS[@]:-}"; do [ -n "$p" ] && kill "$p" 2>/dev/null || true; done
  rm -rf "$WORK"
}
trap cleanup EXIT

export ZEROSTACK_DATA_DIR="$WORK/data"
export ZEROSTACK_PANEL_HOST=localhost
export ZEROSTACK_DEV=true
export ZEROSTACK_SECRET_KEY=ZGV2LW9ubHktbm90LWEtc2VjcmV0LTMyLWJ5dGVzISE=
export ZEROSTACK_CONTROL_ADDR=127.0.0.1:$CONTROL_PORT
export ZEROSTACK_ORIGIN_ADDR=127.0.0.1:$ORIGIN_PORT
export ZEROSTACK_ORIGIN_ADMIN_ADDR=127.0.0.1:$ADMIN_PORT
export ZEROSTACK_ORIGIN_RELOAD=200ms
export ZEROSTACK_LOG_FORMAT=text

PANEL="http://localhost:$CONTROL_PORT"
ORIGIN="http://127.0.0.1:$ORIGIN_PORT"
JAR="$WORK/cookies"
fail() { echo "SMOKE FAIL: $*" >&2; echo "--- control log"; tail -20 "$WORK/control.log" >&2 || true; exit 1; }
expect() { # expect <description> <want> <got>
  [ "$2" = "$3" ] || fail "$1: want '$2', got '$3'"
  echo "ok  $1"
}
wait_for() { for _ in $(seq 1 50); do curl -fs "$1" >/dev/null 2>&1 && return 0; sleep 0.1; done; fail "timeout waiting for $1"; }
code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }

printf 'smoke test password\n' | "$BIN" admin create --username admin --password-stdin >/dev/null
"$BIN" control >"$WORK/control.log" 2>&1 & PIDS+=($!)
"$BIN" origin >"$WORK/origin.log" 2>&1 & PIDS+=($!)
wait_for "$PANEL/api/health"
wait_for "http://127.0.0.1:$ADMIN_PORT/healthz"

H=(-H "Origin: $PANEL" -H 'Content-Type: application/json')
curl -fs -c "$JAR" "${H[@]}" -d '{"username":"admin","password":"smoke test password"}' "$PANEL/api/session" >"$WORK/session.json"
CSRF=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["csrf_token"])' "$WORK/session.json")
A=(-b "$JAR" -H "Origin: $PANEL" -H "X-CSRF-Token: $CSRF")

python3 - "$WORK/site.zip" <<'PY'
import sys, zipfile
with zipfile.ZipFile(sys.argv[1], "w", zipfile.ZIP_DEFLATED) as z:
    z.writestr("site/index.html", "<!doctype html><h1>Smoke</h1>" + "<p>static</p>" * 200)
    z.writestr("site/about/index.html", "<h1>About</h1>")
    z.writestr("site/hakkimizda.asp", "<% response.write 1 %>")
PY
curl -fs "${A[@]}" -F name=Smoke -F domain=smoke.example.com -F expires_on=2030-01-01 -F file=@"$WORK/site.zip" \
  "$PANEL/api/sites" >"$WORK/site.json" || fail "create site"
ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["site"]["id"])' "$WORK/site.json")
SKIPPED=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["report"]["skipped_total"])' "$WORK/site.json")
expect "asp file skipped" 1 "$SKIPPED"
sleep 0.5

S=(-H "Host: smoke.example.com")
expect "site served" 200 "$(code "${S[@]}" "$ORIGIN/")"
expect "brotli" br "$(curl -s -o /dev/null -D - "${S[@]}" -H 'Accept-Encoding: br' "$ORIGIN/" | awk -F': ' 'tolower($1)=="content-encoding"{print $2}' | tr -d '\r')"
expect "trailing slash redirect" 301 "$(code "${S[@]}" "$ORIGIN/about")"
expect "asp not served" 404 "$(code "${S[@]}" "$ORIGIN/hakkimizda.asp")"
expect "unknown host" 404 "$(code -H 'Host: other.example.com' "$ORIGIN/")"
expect "panel not reachable via origin" 404 "$(code "${S[@]}" "$ORIGIN/api/health")"

REDIRECTS=$(curl -fs "${A[@]}" "$PANEL/api/sites/$ID/redirects") || fail "redirects version"
curl -fs "${A[@]}" -H 'Content-Type: application/json' -X PUT \
  -d "$(api_with_version '{"redirects":[{"from":"/hakkimizda.asp","to":"/about/","code":301}]}' "$(api_version "$REDIRECTS" version)")" \
  "$PANEL/api/sites/$ID/redirects" >/dev/null || fail "redirects"
sleep 0.5
expect "legacy redirect" "/about/" "$(curl -s -o /dev/null -w '%{redirect_url}' "${S[@]}" "$ORIGIN/hakkimizda.asp" | sed 's#^http://[^/]*##')"

OLD_ETAG=$(curl -s -D - -o /dev/null "${S[@]}" "$ORIGIN/" | awk -F': ' 'tolower($1)=="etag"{print $2}' | tr -d '\r')
FILE_ETAG=$(curl -fs -b "$JAR" "$PANEL/api/sites/$ID/files/text?path=/index.html" | python3 -c 'import json,sys; print(json.load(sys.stdin)["file"]["etag"])')
python3 -c 'import json,sys; print(json.dumps({"content":"<h1>Edited</h1>","etag":sys.argv[1]}))' "$FILE_ETAG" >"$WORK/edit.json"
curl -fs "${A[@]}" -H 'Content-Type: application/json' -X PUT --data-binary @"$WORK/edit.json" \
  "$PANEL/api/sites/$ID/files/text?path=/index.html" >/dev/null || fail "edit"
sleep 0.5
expect "edited content with old validator" "<h1>Edited</h1>" "$(curl -s "${S[@]}" -H "If-None-Match: $OLD_ETAG" "$ORIGIN/")"

curl -fs "${A[@]}" -H 'Content-Type: application/json' -d '{"state":"suspended"}' "$PANEL/api/sites/$ID/state" >/dev/null
sleep 0.5
expect "suspended" 503 "$(code "${S[@]}" "$ORIGIN/")"
kill "${PIDS[0]}"; PIDS[0]=""
expect "origin keeps serving with control stopped" 503 "$(code "${S[@]}" "$ORIGIN/")"
"$BIN" control >>"$WORK/control.log" 2>&1 & PIDS+=($!)
wait_for "$PANEL/api/health"
curl -fs "${A[@]}" -H 'Content-Type: application/json' -d '{"state":"active"}' "$PANEL/api/sites/$ID/state" >/dev/null
sleep 0.5
expect "resumed" 200 "$(code "${S[@]}" "$ORIGIN/")"
kill "${PIDS[1]}"; PIDS[1]=""
"$BIN" origin >>"$WORK/origin.log" 2>&1 & PIDS+=($!)
wait_for "http://127.0.0.1:$ADMIN_PORT/healthz"
expect "origin restart serves persisted manifest" 200 "$(code "${S[@]}" "$ORIGIN/")"

echo "smoke test passed"
