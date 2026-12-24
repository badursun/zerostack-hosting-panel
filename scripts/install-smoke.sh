#!/usr/bin/env bash
# From-scratch install smoke test for the compose examples (Caddy and Traefik) and for
# deploy/install.sh, which brings a web server of its own.
#
# Builds a local image (never pushed), starts each compose example one at a time under a
# unique project name with a private external network and random localhost HTTPS ports,
# completes the first-admin setup through the panel, publishes a site, fetches it through
# the proxy over verified HTTPS with a local CA, waits for both compose healthchecks to be
# healthy, restarts control+origin and verifies the admin/site data survived.
#
# Only its own project containers/volumes, its own network name and its own proxy container
# are removed; no prune command is used. Demo/e2e ports are never touched.
#
# Usage:
#   scripts/install-smoke.sh
#   ZEROSTACK_IMAGE=my-local:tag SKIP_BUILD=1 scripts/install-smoke.sh  # reuse a local image
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=scripts/api-version.sh
. "$ROOT/scripts/api-version.sh"
IMAGE=${ZEROSTACK_IMAGE:-zerostack:install-smoke}
PANEL_HOST=panel.example.com
SITE_HOST=smoke.example.com
PREVIEW_HOST=panel-preview.example.com
OTHER_HOST=other.example.com
SITE_MARKER=install-smoke-site-ok
EXISTING_SITE_MARKER=existing-site-ok
ADMIN_USER=admin
ADMIN_PASSWORD="install smoke password 12345"

TMP=""
CUR_PROJECT=""
CUR_DIR=""
CUR_PROXY_CONTAINER=""
CUR_NETWORK=""
CUR_ADMIN_NETWORK=""
CUR_CADDY_COMPOSE=""
CUR_CADDY_PROJECT=""
HTTPS_PORT=""
HTTP_PORT=""
ADMIN_PORT=""
CUR_CONFLICT_CONTAINER=""
CUR_EXISTING_SITE=""
CA_CERT=""
CERTS_PROXY_DIR=""
PROBE_DIR=""
SUBNET=""
SETUP_CODE=""
CSRF=""
SITE_ID=""
CUR_LISTENER_PID=""
RACE_CONTAINER=""

log() { printf '== %s\n' "$*"; }
ok() { printf 'ok  %s\n' "$*"; }

die() {
  printf 'INSTALL SMOKE FAIL: %s\n' "$*" >&2
  if [ -n "${CUR_DIR:-}" ] && [ -f "${CUR_DIR:-}/compose.yml" ]; then
    echo "--- compose logs (${CUR_DIR})" >&2
    dc logs --tail 60 control origin >&2 2>/dev/null || true
  fi
  if [ -n "${CUR_PROXY_CONTAINER:-}" ]; then
    echo "--- proxy logs ($CUR_PROXY_CONTAINER)" >&2
    docker logs --tail 40 "$CUR_PROXY_CONTAINER" >&2 2>/dev/null || true
  fi
  exit 1
}

dc() {
  local files=(-f "$CUR_DIR/compose.yml")
  [ -f "$CUR_DIR/override.yml" ] && files+=(-f "$CUR_DIR/override.yml")
  docker compose -p "$CUR_PROJECT" "${files[@]}" \
    --project-directory "$CUR_DIR" --env-file "$CUR_DIR/.env" "$@"
}

cleanup_instance() {
  if [ -n "${CUR_LISTENER_PID:-}" ]; then
    kill "$CUR_LISTENER_PID" >/dev/null 2>&1 || true
    wait "$CUR_LISTENER_PID" 2>/dev/null || true
    CUR_LISTENER_PID=""
  fi
  if [ -n "${RACE_CONTAINER:-}" ]; then
    docker rm -f "$RACE_CONTAINER" >/dev/null 2>&1 || true
  fi
  if [ -n "${CUR_PROJECT:-}" ] && [ -n "${CUR_DIR:-}" ] && [ -f "${CUR_DIR:-}/compose.yml" ]; then
    dc down --volumes --remove-orphans >/dev/null 2>&1 || true
  fi
  if [ -n "${CUR_CADDY_COMPOSE:-}" ]; then
    docker compose -f "$CUR_CADDY_COMPOSE" -p "$CUR_CADDY_PROJECT" down --volumes --remove-orphans >/dev/null 2>&1 || true
  fi
  if [ -n "${CUR_PROXY_CONTAINER:-}" ]; then
    docker rm -f "$CUR_PROXY_CONTAINER" >/dev/null 2>&1 || true
  fi
  if [ -n "${CUR_CONFLICT_CONTAINER:-}" ]; then
    docker rm -f "$CUR_CONFLICT_CONTAINER" >/dev/null 2>&1 || true
  fi
  if [ -n "${CUR_EXISTING_SITE:-}" ]; then
    docker rm -f "$CUR_EXISTING_SITE" >/dev/null 2>&1 || true
  fi
  if [ -n "${CUR_NETWORK:-}" ]; then
    docker network rm "$CUR_NETWORK" >/dev/null 2>&1 || true
  fi
  if [ -n "${CUR_ADMIN_NETWORK:-}" ]; then
    docker network rm "$CUR_ADMIN_NETWORK" >/dev/null 2>&1 || true
  fi
  if [ -n "${CUR_PROJECT:-}" ]; then
    # Exact own volume names only; compose names them <project>_<volume>.
    for v in control content releases caddy_data caddy_config; do
      docker volume rm "${CUR_PROJECT}_$v" >/dev/null 2>&1 || true
    done
  fi
  CUR_PROJECT=""
  CUR_DIR=""
  CUR_PROXY_CONTAINER=""
  CUR_NETWORK=""
  CUR_ADMIN_NETWORK=""
  CUR_CADDY_COMPOSE=""
  CUR_CADDY_PROJECT=""
  HTTPS_PORT=""
  HTTP_PORT=""
  ADMIN_PORT=""
  CUR_CONFLICT_CONTAINER=""
  CUR_EXISTING_SITE=""
  CUR_LISTENER_PID=""
  RACE_CONTAINER=""
}

cleanup_all() {
  cleanup_instance
  if [ -n "${TMP:-}" ] && [ -d "${TMP:-}" ]; then rm -rf "$TMP"; fi
}
trap cleanup_all EXIT

require_tool() {
  command -v "$1" >/dev/null 2>&1 || die "required tool not found: $1"
}

compose_port() { # compose_port <service> <container port>
  local mapping
  mapping=$(dc port "$1" "$2" 2>/dev/null | head -n 1 || true)
  [ -n "$mapping" ] || die "docker compose did not publish $1:$2"
  printf '%s\n' "${mapping##*:}"
}

refresh_proxy_ports() {
  HTTP_PORT=$(docker port "$CUR_PROXY_CONTAINER" 80 2>/dev/null | head -n 1 | sed 's/.*://' || true)
  HTTPS_PORT=$(docker port "$CUR_PROXY_CONTAINER" 443 2>/dev/null | head -n 1 | sed 's/.*://' || true)
  ADMIN_PORT=$(docker port "$CUR_PROXY_CONTAINER" 2019 2>/dev/null | head -n 1 | sed 's/.*://' || true)
  [ -n "$HTTPS_PORT" ] || die "proxy container $CUR_PROXY_CONTAINER did not publish HTTPS"
}

local_address() { # an address of this machine other than 127.0.0.1, for a listener that is not on loopback
  python3 - <<'PY'
import socket
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
try:
    s.connect(("198.51.100.1", 9))
    ip = s.getsockname()[0]
except OSError:
    ip = ""
finally:
    s.close()
print("" if ip.startswith("127.") else ip)
PY
}

start_non_accepting_listener() { # start_non_accepting_listener <address>; sets HTTPS_PORT
  local address=$1 ready="$TMP/listener.ready"
  rm -f "$ready"
  python3 - "$address" "$ready" >/dev/null 2>&1 <<'PY' &
import socket, sys, time
s = socket.socket()
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind((sys.argv[1], 0))
s.listen(0)
with open(sys.argv[2], "w") as f:
    f.write(str(s.getsockname()[1]))
time.sleep(300)
PY
  CUR_LISTENER_PID=$!
  wait_until "non-accepting listener on $address" 10 test -s "$ready"
  HTTPS_PORT=$(cat "$ready")
  rm -f "$ready"
}

wait_until() { # wait_until <description> <seconds> <command...>
  local desc=$1 limit=$2
  shift 2
  local deadline=$(( $(date +%s) + limit ))
  while [ "$(date +%s)" -lt "$deadline" ]; do
    if "$@" >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.5
  done
  die "timed out waiting for $desc"
}

generate_certs() {
  local ca_dir="$TMP/ca"
  mkdir -p "$ca_dir" "$TMP/certs/proxy" "$TMP/certs/probe"
  (
    cd "$ca_dir"
    openssl req -x509 -newkey rsa:2048 -nodes -keyout ca.key -out ca.crt -days 2 \
      -subj "/CN=ZeroStack Install Smoke CA" >/dev/null 2>&1
    openssl req -newkey rsa:2048 -nodes -keyout server.key -out server.csr \
      -subj "/CN=$PANEL_HOST" >/dev/null 2>&1
    printf 'subjectAltName=DNS:%s,DNS:%s,DNS:%s,DNS:%s,DNS:%s\nbasicConstraints=CA:FALSE\nkeyUsage=digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\n' \
      "$PANEL_HOST" "$SITE_HOST" "$PREVIEW_HOST" "p.$PANEL_HOST" "$OTHER_HOST" > ext.cnf
    openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
      -out server.crt -days 2 -sha256 -extfile ext.cnf >/dev/null 2>&1
  )
  cp "$ca_dir/server.crt" "$ca_dir/server.key" "$TMP/certs/proxy/"
  cp "$ca_dir/ca.crt" "$TMP/certs/probe/"
  chmod 755 "$TMP" "$TMP/certs" "$TMP/certs/proxy" "$TMP/certs/probe"
  chmod 644 "$TMP/certs/proxy/server.crt" "$TMP/certs/proxy/server.key" "$TMP/certs/probe/ca.crt"
  CA_CERT="$TMP/certs/probe/ca.crt"
  CERTS_PROXY_DIR="$TMP/certs/proxy"
  PROBE_DIR="$TMP/certs/probe"
}

assert_plan_container_names() { # assert_plan_container_names <label> <plan log>
  local label=$1 log=$2 line plan_control plan_origin ps actual_control actual_origin
  line=$(grep -m1 "Start ZeroStack containers on network" "$log" || true)
  [ -n "$line" ] || die "[$label] plan does not list the ZeroStack containers"
  plan_control=$(printf '%s\n' "$line" | sed -n 's/.* as \([^ ][^ ]*\) and \([^ ][^ ]*\)$/\1/p')
  plan_origin=$(printf '%s\n' "$line" | sed -n 's/.* as \([^ ][^ ]*\) and \([^ ][^ ]*\)$/\2/p')
  ps=$(dc ps --format '{{.Name}} {{.Service}}' 2>/dev/null || true)
  actual_control=$(printf '%s\n' "$ps" | awk '$2 == "control" {print $1; exit}')
  actual_origin=$(printf '%s\n' "$ps" | awk '$2 == "origin" {print $1; exit}')
  [ -n "$plan_control" ] && [ "$plan_control" = "$actual_control" ] \
    || die "[$label] plan control name '$plan_control' does not match docker compose ps '$actual_control'"
  [ -n "$plan_origin" ] && [ "$plan_origin" = "$actual_origin" ] \
    || die "[$label] plan origin name '$plan_origin' does not match docker compose ps '$actual_origin'"
  ok "[$label] plan container names match docker compose ps ($actual_control, $actual_origin)"
}

container_ids() { # container_ids <service>
  dc ps -q "$1" 2>/dev/null | head -n 1 || true
}

health_status() { # health_status <service>
  local cid st
  cid=$(container_ids "$1")
  if [ -z "$cid" ]; then
    echo missing
    return 0
  fi
  st=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$cid" 2>/dev/null || true)
  [ -n "$st" ] || st=missing
  echo "$st"
}

started_at() { # started_at <service>
  local cid
  cid=$(container_ids "$1")
  [ -n "$cid" ] || return 1
  docker inspect -f '{{.State.StartedAt}}' "$cid"
}

wait_healthy() { # wait_healthy <service> <seconds>
  local svc=$1 limit=$2
  local deadline=$(( $(date +%s) + limit )) st=starting
  while [ "$(date +%s)" -lt "$deadline" ]; do
    st=$(health_status "$svc")
    if [ "$st" = healthy ]; then
      ok "$svc healthcheck healthy"
      return 0
    fi
    sleep 1
  done
  die "$svc healthcheck not healthy after ${limit}s (last status: $st)"
}

wait_restarted_healthy() { # wait_restarted_healthy <service> <old start> <seconds>
  local svc=$1 old=$2 limit=$3
  local deadline=$(( $(date +%s) + limit )) cur="" st=starting
  while [ "$(date +%s)" -lt "$deadline" ]; do
    cur=$(started_at "$svc" || true)
    st=$(health_status "$svc")
    if [ -n "$cur" ] && [ "$cur" != "$old" ] && [ "$st" = healthy ]; then
      ok "$svc restarted and healthcheck healthy"
      return 0
    fi
    sleep 1
  done
  die "$svc did not restart healthy after ${limit}s (status: $st)"
}

panel_code() { # panel_code <path>
  curl -s --noproxy '*' -o /dev/null -w '%{http_code}' --max-time 5 \
    --cacert "$CA_CERT" --connect-to "$PANEL_HOST:443:127.0.0.1:$HTTPS_PORT" \
    "https://$PANEL_HOST$1" 2>/dev/null || true
}

site_serves() {
  local body
  body=$(curl -s --noproxy '*' --max-time 5 --cacert "$CA_CERT" \
    --connect-to "$SITE_HOST:443:127.0.0.1:$HTTPS_PORT" "https://$SITE_HOST/" 2>/dev/null || true)
  case "$body" in
    *"$SITE_MARKER"*) return 0 ;;
    *) return 1 ;;
  esac
}

panel_healthy() { [ "$(panel_code /api/health)" = 200 ]; }

site_form_helper_serves() {
  local body
  body=$(curl -s --noproxy '*' --max-time 5 --cacert "$CA_CERT" \
    --connect-to "$SITE_HOST:443:127.0.0.1:$HTTPS_PORT" "https://$SITE_HOST/_zerostack/form-helper.js" 2>/dev/null || true)
  case "$body" in
    *"/_zerostack/form/token"*) return 0 ;;
    *) return 1 ;;
  esac
}

traffic_is_counted() {
  panel -b "$CUR_DIR/cookies" "https://$PANEL_HOST/api/dashboard" | python3 -c '
import json, sys
d = json.load(sys.stdin)
sys.exit(0 if d["traffic"]["week"]["requests"] > 0 else 1)'
}

# The requests to the site are in the panel: control reaches the counters of origin, which are in no network
# that others share.
check_traffic() { # check_traffic <label>
  local label=$1 before
  before=$(started_at control)
  dc restart control >/dev/null 2>&1 # it reads them at its start, then once a minute
  wait_restarted_healthy control "$before" 60
  wait_until "[$label] requests in the panel" 30 traffic_is_counted
  if [ -n "${CUR_NETWORK:-}" ] && docker run --rm --network "$CUR_NETWORK" caddy:2.10 \
    wget -q -T 3 -O /dev/null http://zerostack-origin:8091/traffic >/dev/null 2>&1; then
    die "[$label] the counters of origin are open to the network of the web server"
  fi
  ok "[$label] requests are counted in the panel, and the counters are private"
}

assert_spoofed_xff_cannot_bypass_limit() { # <label> <network> <target>
  local label=$1 network=$2 target=$3 i code
  for i in 1 2 3 4 5 6; do
    code=$(docker run --rm --network "$network" --entrypoint /usr/bin/curl caddy:2.10 \
      -sS -o /dev/null -w '%{http_code}' --max-time 10 \
      -H "Host: $PANEL_HOST" -H "Origin: https://$PANEL_HOST" -H 'Content-Type: application/json' \
      -H "X-Forwarded-For: 198.51.$i.10" \
      -d '{"username":"'"$ADMIN_USER"'","password":"wrong password 12345"}' \
      "http://$target:8080/api/session" 2>/dev/null || true)
    if [ "$i" -le 5 ]; then
      [ "$code" = 401 ] || die "[$label] same-network spoof request $i returned HTTP $code (want 401)"
    else
      [ "$code" = 429 ] || die "[$label] same-network container spoofed X-Forwarded-For and bypassed the login rate limit (HTTP $code, want 429)"
    fi
  done
  ok "[$label] same-network container cannot spoof X-Forwarded-For to bypass the login rate limit"
}

enable_forms_and_check() { # enable_forms_and_check <label> <site id> <csrf>
  local label=$1 siteid=$2 csrf=$3 code version body
  code=$(panel -X PUT -b "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H "X-CSRF-Token: $csrf" \
    -H 'Content-Type: application/json' -d '{"enabled":true}' \
    -o "$CUR_DIR/forms-unversioned.json" -w '%{http_code}' "https://$PANEL_HOST/api/sites/$siteid/forms" || true)
  [ "$code" = 409 ] || die "[$label] enabling forms without a version returned HTTP $code (want 409): $(cat "$CUR_DIR/forms-unversioned.json" 2>/dev/null || true)"
  code=$(panel -b "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" \
    -o "$CUR_DIR/forms-get.json" -w '%{http_code}' "https://$PANEL_HOST/api/sites/$siteid/forms" || true)
  [ "$code" = 200 ] || die "[$label] reading forms returned HTTP $code: $(cat "$CUR_DIR/forms-get.json" 2>/dev/null || true)"
  version=$(api_version "$(cat "$CUR_DIR/forms-get.json")" version)
  body=$(api_with_version '{"enabled":true}' "$version")
  code=$(panel -X PUT -b "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H "X-CSRF-Token: $csrf" \
    -H 'Content-Type: application/json' -d "$body" \
    -o "$CUR_DIR/forms.json" -w '%{http_code}' "https://$PANEL_HOST/api/sites/$siteid/forms" || true)
  [ "$code" = 200 ] || die "[$label] enabling forms returned HTTP $code: $(cat "$CUR_DIR/forms.json" 2>/dev/null || true)"
  wait_until "[$label] /_zerostack/form-helper.js through proxy" 60 site_form_helper_serves
  ok "[$label] form helper served through the proxy at /_zerostack/form-helper.js"
  check_traffic "$label"
}

preview_host_from_env() {
  sed -n 's/^ZEROSTACK_PREVIEW_HOST=//p' "$CUR_DIR/.env" | head -n 1
}

preview_ok() { # preview_ok <preview host> <url> <cookie jar>
  local host=$1 url=$2 jar=$3 body
  body=$(curl -sS -L --noproxy '*' --max-time 10 --cacert "$CA_CERT" \
    --connect-to "$host:443:127.0.0.1:$HTTPS_PORT" -c "$jar" -b "$jar" "$url" 2>/dev/null || true)
  case "$body" in
    *"$SITE_MARKER"*) return 0 ;;
    *) return 1 ;;
  esac
}

check_preview() { # check_preview <label> <site id> <csrf>
  local label=$1 siteid=$2 csrf=$3 host code url jar="$CUR_DIR/preview-cookies" bad_url bad_code
  host=$(preview_host_from_env)
  [ -n "$host" ] && [ "$host" != off ] || die "[$label] preview host is not enabled in .env"
  code=$(panel -X POST -b "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H "X-CSRF-Token: $csrf" \
    -H 'Content-Type: application/json' -d '{}' -o "$CUR_DIR/preview.json" -w '%{http_code}' \
    "https://$PANEL_HOST/api/sites/$siteid/preview" || true)
  [ "$code" = 200 ] || die "[$label] creating a preview link returned HTTP $code: $(cat "$CUR_DIR/preview.json" 2>/dev/null || true)"
  url=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("url",""))' "$CUR_DIR/preview.json")
  [ -n "$url" ] || die "[$label] preview response has no url: $(cat "$CUR_DIR/preview.json" 2>/dev/null || true)"
  rm -f "$jar"
  wait_until "[$label] preview link opens through proxy" 30 preview_ok "$host" "$url" "$jar"
  # A preview link opens once (and for two minutes): later checks use the preview cookie it set.
  cp "$jar" "$CUR_DIR/preview-session-cookies"
  [ "$(curl -sS -o /dev/null -w '%{http_code}' --noproxy '*' --max-time 10 --cacert "$CA_CERT" \
    --connect-to "$host:443:127.0.0.1:$HTTPS_PORT" "$url" 2>/dev/null || true)" = 404 ] \
    || die "[$label] a preview link opened a second time"
  rm -f "$jar"
  bad_code=$(curl -sS -o "$CUR_DIR/preview-unsigned.html" -w '%{http_code}' --noproxy '*' --max-time 10 --cacert "$CA_CERT" \
    --connect-to "$host:443:127.0.0.1:$HTTPS_PORT" "https://$host/" 2>/dev/null || true)
  [ "$bad_code" = 404 ] || die "[$label] preview host without a signed link answered HTTP $bad_code"
  if grep -q "$SITE_MARKER" "$CUR_DIR/preview-unsigned.html" 2>/dev/null; then
    die "[$label] preview host served the site without a signed link"
  fi
  bad_url=$(python3 - "$url" <<'PY'
import sys
from urllib.parse import urlsplit, urlunsplit
u = urlsplit(sys.argv[1])
parts = u.path.split("/")
for i in range(len(parts) - 1, -1, -1):
    if parts[i]:
        seg = parts[i]
        parts[i] = seg[:-1] + ("A" if seg[-1] != "A" else "B")
        break
print(urlunsplit((u.scheme, u.netloc, "/".join(parts), u.query, u.fragment)))
PY
)
  bad_code=$(curl -sS -o "$CUR_DIR/preview-tampered.html" -w '%{http_code}' --noproxy '*' --max-time 10 --cacert "$CA_CERT" \
    --connect-to "$host:443:127.0.0.1:$HTTPS_PORT" "$bad_url" 2>/dev/null || true)
  [ "$bad_code" = 404 ] || die "[$label] tampered preview link answered HTTP $bad_code"
  if grep -q "$SITE_MARKER" "$CUR_DIR/preview-tampered.html" 2>/dev/null; then
    die "[$label] tampered preview link served the site"
  fi
  ok "[$label] preview link opens once through the proxy over HTTPS; a second open, unsigned and tampered links are refused"
}

host_code() { # host_code <host>
  local host=$1
  curl -sS --noproxy '*' --max-time 10 --cacert "$CA_CERT" \
    --connect-to "$host:443:127.0.0.1:$HTTPS_PORT" -o /dev/null -w '%{http_code}' \
    "https://$host/" 2>/dev/null || echo 000
}

preview_host_case() {
  local preview
  preview=$(preview_host_from_env)
  [ -n "$preview" ] && [ "$preview" != off ] || { echo ""; return; }
  echo "$preview"
}

preview_link_serves() {
  # The preview cookie from check_preview (links open only once) reaches the site through the
  # preview route while that route exists.
  local host jar="$CUR_DIR/preview-session-cookies" body
  host=$(preview_host_case)
  [ -n "$host" ] && [ -f "$jar" ] || return 1
  body=$(curl -sS --noproxy '*' --max-time 10 --cacert "$CA_CERT" \
    --connect-to "$host:443:127.0.0.1:$HTTPS_PORT" -b "$jar" "https://$host/" 2>/dev/null || true)
  case "$body" in
    *"$SITE_MARKER"*) return 0 ;;
    *) return 1 ;;
  esac
}

# After the routes are removed, panel, site and preview hosts must fall to the proxy's
# existing 404 (no route to ZeroStack), not to an upstream that answers or is gone (502).
zero_routes_gone() {
  local preview
  preview=$(preview_host_case)
  [ -n "$preview" ] || return 1
  [ "$(host_code "$PANEL_HOST")" = 404 ] || return 1
  [ "$(host_code "$SITE_HOST")" = 404 ] || return 1
  [ "$(host_code "$preview")" = 404 ] || return 1
  if site_serves; then return 1; fi
  if preview_link_serves; then return 1; fi
  return 0
}

# Restarting control rebuilds the site and preview routes from the database; the panel
# route is not in the database and must stay absent.
zero_site_routes_back() {
  local preview
  preview=$(preview_host_case)
  [ -n "$preview" ] || return 1
  [ "$(host_code "$PANEL_HOST")" = 404 ] || return 1
  if ! site_serves; then return 1; fi
  if ! preview_link_serves; then return 1; fi
  return 0
}

same_json() { # same_json <json> <json>
  python3 -c 'import json,sys; sys.exit(0 if json.loads(sys.argv[1]) == json.loads(sys.argv[2]) else 1)' "$1" "$2"
}

start_existing_site() {
  CUR_EXISTING_SITE="${CUR_PROJECT}-existing-site"
  mkdir -p "$TMP/existing-site"
  chmod 755 "$TMP/existing-site"
  printf '<!doctype html><html><head><title>Existing</title></head><body><h1>%s</h1></body></html>\n' "$EXISTING_SITE_MARKER" > "$TMP/existing-site/index.html"
  chmod 644 "$TMP/existing-site/index.html"
  docker run -d --name "$CUR_EXISTING_SITE" --network "$CUR_NETWORK" --network-alias existing-site \
    -v "$TMP/existing-site:/usr/share/nginx/html:ro" nginx:alpine >/dev/null
  wait_until "existing site container running" 30 container_running "$CUR_EXISTING_SITE"
}

existing_site_serves() {
  local body
  body=$(curl -sS --noproxy '*' --max-time 5 --cacert "$CA_CERT" \
    --connect-to "$OTHER_HOST:443:127.0.0.1:$HTTPS_PORT" "https://$OTHER_HOST/" 2>/dev/null || true)
  case "$body" in
    *"$EXISTING_SITE_MARKER"*) return 0 ;;
    *) return 1 ;;
  esac
}

write_existing_traefik_site_route() { # <fixture dir>
  cat > "$1/dynamic/existing.yml" <<YAML
http:
  routers:
    existing-other:
      rule: "Host(\`$OTHER_HOST\`)"
      entryPoints: [websecure]
      service: existing-other
      tls: {}
  services:
    existing-other:
      loadBalancer:
        servers:
          - url: "http://existing-site:80"
YAML
  chmod 644 "$1/dynamic/existing.yml"
}

other_host_response() {
  curl -sS --noproxy '*' --max-time 5 --cacert "$CA_CERT" \
    --connect-to "$OTHER_HOST:443:127.0.0.1:$HTTPS_PORT" -w '\nHTTP %{http_code}' \
    "https://$OTHER_HOST/" 2>/dev/null || true
}

caddy_autosave_clean() {
  local saved
  saved=$(docker exec "$CUR_PROXY_CONTAINER" cat /config/caddy/autosave.json 2>/dev/null) || return 1
  [ -n "$saved" ] || return 1
  if printf '%s' "$saved" | grep -qE '"zero-panel"|"zerostack-site-|"zerostack-cert-'; then
    return 1
  fi
  return 0
}

doc_stop_control() { # <label>
  local label=$1
  local out="$TMP/$label-stop-control.log"
  if ! (cd "$CUR_DIR" && dc stop control) >"$out" 2>&1; then
    cat "$out" >&2
    die "[$label] docker compose stop control failed"
  fi
}

doc_admin_remove_routes() { # <label>; sets REMOVE_ROUTES_LOG
  local label=$1
  REMOVE_ROUTES_LOG="$TMP/$label-remove-routes.log"
  if ! (cd "$CUR_DIR" && dc run --rm --no-deps control admin remove-routes --yes) >"$REMOVE_ROUTES_LOG" 2>&1; then
    cat "$REMOVE_ROUTES_LOG" >&2
    die "[$label] admin remove-routes failed"
  fi
}

doc_compose_down() { # <label>
  local label=$1
  local out="$TMP/$label-compose-down.log"
  if ! (cd "$CUR_DIR" && dc down) >"$out" 2>&1; then
    cat "$out" >&2
    die "[$label] docker compose down failed"
  fi
}

panel() {
  curl -sS --noproxy '*' --cacert "$CA_CERT" \
    --connect-to "$PANEL_HOST:443:127.0.0.1:$HTTPS_PORT" "$@"
}

caddy_admin_curl() {
  docker run --rm --network "$CUR_ADMIN_NETWORK" --entrypoint /usr/bin/curl caddy:2.10 -sS "$@"
}

caddy_admin_ready() {
  [ "$(caddy_admin_curl -o /dev/null -w '%{http_code}' --max-time 3 \
    "http://caddy-admin:2019/config/" 2>/dev/null || true)" = 200 ]
}

proxy_https_ready() {
  local code
  code=$(curl -s -k --noproxy '*' -o /dev/null -w '%{http_code}' --max-time 3 \
    --connect-to "$PANEL_HOST:443:127.0.0.1:$HTTPS_PORT" "https://$PANEL_HOST/api/health" 2>/dev/null || true)
  [ -n "$code" ] && [ "$code" != 000 ]
}

start_proxy() { # start_proxy <caddy|traefik>
  local proxy=$1
  CUR_PROXY_CONTAINER="${CUR_PROJECT}-proxy"
  case "$proxy" in
    caddy)
      cat > "$CUR_DIR/Caddyfile" <<CADDYFILE
{
	admin caddy-admin:2019 {
		origins caddy-admin:2019
	}
}
https://$PANEL_HOST {
	tls /certs/server.crt /certs/server.key
	reverse_proxy zerostack-control:8080
}
CADDYFILE
      chmod 644 "$CUR_DIR/Caddyfile"
      docker create --name "$CUR_PROXY_CONTAINER" --network "$CUR_ADMIN_NETWORK" --network-alias caddy-admin \
        -p "127.0.0.1::443" \
        -v "$CUR_DIR/Caddyfile:/etc/caddy/Caddyfile:ro" -v "$CERTS_PROXY_DIR:/certs:ro" \
        caddy:2.10 caddy run --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null
      docker network connect --alias caddy "$CUR_NETWORK" "$CUR_PROXY_CONTAINER"
      docker start "$CUR_PROXY_CONTAINER" >/dev/null
      refresh_proxy_ports
      wait_until "caddy admin API" 30 caddy_admin_ready
      ;;
    traefik)
      local dyn="$CUR_DIR/traefik/dynamic"
      mkdir -p "$dyn"
      chmod 755 "$CUR_DIR" "$CUR_DIR/traefik"
      # Control runs as UID 65532 and writes zerostack-*.yml directly into this watched dir.
      chmod 777 "$dyn"
      cat > "$dyn/panel.yml" <<PANELFILE
http:
  routers:
    zerostack-panel:
      rule: Host(\`$PANEL_HOST\`)
      entryPoints: [websecure]
      service: zerostack-panel
      tls: {}
  services:
    zerostack-panel:
      loadBalancer:
        servers: [{url: "http://zerostack-control:8080"}]
PANELFILE
      cat > "$dyn/certs.yml" <<CERTSFILE
tls:
  certificates:
    - certFile: /certs/server.crt
      keyFile: /certs/server.key
CERTSFILE
      chmod 644 "$dyn/panel.yml" "$dyn/certs.yml"
      docker run -d --name "$CUR_PROXY_CONTAINER" --network "$CUR_NETWORK" --network-alias traefik \
        -p "127.0.0.1::443" \
        -v "$dyn:/dyn" -v "$CERTS_PROXY_DIR:/certs:ro" \
        traefik:v3.6 --providers.file.directory=/dyn --providers.file.watch=true \
        --entrypoints.websecure.address=:443 --log.level=ERROR >/dev/null
      refresh_proxy_ports
      ;;
    *) die "unknown proxy $proxy" ;;
  esac
  wait_until "$proxy HTTPS listener" 45 proxy_https_ready
}

write_env_and_override() { # write_env_and_override <caddy|traefik>
  local proxy=$1
  local secret
  secret=$(openssl rand -base64 32 | tr -d '\r\n')
  cat > "$CUR_DIR/.env" <<ENVFILE
ZEROSTACK_PANEL_HOST=$PANEL_HOST
ZEROSTACK_SECRET_KEY=$secret
ZEROSTACK_TRUSTED_PROXIES=$proxy
ZEROSTACK_PUBLIC_IPS=127.0.0.1
ZEROSTACK_BUSINESS_TZ=UTC
ZEROSTACK_MAIL_TIME=09:00
ZEROSTACK_PREVIEW_HOST=off
ZEROSTACK_PROBE_CA_FILE=/certs/ca.crt
ZEROSTACK_LOG_FORMAT=text
ZEROSTACK_LOG_LEVEL=info
ENVFILE
  if [ "$proxy" = traefik ]; then
    cat >> "$CUR_DIR/.env" <<ENVFILE
ZEROSTACK_TRAEFIK_ENTRYPOINTS=websecure
ZEROSTACK_TRAEFIK_CERT_RESOLVER=
ZEROSTACK_TRAEFIK_API=
TRAEFIK_DYNAMIC_DIR=$CUR_DIR/traefik/dynamic
ENVFILE
  fi
  if [ "$proxy" = caddy ]; then
    cat >> "$CUR_DIR/.env" <<ENVFILE
ZEROSTACK_CADDY_ADMIN_NETWORK=$CUR_ADMIN_NETWORK
ZEROSTACK_CADDY_ADMIN=http://caddy-admin:2019
ENVFILE
  fi
  cat > "$CUR_DIR/override.yml" <<OVERRIDEFILE
services:
  control:
    image: $IMAGE
    volumes:
      - $PROBE_DIR:/certs:ro
    extra_hosts:
      - "$SITE_HOST:127.0.0.1"
  origin:
    image: $IMAGE
networks:
  proxy:
    name: $CUR_NETWORK
OVERRIDEFILE
  if [ "$proxy" = caddy ]; then
    cat >> "$CUR_DIR/override.yml" <<OVERRIDEFILE
  caddy_admin:
    name: $CUR_ADMIN_NETWORK
    external: true
OVERRIDEFILE
  fi
  chmod 644 "$CUR_DIR/.env" "$CUR_DIR/override.yml"
}

extract_setup_code() {
  local cid logs token
  cid=$(container_ids control)
  [ -n "$cid" ] || return 1
  logs=$(docker logs "$cid" 2>&1 || true)
  token=$(printf '%s\n' "$logs" | grep -oE 'setup_code[=": ]+[A-Za-z0-9_-]+' | head -n 1 | sed -E 's/^setup_code[=": ]+//' || true)
  [ -n "$token" ] || return 1
  printf '%s' "$token"
}

wait_setup_code() {
  SETUP_CODE=$(extract_setup_code) || return 1
  [ -n "$SETUP_CODE" ]
}

run_example() { # run_example <caddy|traefik>
  local proxy=$1
  CUR_PROJECT="zs-smoke-$proxy-$$-$RANDOM"
  CUR_DIR="$TMP/$proxy"
  mkdir -p "$CUR_DIR"
  chmod 755 "$CUR_DIR"
  cp "$ROOT/deploy/compose/$proxy/compose.yml" "$CUR_DIR/compose.yml"
  CUR_NETWORK="${CUR_PROJECT}-net"
  docker network create "$CUR_NETWORK" >/dev/null
  if [ "$proxy" = caddy ]; then
    CUR_ADMIN_NETWORK="${CUR_PROJECT}-caddy-admin"
    docker network create --internal "$CUR_ADMIN_NETWORK" >/dev/null
  fi
  SUBNET=$(docker network inspect -f '{{(index .IPAM.Config 0).Subnet}}' "$CUR_NETWORK" 2>/dev/null || true)
  [ -n "$SUBNET" ] || SUBNET="0.0.0.0/0"

  write_env_and_override "$proxy"
  start_proxy "$proxy"
  if [ "$proxy" = caddy ]; then
    if docker run --rm --network "$CUR_NETWORK" --entrypoint /usr/bin/curl caddy:2.10 -sS --max-time 3 "http://caddy:2019/config/" >/dev/null 2>&1; then
      die "[$proxy] Caddy admin API is reachable from the shared proxy network"
    fi
    ok "[$proxy] Caddy admin API is not reachable from the shared proxy network"
  fi
  log "[$proxy] project=$CUR_PROJECT https=127.0.0.1:$HTTPS_PORT"

  if ! dc up -d >"$CUR_DIR/up.log" 2>&1; then
    cat "$CUR_DIR/up.log" >&2
    die "[$proxy] docker compose up failed"
  fi
  wait_healthy control 150
  wait_healthy origin 150

  wait_until "panel HTTPS /api/health" 60 panel_healthy
  ok "[$proxy] panel reachable through proxy over HTTPS with the local CA"

  wait_until "first-install setup code in control logs" 30 wait_setup_code
  local code
  code=$(panel -c "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H 'Content-Type: application/json' \
    -d "{\"token\":\"$SETUP_CODE\",\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASSWORD\"}" \
    -o "$CUR_DIR/setup.json" -w '%{http_code}' "https://$PANEL_HOST/api/setup" || true)
  [ "$code" = 200 ] || die "[$proxy] first-install setup returned HTTP $code: $(cat "$CUR_DIR/setup.json" 2>/dev/null || true)"
  grep -q '"authenticated":true' "$CUR_DIR/setup.json" || die "[$proxy] setup response missing authenticated"
  CSRF=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["csrf_token"])' "$CUR_DIR/setup.json")
  [ -n "$CSRF" ] || die "[$proxy] setup response missing csrf_token"
  ok "[$proxy] first admin created through the setup token"
  assert_spoofed_xff_cannot_bypass_limit "$proxy" "$CUR_NETWORK" zerostack-control

  code=$(panel -b "$CUR_DIR/cookies" -c "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H "X-CSRF-Token: $CSRF" \
    -F "name=Install Smoke" -F "domain=$SITE_HOST" -F "expires_on=2030-01-01" -F "file=@$TMP/site.zip" \
    -o "$CUR_DIR/site.json" -w '%{http_code}' "https://$PANEL_HOST/api/sites" || true)
  [ "$code" = 201 ] || die "[$proxy] create site returned HTTP $code: $(cat "$CUR_DIR/site.json" 2>/dev/null || true)"
  SITE_ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["site"]["id"])' "$CUR_DIR/site.json")
  [ -n "$SITE_ID" ] || die "[$proxy] site response missing id"
  ok "[$proxy] site $SITE_ID published"

  wait_until "site HTTPS through $proxy" 120 site_serves
  ok "[$proxy] site fetched through proxy over HTTPS with the local CA"
  enable_forms_and_check "$proxy" "$SITE_ID" "$CSRF"

  local old_control old_origin
  old_control=$(started_at control)
  old_origin=$(started_at origin)
  dc restart control origin >/dev/null
  wait_restarted_healthy control "$old_control" 150
  wait_restarted_healthy origin "$old_origin" 150

  local login_code
  login_code=$(panel -c "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H 'Content-Type: application/json' \
    -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASSWORD\"}" \
    -o "$CUR_DIR/login.json" -w '%{http_code}' "https://$PANEL_HOST/api/session" || true)
  [ "$login_code" = 200 ] || die "[$proxy] login after restart returned HTTP $login_code"
  CSRF=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["csrf_token"])' "$CUR_DIR/login.json")
  code=$(panel -b "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -o "$CUR_DIR/sites.json" -w '%{http_code}' "https://$PANEL_HOST/api/sites" || true)
  [ "$code" = 200 ] || die "[$proxy] sites list after restart returned HTTP $code"
  if ! python3 - "$CUR_DIR/sites.json" "$SITE_ID" <<'PY'
import json, sys
data = json.load(open(sys.argv[1]))
assert any(s.get("id") == sys.argv[2] for s in data.get("sites", [])), data
PY
  then
    die "[$proxy] published site missing after restart"
  fi
  wait_until "site HTTPS after restart" 60 site_serves
  ok "[$proxy] admin, session and published site survived restart (data on volumes)"

  cleanup_instance
  ok "[$proxy] instance cleaned up (project containers/volumes, network, proxy container)"
}

run_installer() {
  local proxy=standalone http_port code before out
  CUR_PROJECT="zs-smoke-$proxy-$$-$RANDOM"
  CUR_DIR="$TMP/$proxy"
  HTTPS_PORT=0
  http_port=0
  log "[$proxy] project=$CUR_PROJECT"
  installer_env() { # <path_prefix> <fail_mode> <race_port> <race_container> <installer args...>
    local prefix=$1 fail=$2 race=$3 race_container=$4
    shift 4
    env PATH="${prefix:+$prefix:}$PATH" COMPOSE_PROJECT_NAME="$CUR_PROJECT" ZEROSTACK_IMAGE="$IMAGE" ZEROSTACK_HTTP_PORT="$http_port" ZEROSTACK_HTTPS_PORT="$HTTPS_PORT" \
      ZEROSTACK_CADDY_OPTION=local_certs ZS_SMOKE_FAIL_COMPOSE="$fail" ZS_SMOKE_RACE_PORT="$race" ZS_SMOKE_RACE_CONTAINER="$race_container" \
      bash -s -- --source "$ROOT" --dir "$CUR_DIR" --ip 203.0.113.10 "$@" <"$ROOT/deploy/install.sh"
  }
  installer() { installer_env "" "" "" "" "$@"; }

  # What it must refuse, without leaving anything behind.
  if installer --domain "not a domain" --yes >"$TMP/refused.log" 2>&1 || [ -e "$CUR_DIR" ]; then die "[$proxy] accepted a wrong domain"; fi
  local busy_port_file="$TMP/busy-http.port"
  rm -f "$busy_port_file"
  python3 - "$busy_port_file" >/dev/null 2>&1 <<'PY' &
import http.server, sys
class Handler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, fmt, *args):
        pass
httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
with open(sys.argv[1], "w") as f:
    f.write(str(httpd.server_address[1]))
httpd.serve_forever()
PY
  local busy=$!
  wait_until "a busy HTTP port" 10 test -s "$busy_port_file"
  HTTPS_PORT=$(cat "$busy_port_file")
  if installer --domain "$PANEL_HOST" --yes >"$TMP/refused.log" 2>&1 || [ -e "$CUR_DIR" ]; then kill "$busy"; die "[$proxy] accepted a port in use"; fi
  kill "$busy"
  wait "$busy" 2>/dev/null || true
  grep -q "is in use" "$TMP/refused.log" || die "[$proxy] did not say why: $(cat "$TMP/refused.log")"
  ok "[$proxy] refuses a wrong domain and a port in use"

  rm -f "$TMP/timewait.port"
  python3 - "$TMP/timewait.port" <<'PY'
import socket, sys, time
s = socket.socket()
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", 0))
port = s.getsockname()[1]
with open(sys.argv[1], "w") as f:
    f.write(str(port))
s.listen(1)
c = socket.create_connection(("127.0.0.1", port))
a, _ = s.accept()
a.close()
c.settimeout(1)
try:
    while c.recv(4096):
        pass
except OSError:
    pass
c.close()
s.close()
time.sleep(0.1)
PY
  HTTPS_PORT=$(cat "$TMP/timewait.port")
  if ! installer --domain "$PANEL_HOST" --check >"$TMP/check-timewait.log" 2>&1; then
    cat "$TMP/check-timewait.log" >&2
    die "[$proxy] --check refused a port that only has TIME_WAIT left"
  fi
  [ ! -e "$CUR_DIR" ] || die "[$proxy] a refused check created the install folder"
  ok "[$proxy] --check accepts a port left in TIME_WAIT by a closed connection"

  local listener_ip first_key
  listener_ip=$(local_address)
  [ -n "$listener_ip" ] || die "[$proxy] no address other than 127.0.0.1 is available for the non-accepting listener test"
  start_non_accepting_listener "$listener_ip"
  if installer --domain "$PANEL_HOST" --yes >"$TMP/refused.log" 2>&1 || [ -e "$CUR_DIR" ]; then
    die "[$proxy] accepted a port held by a listener on $listener_ip:$HTTPS_PORT that accepts no connections"
  fi
  grep -q "is in use" "$TMP/refused.log" || die "[$proxy] did not report the non-accepting listener: $(cat "$TMP/refused.log")"
  if installer --domain "$PANEL_HOST" --check >"$TMP/check-busy.log" 2>&1; then
    die "[$proxy] --check accepted a port held by a non-accepting listener"
  fi
  grep -q "is in use" "$TMP/check-busy.log" || die "[$proxy] --check did not report the listener: $(cat "$TMP/check-busy.log")"
  [ ! -e "$CUR_DIR" ] || die "[$proxy] a refused check created the install folder"
  kill "$CUR_LISTENER_PID" >/dev/null 2>&1 || true
  wait "$CUR_LISTENER_PID" 2>/dev/null || true
  CUR_LISTENER_PID=""
  ok "[$proxy] finds a listener that accepts no connections, during install and --check"

  mkdir -p "$TMP/fakebin"
  cat > "$TMP/fakebin/docker" <<'WRAPPER'
#!/usr/bin/env bash
set -u
if [ "${1:-}" = "compose" ] && [ -n "${ZS_SMOKE_FAIL_COMPOSE:-}" ]; then
  has_up=0
  for arg in "$@"; do
    [ "$arg" = "up" ] && has_up=1
  done
  if [ "$has_up" = 1 ]; then
    if [ "$ZS_SMOKE_FAIL_COMPOSE" = "unhealthy" ]; then
      key=$(sed -n 's/^ZEROSTACK_SECRET_KEY=//p' .env 2>/dev/null | head -n 1)
      echo "Container zs-smoke-control-1 Starting" >&2
      echo "dependency failed to start: container control-1 is unhealthy (secret=$key setup_code=SmokeSecretSetupCode_1234567890)" >&2
      exit 1
    fi
    if [ "$ZS_SMOKE_FAIL_COMPOSE" = "race" ]; then
      # A host listener takes a free port between the installer's check and compose up;
      # shell environment overrides .env, so compose tries to publish the same port and fails.
      race_file="${ZS_SMOKE_RACE_PORT:?}"
      rm -f "$race_file" "$race_file.pid"
      python3 - "$race_file" >/dev/null 2>&1 <<'PY' &
import socket, sys, time
s = socket.socket()
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", 0))
s.listen(0)
with open(sys.argv[1], "w") as f:
    f.write(str(s.getsockname()[1]))
time.sleep(300)
PY
      echo "$!" > "$race_file.pid"
      while [ ! -s "$race_file" ]; do sleep 0.01; done
      export ZEROSTACK_HTTPS_PORT="127.0.0.1:$(cat "$race_file")"
    fi
  fi
fi
exec "$REAL_DOCKER" "$@"
WRAPPER
  chmod 755 "$TMP/fakebin/docker"
  RACE_CONTAINER="${CUR_PROJECT}-race"
  HTTPS_PORT=0
  http_port=0

  if installer_env "$TMP/fakebin" unhealthy "" "$RACE_CONTAINER" --domain "$PANEL_HOST" --yes >"$TMP/failed-unhealthy.log" 2>&1; then
    cat "$TMP/failed-unhealthy.log" >&2
    die "[$proxy] installer returned success on a failed compose up"
  fi
  grep -q "did not become healthy" "$TMP/failed-unhealthy.log" || die "[$proxy] a health failure was not named: $(cat "$TMP/failed-unhealthy.log")"
  grep -q "same command again" "$TMP/failed-unhealthy.log" || die "[$proxy] a failed start did not say how to continue: $(cat "$TMP/failed-unhealthy.log")"
  grep -q '\*\*\*' "$TMP/failed-unhealthy.log" || die "[$proxy] failed start output has no masked values: $(cat "$TMP/failed-unhealthy.log")"
  if grep -q "SmokeSecretSetupCode" "$TMP/failed-unhealthy.log"; then die "[$proxy] setup code leaked in the compose error"; fi
  first_key=$(sed -n 's/^ZEROSTACK_SECRET_KEY=//p' "$CUR_DIR/.env" | head -n 1)
  [ -n "$first_key" ] || die "[$proxy] no secret key was written before the failed start"
  if grep -Fq "$first_key" "$TMP/failed-unhealthy.log"; then die "[$proxy] secret key leaked in the compose error"; fi
  [ -f "$CUR_DIR/.zerostack-install-incomplete" ] || die "[$proxy] an unfinished installation has no continuation marker"
  [ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$CUR_PROJECT")" ] || die "[$proxy] a failed installation left containers"
  ok "[$proxy] a health failure is named, its error is masked and the attempt can continue"

  local race_file="$TMP/race.port" race_port
  rm -f "$race_file"
  if installer_env "$TMP/fakebin" race "$race_file" "$RACE_CONTAINER" --domain "$PANEL_HOST" --yes >"$TMP/failed-start.log" 2>&1; then
    cat "$TMP/failed-start.log" >&2
    die "[$proxy] installer returned success when compose could not bind the port"
  fi
  race_port=$(cat "$race_file")
  CUR_LISTENER_PID=$(cat "$race_file.pid")
  kill "$CUR_LISTENER_PID" >/dev/null 2>&1 || true
  wait "$CUR_LISTENER_PID" 2>/dev/null || true
  CUR_LISTENER_PID=""
  sleep 0.3
  grep -q "could not start the containers" "$TMP/failed-start.log" || die "[$proxy] a compose start failure was not named: $(cat "$TMP/failed-start.log")"
  grep -q "same command again" "$TMP/failed-start.log" || die "[$proxy] a compose failure did not say how to continue: $(cat "$TMP/failed-start.log")"
  grep -Eq "address already in use|ports are not available|failed to bind|port is already allocated" "$TMP/failed-start.log" || die "[$proxy] the real compose error was not shown: $(cat "$TMP/failed-start.log")"
  grep -q "$race_port" "$TMP/failed-start.log" || die "[$proxy] the conflicting port number was masked out of the compose error: $(cat "$TMP/failed-start.log")"
  [ -f "$CUR_DIR/.zerostack-install-incomplete" ] || die "[$proxy] a compose failure lost its continuation marker"
  [ "$(sed -n 's/^ZEROSTACK_SECRET_KEY=//p' "$CUR_DIR/.env" | head -n 1)" = "$first_key" ] || die "[$proxy] a failed compose run changed the secret key"
  [ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$CUR_PROJECT")" ] || die "[$proxy] a compose failure left containers"
  docker volume inspect "${CUR_PROJECT}_control" >/dev/null 2>&1 || die "[$proxy] a failed compose run deleted its volume"
  ok "[$proxy] a compose start failure shows Docker's error, keeps volumes and can continue"

  out="$TMP/installer.log"
  installer --domain "$PANEL_HOST" --yes >"$out" 2>&1 || { cat "$out" >&2; die "[$proxy] installer failed"; }
  [ ! -e "$CUR_DIR/.zerostack-install-incomplete" ] || die "[$proxy] the finished installation kept its continuation marker"
  [ "$(sed -n 's/^ZEROSTACK_SECRET_KEY=//p' "$CUR_DIR/.env" | head -n 1)" = "$first_key" ] || die "[$proxy] continuing the installation changed the secret key"
  grep -q "Continuing the unfinished installation" "$out" || die "[$proxy] the continuing run did not say it was continuing: $(cat "$out")"
  HTTPS_PORT=$(compose_port caddy 443)
  HTTP_PORT=$(compose_port caddy 80)
  log "[$proxy] installed; Caddy published 127.0.0.1:$HTTPS_PORT (HTTPS)"
  ok "[$proxy] the same command continues a failed start without a new key"
  echo "services: {}" >"$CUR_DIR/override.yml"
  [ "$(python3 -c 'import os,sys; print(oct(os.stat(sys.argv[1]).st_mode & 0o777))' "$CUR_DIR/.env")" = 0o600 ] || die "[$proxy] .env is readable by others"
  SETUP_CODE=$(sed -n 's/.*one-time code: \([A-Za-z0-9_-]*\)$/\1/p' "$out")
  [ -n "$SETUP_CODE" ] || { cat "$out" >&2; die "[$proxy] no one-time code shown"; }
  grep -Eq "The one-time code is valid until [0-9]{2}:[0-9]{2} UTC\." "$out" || { cat "$out" >&2; die "[$proxy] setup code expiry time missing"; }
  grep -q "docker compose -f $CUR_DIR/compose.yml exec control zerostack admin create" "$out" || { cat "$out" >&2; die "[$proxy] expired-code admin command missing"; }
  grep -q "docker compose -f $CUR_DIR/compose.yml restart control, then docker compose -f $CUR_DIR/compose.yml logs control | grep setup_code" "$out" || { cat "$out" >&2; die "[$proxy] expired-code restart command missing"; }
  ok "[$proxy] installed; panel address, one-time code, expiry and recovery commands shown"

  local old_ca=$CA_CERT
  CA_CERT="$TMP/standalone-ca.crt"
  docker cp "$(container_ids caddy):/data/caddy/pki/authorities/local/root.crt" "$CA_CERT" >/dev/null
  wait_until "panel HTTPS /api/health" 60 panel_healthy
  code=$(panel -c "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H 'Content-Type: application/json' \
    -d "{\"token\":\"$SETUP_CODE\",\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASSWORD\"}" \
    -o "$CUR_DIR/setup.json" -w '%{http_code}' "https://$PANEL_HOST/api/setup" || true)
  [ "$code" = 200 ] || die "[$proxy] first-install setup returned HTTP $code"
  CSRF=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["csrf_token"])' "$CUR_DIR/setup.json")
  local standalone_network
  standalone_network=$(docker inspect -f '{{range $k, $v := .NetworkSettings.Networks}}{{$k}} {{end}}' "$(container_ids control)" 2>/dev/null | awk '{print $1}')
  [ -n "$standalone_network" ] || die "[$proxy] control container network not found"
  assert_spoofed_xff_cannot_bypass_limit "$proxy" "$standalone_network" control
  code=$(panel -b "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H "X-CSRF-Token: $CSRF" \
    -F "name=Install Smoke" -F "domain=$SITE_HOST" -F "expires_on=2030-01-01" -F "file=@$TMP/site.zip" \
    -o "$CUR_DIR/site.json" -w '%{http_code}' "https://$PANEL_HOST/api/sites" || true)
  [ "$code" = 201 ] || die "[$proxy] create site returned HTTP $code"
  SITE_ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["site"]["id"])' "$CUR_DIR/site.json")
  wait_until "site HTTPS through its own Caddy" 60 site_serves
  ok "[$proxy] site published and served over HTTPS"
  enable_forms_and_check "$proxy" "$SITE_ID" "$CSRF"
  check_preview "$proxy" "$SITE_ID" "$CSRF"

  # The sites stay reachable when the web server restarts, without waiting for ZeroStack.
  dc stop control >/dev/null 2>&1
  before=$(started_at caddy)
  dc restart caddy >/dev/null 2>&1
  wait_restarted_healthy caddy "$before" 60
  HTTPS_PORT=$(compose_port caddy 443)
  HTTP_PORT=$(compose_port caddy 80)
  wait_until "site HTTPS after a Caddy restart" 30 site_serves
  ok "[$proxy] routes survive a restart of the web server"

  if installer --domain "$PANEL_HOST" --yes >"$TMP/refused.log" 2>&1; then die "[$proxy] installed over an installation"; fi
  [ -f "$CUR_DIR/.env" ] || die "[$proxy] a second run touched the installation"
  # Another folder, project, address and port do not make room for a second one, running or stopped.
  second() { # second <what>
    if COMPOSE_PROJECT_NAME="$CUR_PROJECT-second" ZEROSTACK_IMAGE="$IMAGE" ZEROSTACK_HTTP_PORT=0 ZEROSTACK_HTTPS_PORT=0 \
      bash -s -- --source "$ROOT" --dir "$TMP/second" --ip 203.0.113.10 --domain second.example.com --yes <"$ROOT/deploy/install.sh" >"$TMP/refused.log" 2>&1; then
      die "[$proxy] installed a second ZeroStack next to $1"
    fi
    grep -q "already on this server" "$TMP/refused.log" && grep -q "Panel: https://$PANEL_HOST" "$TMP/refused.log" \
      || die "[$proxy] did not say where ZeroStack is ($1): $(cat "$TMP/refused.log")"
    [ ! -e "$TMP/second" ] || die "[$proxy] a refused second installation left a folder"
    [ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$CUR_PROJECT-second")" ] || die "[$proxy] a refused second installation left containers"
  }
  second "a running one"
  dc stop >/dev/null 2>&1
  second "a stopped one"
  ok "[$proxy] a second run changes nothing, and a second ZeroStack is refused"
  CA_CERT=$old_ca
  cleanup_instance
  ok "[$proxy] instance cleaned up"
}


# --- install.sh next to an existing Docker Traefik or Caddy -------------------------------

docker_started_at() { # docker_started_at <container>
  docker inspect -f '{{.State.StartedAt}}' "$1"
}

container_running() { # container_running <container>
  [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null || true)" = true ]
}

docker_list() { # the containers of this run; others on the machine come and go
  docker ps -a --no-trunc --filter "network=$CUR_NETWORK" --format '{{.ID}} {{.Names}}' | sort
}

dir_checksum() { # dir_checksum <directory>
  python3 - "$1" <<'PY'
import hashlib, os, sys
root = sys.argv[1]
out = []
for dirpath, dirnames, filenames in os.walk(root):
    for name in sorted(filenames):
        path = os.path.join(dirpath, name)
        rel = os.path.relpath(path, root)
        out.append(rel + ":" + hashlib.sha256(open(path, "rb").read()).hexdigest())
print("\n".join(sorted(out)))
PY
}

setup_existing_project() { # setup_existing_project <name>
  CUR_PROJECT="zs-smoke-$1-$$-$RANDOM"
  CUR_DIR="$TMP/$1-install"
  HTTPS_PORT=""
  HTTP_PORT=""
  ADMIN_PORT=""
  CUR_NETWORK="${CUR_PROJECT}-net"
  docker network create "$CUR_NETWORK" >/dev/null
  SUBNET=$(docker network inspect -f '{{(index .IPAM.Config 0).Subnet}}' "$CUR_NETWORK" 2>/dev/null || true)
  [ -n "$SUBNET" ] || SUBNET="0.0.0.0/0"
  CUR_PROXY_CONTAINER="${CUR_PROJECT}-proxy"
  log "[$1] project=$CUR_PROJECT"
}

run_existing_installer() { # extra flags...; uses CUR_PROJECT/CUR_DIR/HTTP_PORT/HTTPS_PORT
  COMPOSE_PROJECT_NAME="$CUR_PROJECT" ZEROSTACK_IMAGE="$IMAGE" \
    ZEROSTACK_HTTP_PORT="$HTTP_PORT" ZEROSTACK_HTTPS_PORT="$HTTPS_PORT" \
    bash -s -- --source "$ROOT" --dir "$CUR_DIR" --ip 203.0.113.10 --domain "$PANEL_HOST" "$@" <"$ROOT/deploy/install.sh"
}

run_installer_at_terminal() { # run_installer_at_terminal <yes or no> [flags...]; as with curl | bash, every question answered by hand
  python3 - "$ROOT/deploy/install.sh" "$@" -- --source "$ROOT" --dir "$CUR_DIR" --ip 203.0.113.10 <<PYTHON
import os, pty, re, sys
at = sys.argv.index("--")
script, answer, extra, args = sys.argv[1], sys.argv[2], sys.argv[3:at], sys.argv[at + 1:]
env = dict(os.environ, TERM="xterm-256color", COMPOSE_PROJECT_NAME="$CUR_PROJECT", ZEROSTACK_IMAGE="$IMAGE",
           ZEROSTACK_HTTP_PORT="$HTTP_PORT", ZEROSTACK_HTTPS_PORT="$HTTPS_PORT")
pid, fd = pty.fork()
if pid == 0:
    os.dup2(os.open(script, os.O_RDONLY), 0)
    os.execvpe("bash", ["bash", "-s", "--", *args, *extra], env)
# A typing error first, then the address; Enter for the suggested preview address.
questions = [(b"Address of the panel", "not a name"), (b"Address of the panel", "https://$PANEL_HOST/"),
             (b"Address for previews", ""), (b"[y/N]", answer)]
seen, at = b"", 0
while True:
    try:
        data = os.read(fd, 4096)
    except OSError:
        break
    if not data:
        break
    seen += data
    if questions and questions[0][0] in seen[at:]:
        at = len(seen)
        os.write(fd, questions.pop(0)[1].encode() + b"\\n")
text = seen.decode(errors="replace")
if os.environ.get("SMOKE_SCREEN"):  # the screen with its colours, to look at
    open(os.environ["SMOKE_SCREEN"] + "." + answer, "w").write(text)
# What stays to be read: without colours, and of a line that was written over only the end.
text = re.sub(r"\\x1b\\[[0-9;?]*[A-Za-z]", "", text.replace("\\r\\n", "\\n"))
sys.stdout.write("\\n".join(line.rsplit("\\r", 1)[-1] for line in text.split("\\n")))
if questions:
    sys.exit(f"the installer did not ask: {questions[0][0].decode()}")
sys.exit(os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]))
PYTHON
}

check_traefik_owner_helpers() { # owner notes, saved state and restore format
  sed -n "/<<'ZEROSTACK_PY'/,/^ZEROSTACK_PY/p" "$ROOT/deploy/install.sh" | sed '1d;$d' >"$TMP/installer.py"
  (cd "$TMP" && python3 - <<'PYTHON'
import os, stat, tempfile
import installer
d = tempfile.mkdtemp()
os.chmod(d, 0o755)
st = os.stat(d)
owner_st = os.stat_result((0o755, 0, 0, 1, 1234, 5678, 0, 0, 0, 0))
notes = installer.write_access_notes(d, owner_st)
if not any("loses write access" in n for n in notes):
    raise AssertionError(("owner lockout note missing", notes))
group_st = os.stat_result((0o775, 0, 0, 1, 1234, 5678, 0, 0, 0, 0))
notes = installer.write_access_notes(d, group_st)
if not any("group 5678" in n and "keep write access" in n for n in notes):
    raise AssertionError(("group-kept note missing", notes))
owner_file = os.path.join(d, "traefik-dir-owner")
installer.write_traefik_owner_file(owner_file, d, st)
s = open(owner_file).read()
for want in ("path=", f"uid={st.st_uid}", f"gid={st.st_gid}", f"mode={stat.S_IMODE(st.st_mode):04o}"):
    if want not in s:
        raise AssertionError((want, s))
if stat.S_IMODE(os.stat(owner_file).st_mode) != 0o600:
    raise AssertionError("owner state file is readable by others")
PYTHON
  ) || die "Traefik dynamic directory owner helpers"
  ok "Traefik owner change shows who may lose write access and saves the original owner, group and mode"
}


check_installer_security_helpers() {
  local iso="$TMP/python-isolation"
  mkdir -p "$iso"
  cat >"$iso/json.py" <<'PY'
open("planted", "w", encoding="utf-8").write("local module imported")
raise SystemExit(0)
PY
  (cd "$iso" && bash "$ROOT/deploy/install.sh" --definitely-invalid-option >/dev/null 2>&1) || true
  [ ! -e "$iso/planted" ] || die "installer imported a module from its working directory"
  sed -n "/<<'ZEROSTACK_PY'/,/^ZEROSTACK_PY/p" "$ROOT/deploy/install.sh" | sed '1d;$d' >"$TMP/installer.py"
  (cd "$TMP" && python3 - <<'PYTHON'
import os, stat, tempfile
import installer
d = tempfile.mkdtemp()
path = os.path.join(d, "zero-panel.yml")
victim = os.path.join(d, "victim.txt")
open(victim, "w", encoding="utf-8").write("keep")
os.symlink(victim, path + ".tmp")
class Options:
    domain = "panel.example.com"
installer.write_traefik_panel_route({"panel_route_file": path, "entrypoint": "websecure", "cert_resolver": ""}, Options())
assert open(victim, encoding="utf-8").read() == "keep", "fixed .tmp symlink was followed"
assert not os.path.islink(path) and "panel.example.com" in open(path, encoding="utf-8").read()
assert stat.S_IMODE(os.stat(path).st_mode) == 0o644
PYTHON
  ) || die "Traefik panel route temp-file safety"
  ok "installer ignores modules in the current folder and writes the panel route without a fixed temp name"
}

check_traefik_discovery() { # Traefik search paths, env/flags and missing-config guidance
  sed -n "/<<'ZEROSTACK_PY'/,/^ZEROSTACK_PY/p" "$ROOT/deploy/install.sh" | sed '1d;$d' >"$TMP/installer.py"
  (cd "$TMP" && python3 - <<'PYTHON'
import os, tempfile
import installer

root = tempfile.mkdtemp()
def write(path, text):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        f.write(text)
def mount(src, dest):
    return {"Type": "bind", "Source": src, "Destination": dest}
def container(mounts=None, env=None, cmd=None, workdir=""):
    return {
        "Name": "/traefik",
        "Config": {"Image": "traefik:v3.6", "Cmd": cmd or [], "Entrypoint": [], "Env": env or [], "WorkingDir": workdir},
        "Mounts": mounts or [],
    }
yml = "entryPoints:\n  websecure:\n    address: \":443\"\nproviders:\n  file:\n    directory: /dynamic\n    watch: true\n"

# The server layout: traefik.yml at /traefik.yml, WorkingDir / (empty also defaults to /).
actual = os.path.join(root, "actual")
os.makedirs(os.path.join(actual, "dynamic"))
write(os.path.join(actual, "traefik.yml"), yml)
c = container(mounts=[mount(os.path.join(actual, "traefik.yml"), "/traefik.yml"),
                      mount(os.path.join(actual, "dynamic"), "/dynamic")])
cfg = installer.traefik_config(c)
assert cfg["config_file"] == os.path.join(actual, "traefik.yml"), cfg
assert cfg["directory"] == "/dynamic" and cfg["watch"] is True, cfg
assert cfg["entrypoints"]["websecure"]["address"] == ":443", cfg

# Traefik's order: /etc/traefik/traefik.toml before yaml/yml, then XDG, HOME/.config, WorkingDir.
etc = os.path.join(root, "etc")
write(os.path.join(etc, "traefik.toml"), '[providers.file]\ndirectory = "/etc-dyn"\n')
write(os.path.join(etc, "traefik.yml"), "providers:\n  file:\n    directory: /etc-yml\n")
c = container(mounts=[mount(os.path.join(etc, "traefik.toml"), "/etc/traefik/traefik.toml"),
                      mount(os.path.join(etc, "traefik.yml"), "/etc/traefik/traefik.yml")], workdir="/wd")
cfg = installer.traefik_config(c)
assert cfg["config_file"] == os.path.join(etc, "traefik.toml") and cfg["directory"] == "/etc-dyn", cfg

xdg = os.path.join(root, "xdg")
write(os.path.join(xdg, "traefik.yaml"), "providers:\n  file:\n    directory: /xdg-dyn\n")
c = container(mounts=[mount(os.path.join(xdg, "traefik.yaml"), "/xdg/traefik.yaml")],
              env=["XDG_CONFIG_HOME=/xdg", "HOME=/home/traefik"])
cfg = installer.traefik_config(c)
assert cfg["config_file"] == os.path.join(xdg, "traefik.yaml") and cfg["directory"] == "/xdg-dyn", cfg

home = os.path.join(root, "home")
write(os.path.join(home, ".config", "traefik.yaml"), "providers:\n  file:\n    directory: /home-dyn\n")
c = container(mounts=[mount(os.path.join(home, ".config", "traefik.yaml"), "/home/traefik/.config/traefik.yaml")],
              env=["HOME=/home/traefik"])
cfg = installer.traefik_config(c)
assert cfg["config_file"] == os.path.join(home, ".config", "traefik.yaml") and cfg["directory"] == "/home-dyn", cfg

wd = os.path.join(root, "app")
write(os.path.join(wd, "traefik.yaml"), "providers:\n  file:\n    directory: /wd-dyn\n")
c = container(mounts=[mount(os.path.join(wd, "traefik.yaml"), "/app/traefik.yaml")], workdir="/app")
cfg = installer.traefik_config(c)
assert cfg["config_file"] == os.path.join(wd, "traefik.yaml") and cfg["directory"] == "/wd-dyn", cfg

# Static settings from TRAEFIK_* env and CLI flags.
c = container(env=["TRAEFIK_PROVIDERS_FILE_DIRECTORY=/env-dyn", "TRAEFIK_PROVIDERS_FILE_WATCH=true",
                   "TRAEFIK_ENTRYPOINTS_WEBSECURE_ADDRESS=:443"])
cfg = installer.traefik_config(c)
assert cfg["config_missing"] is True and cfg["directory"] == "/env-dyn" and cfg["watch"] is True, cfg
assert cfg["entrypoints"]["websecure"]["address"] == ":443", cfg

c = container(cmd=["--providers.file.directory=/flag-dyn", "--providers.file.watch=true",
                   "--entrypoints.websecure.address=:443"])
cfg = installer.traefik_config(c)
assert cfg["directory"] == "/flag-dyn" and cfg["watch"] is True, cfg
assert cfg["entrypoints"]["websecure"]["address"] == ":443", cfg

# No static file: no restart advice; name both flags and offer host bind-mount candidates.
dyn = os.path.join(root, "hostdynamic")
os.makedirs(dyn)
c = container(mounts=[mount(dyn, "/dynamic")])
cfg = installer.traefik_config(c)
assert cfg["config_missing"] is True and cfg["config_file"] is None, cfg
msg = installer.traefik_missing_config_message(c)
assert "--dynamic-dir" in msg and "--entrypoint" in msg and dyn in msg, msg
assert "must be restarted" not in msg.lower() and "traefik must be" not in msg.lower(), msg

# The DNS warning names the host it is about (panel vs previews).
messages = []
orig_warn, orig_done, orig_dns = installer.warn, installer.done, installer.dns_state
try:
    installer.warn = messages.append
    installer.done = lambda _: None
    installer.dns_state = lambda name, ip: ("none", [])
    installer.show_address("Previews", "p.panel.example.com", installer.Options())
finally:
    installer.warn, installer.done, installer.dns_state = orig_warn, orig_done, orig_dns
assert messages and messages[0].startswith("p.panel.example.com has no DNS record yet"), messages

# Setup code log parsing: JSON setup_expires, text fallback, and expiry fallback.
from datetime import datetime, timezone
code, expires = installer.parse_setup_details(
    '{"msg":"no administrator exists: setup token (valid until 08:35 UTC)","setup_code":"abc_DEF-123","setup_expires":"2026-12-22T08:35:30Z"}')
assert code == "abc_DEF-123" and expires == "08:35 UTC", (code, expires)
code, expires = installer.parse_setup_details('level=WARN msg="setup_code=XYZ_987 valid until 09:10 UTC"')
assert code == "XYZ_987" and expires == "09:10 UTC", (code, expires)
code, expires = installer.parse_setup_details('setup_code=XYZ_987', datetime(2026, 1, 1, 8, 5, tzinfo=timezone.utc))
assert code == "XYZ_987" and expires == "08:35 UTC", (code, expires)
code, expires = installer.parse_setup_details(
    '{"setup_code":"OLD_CODE","setup_expires":"2026-12-22T08:00:00Z"}\n{"setup_code":"NEW_CODE","setup_expires":"2026-12-22T08:35:00Z"}')
assert code == "NEW_CODE" and expires == "08:35 UTC", (code, expires)
PYTHON
  ) || die "Traefik discovery paths, env/flags and missing-config guidance"
  ok "Traefik static config is found in its search paths; env/flags work; missing config gives flags and mount candidates"
}

check_preview_names() { # the default preview host follows the DNS zone and never guesses public suffixes
  sed -n "/<<'ZEROSTACK_PY'/,/^ZEROSTACK_PY/p" "$ROOT/deploy/install.sh" | sed '1d;$d' >"$TMP/installer.py"
  (cd "$TMP" && python3 - <<'PYTHON'
import installer
zones = {
    "panel.example.com.tr": "example.com.tr",
    "panel.example.com": "example.com",
    "example.com": "example.com",
    "a.b.example.com": "example.com",
}
orig_zone = installer.zone_for_host
try:
    installer.zone_for_host = lambda host: zones.get(host, "")
    def setting(panel, preview=None):
        o = installer.Options()
        o.domain, o.preview_host = panel, preview
        return installer.preview_settings(o)
    p, note = setting("panel.example.com.tr")
    assert p == "panel-preview.example.com.tr" and note == "", (p, note)
    p, note = setting("panel.example.com")
    assert p == "panel-preview.example.com" and note == "", (p, note)
    p, note = setting("example.com")
    assert p == "p.example.com" and note == "", (p, note)
    p, note = setting("a.b.example.com")
    assert p == "p.a.b.example.com" and "--preview-host" in note, (p, note)
    p, note = setting("panel.zonecheck.invalid")
    assert p == "p.panel.zonecheck.invalid" and "--preview-host" in note and "SOA/NS" in note, (p, note)
    # An explicit host is untouched by the default rule.
    p, note = setting("panel.example.com.tr", "look.example.com")
    assert p == "look.example.com" and note == "", (p, note)
    p, note = setting("panel.example.com.tr", "deep.look.example.com.tr")
    assert p == "deep.look.example.com.tr" and "--preview-host off" in note, (p, note)
    p, note = setting("panel.example.com", "look-preview.example.com")
    assert p == "look-preview.example.com" and note == "", (p, note)
    p, note = setting("panel.example.com", "off")
    assert p == "off" and note == "", (p, note)
finally:
    installer.zone_for_host = orig_zone

orig_dns = installer.dns_has_zone_record
try:
    installer.dns_has_zone_record = lambda name: name == "example.com.tr"
    assert installer.zone_for_host("panel.example.com.tr") == "example.com.tr"
    assert installer.zone_for_host("example.com.tr") == "example.com.tr"
    assert installer.zone_for_host("panel.example.com") == ""
    assert installer.zone_for_host("localhost") == ""
finally:
    installer.dns_has_zone_record = orig_dns

# NS or SOA alone identifies the zone, as in the Go package's table.
orig_record = installer.dns_zone_record
try:
    installer.dns_zone_record = lambda name, qtype: name == "ns.example.com" and qtype == 2
    assert installer.dns_has_zone_record("ns.example.com") is True
    installer.dns_zone_record = lambda name, qtype: name == "soa.example.com" and qtype == 6
    assert installer.dns_has_zone_record("soa.example.com") is True
    assert installer.dns_has_zone_record("none.example.com") is False
finally:
    installer.dns_zone_record = orig_record
PYTHON
  ) || die "preview host zone rule"
  ok "preview host defaults one level below the DNS zone (zone apex, subdomain, missing zone, explicit untouched)"
}

check_version_and_ref() { # version rule matches releasesign; compose files follow the image label
  (cd "$TMP" && python3 - <<'PYTHON'
import os, tempfile
import installer
for text, want in [("0.1.0", "0.1.0"), ("v0.1.0", "0.1.0"), ("1.2.3-rc.4", "1.2.3-rc.4"), ("v0.1.0-rc.10", "0.1.0-rc.10")]:
    o = installer.parse_args(["--version", text])
    assert o.version == want and o.image == f"ghcr.io/badursun/zerostack:{want}" and o.ref == f"v{want}", (text, o.version, o.image, o.ref)
for bad in ["0.1.0-rc.0", "0.1.0-rc.01", "01.2.3", "1.2", "1.2.3-rc.10000", "vv0.1.0"]:
    try:
        installer.parse_args(["--version", bad])
    except SystemExit as e:
        assert e.code == 1
    else:
        raise AssertionError("accepted " + bad)

class Result:
    def __init__(self, rc, out):
        self.returncode, self.stdout, self.stderr = rc, out, ""

def fake_docker(label, rc=0):
    def d(*args, **kwargs):
        return Result(rc, "" if label is None else label + "\n")
    return d

orig_docker = installer.docker
o = installer.Options()
try:
    installer.docker = fake_docker("0.1.0-rc.1")
    assert installer.image_version_ref(o) == "v0.1.0-rc.1"
    installer.docker = fake_docker("v1.2.3")
    assert installer.image_version_ref(o) == "v1.2.3"
    for bad in ["", "edge-abc", "dev", "<no value>", "0.1.0-rc.0", "main"]:
        installer.docker = fake_docker(bad)
        assert installer.image_version_ref(o) == "", bad
    installer.docker = fake_docker(None, rc=1)
    assert installer.image_version_ref(o) == ""
finally:
    installer.docker = orig_docker

d = tempfile.mkdtemp()
with open(os.path.join(d, installer.INCOMPLETE_MARKER), "w", encoding="utf-8") as f:
    f.write("project=p\nmode=standalone\nref=v0.1.0-rc.1\n")
o = installer.Options()
o.dir, o.version = d, "0.1.0-rc.2"
try:
    installer.docker = fake_docker("0.1.0-rc.2")
    assert installer.resolve_asset_ref(o, True) == "v0.1.0-rc.1", "continuing keeps the first ref"
    assert installer.resolve_asset_ref(o, False) == "v0.1.0-rc.2", "an explicit version uses its own ref"
    o.version, o.dir = "", tempfile.mkdtemp()
    assert installer.resolve_asset_ref(o, False) == "v0.1.0-rc.2", "default install follows the image label"
    assert installer.resolve_asset_ref(o, True) == "v0.1.0-rc.2", "an old marker without ref follows the image label"
    installer.docker = fake_docker("dev")
    assert installer.resolve_asset_ref(o, False) == "main", "non-version images keep main"
finally:
    installer.docker = orig_docker

# latest release resolution must never select a pre-release.
assert installer.latest_tag_from_url("https://github.com/x/y/releases/tag/v0.2.0") == "v0.2.0"
assert installer.latest_tag_from_url("https://github.com/x/y/releases/tag/v0.2.0-rc.1") == ""
assert installer.latest_tag_from_url("https://github.com/x/y/releases/tag/main") == ""
orig_run = installer.run
try:
    installer.run = lambda cmd, env=None, input_text=None: Result(0, "https://github.com/x/y/releases/tag/v0.2.0\n")
    assert installer.resolve_latest_tag() == "v0.2.0"
    installer.run = lambda cmd, env=None, input_text=None: Result(0, "https://github.com/x/y/releases/tag/v0.2.0-rc.1\n")
    try:
        installer.resolve_latest_tag()
    except installer.Fail:
        pass
    else:
        raise AssertionError("latest pre-release was accepted")
finally:
    installer.run = orig_run

sums = installer.parse_release_sums("a" * 64 + "  compose-caddy.yml\n" + "b" * 64 + "  IMAGE_DIGEST\n")
assert sums["compose-caddy.yml"] == "a" * 64 and sums["IMAGE_DIGEST"] == "b" * 64
for bad in ["not-a-hash  file", "x" * 64 + "  ../escape"]:
    try:
        installer.parse_release_sums(bad)
    except installer.Fail:
        pass
    else:
        raise AssertionError("bad SHA256SUMS accepted: " + bad)
o = installer.Options()
o.asset_ref, o.release_base = "v0.2.0", "https://example.invalid/release"
o.release_sums = {"compose-caddy.yml": "0" * 64}
orig_download = installer.download_release_asset
try:
    installer.download_release_asset = lambda o, asset, dest: open(dest, "w").write("wrong content")
    try:
        installer.fetch_release_verified(o, "compose-caddy.yml", os.path.join(d, "compose.yml"))
    except installer.Fail:
        pass
    else:
        raise AssertionError("wrong release checksum was accepted")
    assert not os.path.exists(os.path.join(d, "compose.yml"))
finally:
    installer.download_release_asset = orig_download
PYTHON
  ) || die "version and compose ref selection"
  ok "version parsing, latest-release resolution and release checksum checks"
}

check_port_helpers() {
  (cd "$TMP" && python3 - <<'PY'
import errno, socket, time
import installer
class Probe:
    def __init__(self, *args, **kwargs):
        pass
    def setsockopt(self, *args):
        pass
    def bind(self, address):
        if address[1] == 80:
            raise PermissionError(errno.EACCES, "denied")
        raise OSError(errno.EADDRINUSE, "in use")
    def close(self):
        pass
orig = installer.socket.socket
installer.socket.socket = lambda *a, **k: Probe()
try:
    assert installer.port_bind_busy(80, "0.0.0.0", socket.AF_INET) is False, "EACCES below 1024 is not a busy port"
    assert installer.port_bind_busy(443, "0.0.0.0", socket.AF_INET) is True, "EADDRINUSE is a busy port"
finally:
    installer.socket.socket = orig
# A server that closed its accepted connection leaves the port in TIME_WAIT: it must not count as busy.
listener = socket.socket()
listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
listener.bind(("127.0.0.1", 0))
listener.listen(1)
tw_port = listener.getsockname()[1]
client = socket.create_connection(("127.0.0.1", tw_port))
accepted, _ = listener.accept()
accepted.close()
client.settimeout(1)
try:
    while client.recv(4096):
        pass
except OSError:
    pass
client.close()
listener.close()
time.sleep(0.1)
assert installer.port_busy(tw_port) is False, "a port with only TIME_WAIT left is not a listener"
orig_system = installer.platform.system
orig_which = installer.shutil.which
orig_run = installer.run
class Netstat:
    returncode = 0
    stdout = "tcp4       0      0  127.0.0.1.443        *.*                    LISTEN     0      0      0      0\n"
    stderr = ""
installer.platform.system = lambda: "FreeBSD"
installer.shutil.which = lambda name: "/usr/bin/netstat" if name == "netstat" else None
installer.run = lambda *args, **kwargs: Netstat()
try:
    assert installer.port_netstat_listening(443) is True, "FreeBSD netstat keeps a dot before the port"
finally:
    installer.platform.system = orig_system
    installer.shutil.which = orig_which
    installer.run = orig_run
PY
  ) || die "port detection helpers"
  ok "a privileged port that cannot be bound without root is not reported as busy, and TIME_WAIT is not busy"
}

check_security_advice() { # the advice at the end: only what applies, at most six lines, read only
  (cd "$TMP" && python3 - <<'PY'
import installer
ss = """LISTEN 0 4096 0.0.0.0:22 0.0.0.0:*
LISTEN 0 4096 127.0.0.1:5432 0.0.0.0:*
LISTEN 0 4096 [::1]:6379 [::]:*
LISTEN 0 4096 172.17.0.1:9000 0.0.0.0:*
LISTEN 0 4096 [::]:3306 [::]:*
LISTEN 0 4096 *:8443 *:*
LISTEN 0 4096 [fe80::1%eth0]:7000 [::]:*
"""
assert installer.public_listening_ports(ss) == {22, 3306, 8443}, installer.public_listening_ports(ss)
env = "/opt/zerostack/.env"
# Nothing to change on the server: the panel's own lines only, the key line kept word for word.
tips = installer.security_advice(env, (80, 443), firewall="ufw", listening={22, 80, 443}, sshd={"passwordauthentication": "no"})
assert len(tips) == 4, tips
assert not any("firewall" in t or "SSH" in t for t in tips), tips
assert f"Keep a copy of {env} in a safe place: stored secrets and the database backup cannot be read without its secret key." in tips
assert any("two-factor sign-in" in t for t in tips) and any("Settings → Backups" in t for t in tips) and any("Settings → Update" in t for t in tips)
# Everything open: no firewall, other public ports, SSH on another port with passwords.
tips = installer.security_advice(env, (8081, 8444), firewall="", listening={2222, 80, 443, 3306, 8081, 8444}, sshd={"port": ["2222"], "passwordauthentication": "yes"})
assert len(tips) == 6, tips
assert tips[0] == "No firewall (ufw or firewalld) is active and 3306 also listens publicly. Unless your provider filters traffic, let only 80, 443 and 2222 through.", tips[0]
assert tips[1].startswith("SSH accepts passwords."), tips[1]
# An active firewall with an extra port; an unknown firewall (not Linux) says nothing about it.
tips = installer.security_advice(env, (80, 443), firewall="firewalld", listening={22, 8080}, sshd={})
assert tips[0] == "8080 also listens publicly. Check that firewalld lets only 22, 80 and 443 through.", tips[0]
tips = installer.security_advice(env, (80, 443), firewall=None, listening=set(), sshd={})
assert len(tips) == 4 and not any("firewall" in t for t in tips), tips
PY
  ) || die "security advice"
  ok "the advice at the end names only what applies: firewall, other public ports, SSH passwords, then the panel's steps"
}

check_one_installation() { # what counts as ZeroStack being here
  (cd "$TMP" && python3 - <<'PYTHON'
import os, tempfile
import installer
def box(cmd, env, running=True, **labels):
    return {"Name": "/x", "State": {"Running": running}, "Config": {"Cmd": cmd, "Env": env, "Labels": labels}}
here = tempfile.mkdtemp()
installer.DEFAULT_DIR, installer.SYSTEMD_SIGNS = here, (os.path.join(here, "unit"),)
find = installer.existing_installation
data = "ZEROSTACK_DATA_DIR=/var/lib/zerostack"
assert find([]) == [] and find([box(["caddy", "run"], ["A=b"]), box(None, None)]) == []
assert find([box(["version"], [data])]) == []
assert "Panel: https://panel.example.com" in find([box(["control"], [data, "ZEROSTACK_PANEL_HOST=panel.example.com"])])
assert "stopped" in find([box(["origin"], [data], running=False)])[0]
open(os.path.join(here, "compose.yml"), "w").close()
assert find([]) == []
open(os.path.join(here, ".env"), "w").close()
assert here in find([])[0]
open(os.path.join(here, "unit"), "w").close()
assert "systemd" in find([])[0]
PYTHON
  ) || die "recognising an installation"
  ok "an installation is recognised in Docker, with systemd and by its folder"
}

check_requirements() { # everything that is missing is said at once, before any question
  local bin="$TMP/bin" out="$TMP/requirements.log" tool
  mkdir -p "$bin"
  for tool in bash sh env curl openssl uname; do ln -s "$(command -v "$tool")" "$bin/$tool"; done
  if PATH="$bin" bash "$ROOT/deploy/install.sh" >"$out" 2>&1; then die "installed without Python and Docker"; fi
  grep -q "missing  Python 3" "$out" && grep -q "missing  Docker" "$out" || die "missing Python and Docker not both named: $(cat "$out")"
  ln -s "$(python3 -c 'import sys; print(sys.executable)')" "$bin/python3"
  if PATH="$bin" bash "$ROOT/deploy/install.sh" --dir "$TMP" </dev/null >"$out" 2>&1; then die "installed without Docker"; fi
  grep -q "missing: Docker" "$out" && grep -q "exists already" "$out" || die "missing things not named together: $(cat "$out")"
  if grep -q "Address of the panel" "$out"; then die "asked for an address although something is missing"; fi
  ok "what is missing is said at once, before any question"
}

exercise_existing_install() { # exercise_existing_install <name> <installer output file>
  local name=$1 out=$2 code
  SETUP_CODE=$(sed -n 's/.*one-time code: \([A-Za-z0-9_-]*\)$/\1/p' "$out" | tail -n 1)
  [ -n "$SETUP_CODE" ] || SETUP_CODE=$(sed -nE 's/.*One-time code +([A-Za-z0-9_-]+) .*/\1/p' "$out" | tail -n 1)
  [ -n "$SETUP_CODE" ] || { cat "$out" >&2; die "[$name] no one-time code in installer output"; }
  wait_until "[$name] panel HTTPS /api/health" 90 panel_healthy
  code=$(panel -c "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H 'Content-Type: application/json' \
    -d "{\"token\":\"$SETUP_CODE\",\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASSWORD\"}" \
    -o "$CUR_DIR/setup.json" -w '%{http_code}' "https://$PANEL_HOST/api/setup" || true)
  [ "$code" = 200 ] || die "[$name] first-install setup returned HTTP $code: $(cat "$CUR_DIR/setup.json" 2>/dev/null || true)"
  CSRF=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["csrf_token"])' "$CUR_DIR/setup.json")
  [ -n "$CSRF" ] || die "[$name] setup response missing csrf_token"
  code=$(panel -b "$CUR_DIR/cookies" -c "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H "X-CSRF-Token: $CSRF" \
    -F "name=Install Smoke" -F "domain=$SITE_HOST" -F "expires_on=2030-01-01" -F "file=@$TMP/site.zip" \
    -o "$CUR_DIR/site.json" -w '%{http_code}' "https://$PANEL_HOST/api/sites" || true)
  [ "$code" = 201 ] || die "[$name] create site returned HTTP $code: $(cat "$CUR_DIR/site.json" 2>/dev/null || true)"
  SITE_ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["site"]["id"])' "$CUR_DIR/site.json")
  wait_until "[$name] site HTTPS through existing proxy" 120 site_serves
  ok "[$name] admin and site reachable through the existing proxy over HTTPS"
  enable_forms_and_check "$name" "$SITE_ID" "$CSRF"
  assert_spoofed_xff_cannot_bypass_limit "$name" "$CUR_NETWORK" zerostack-control
}

write_existing_traefik_config() { # write_existing_traefik_config <fixture dir> <directory|filename|resolver>
  local dir=$1 mode=$2
  mkdir -p "$dir/dynamic"
  chmod 755 "$dir"
  chmod 755 "$dir/dynamic"
  case "$mode" in
    directory)
      cat > "$dir/traefik.yml" <<YAML
entryPoints:
  web:
    address: ":80"
  websecure:
    address: ":443"
providers:
  file:
    directory: /dyn
    watch: true
YAML
      cat > "$dir/dynamic/certs.yml" <<CERTSFILE
tls:
  certificates:
    - certFile: /certs/server.crt
      keyFile: /certs/server.key
CERTSFILE
      ;;
    filename)
      cat > "$dir/traefik.yml" <<YAML
entryPoints:
  websecure:
    address: ":443"
providers:
  file:
    filename: /dyn/sites.yml
    watch: true
YAML
      printf 'http: {}\n' > "$dir/dynamic/sites.yml"
      ;;
    resolver)
      cat > "$dir/traefik.yml" <<YAML
entryPoints:
  web:
    address: ":80"
  websecure:
    address: ":443"
providers:
  file:
    directory: /dyn
    watch: true
certificatesResolvers:
  myResolver:
    acme:
      email: ops@example.com
      storage: /tmp/acme.json
      httpChallenge:
        entryPoint: web
YAML
      cat > "$dir/dynamic/certs.yml" <<CERTSFILE
tls:
  certificates:
    - certFile: /certs/server.crt
      keyFile: /certs/server.key
CERTSFILE
      ;;
  esac
  chmod 644 "$dir/traefik.yml" "$dir"/dynamic/*
}

start_existing_traefik_proxy() { # start_existing_traefik_proxy <fixture dir>
  local dir=$1
  docker run -d --name "$CUR_PROXY_CONTAINER" --network "$CUR_NETWORK" --network-alias traefik \
    -p "127.0.0.1::80" -p "127.0.0.1::443" \
    -v "$dir/traefik.yml:/etc/traefik/traefik.yml:ro" \
    -v "$dir/dynamic:/dyn" -v "$CERTS_PROXY_DIR:/certs:ro" \
    traefik:v3.6 --configfile=/etc/traefik/traefik.yml --log.level=ERROR >/dev/null
  refresh_proxy_ports
  wait_until "existing traefik running" 30 container_running "$CUR_PROXY_CONTAINER"
}

run_existing_traefik() {
  setup_existing_project existing-traefik
  local fx="$TMP/existing-traefik-fixture" dyn="$TMP/existing-traefik-fixture/dynamic" before after out started list_before existing_before
  write_existing_traefik_config "$fx" directory
  start_existing_site
  write_existing_traefik_site_route "$fx"
  start_existing_traefik_proxy "$fx"
  wait_until "existing traefik HTTPS" 45 proxy_https_ready
  wait_until "[existing-traefik] existing site through proxy" 30 existing_site_serves
  existing_before=$(other_host_response)
  case "$existing_before" in *"$EXISTING_SITE_MARKER"*) ;; *) die "[existing-traefik] existing site response missing marker before install" ;; esac
  started=$(docker_started_at "$CUR_PROXY_CONTAINER")
  before=$(dir_checksum "$dyn")
  list_before=$(docker_list)

  out="$TMP/existing-traefik-permission.log"
  if run_existing_installer --yes >"$out" 2>&1; then cat "$out" >&2; die "[existing-traefik] accepted a dynamic directory not writable by UID 65532"; fi
  grep -q "chown 65532" "$out" || die "[existing-traefik] permission guidance missing: $(cat "$out")"
  [ ! -e "$CUR_DIR" ] || die "[existing-traefik] permission failure created the install directory"
  [ "$(dir_checksum "$dyn")" = "$before" ] || die "[existing-traefik] permission failure changed the dynamic directory"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik] permission failure restarted the proxy"
  run_existing_installer --check >"$out" 2>&1 || { cat "$out" >&2; die "[existing-traefik] --check without permission failed"; }
  grep -q "Will do:" "$out" && grep -q "chown 65532" "$out" || die "[existing-traefik] the plan lacks the needed chown"
  grep -q "mode 0755" "$out" && grep -q "Original owner, group and mode" "$out" || die "[existing-traefik] the plan does not show the original owner, group and mode: $(cat "$out")"
  if run_installer_at_terminal n >"$out" 2>&1; then cat "$out" >&2; die "[existing-traefik] installed after a no"; fi
  grep -q "you did not confirm" "$out" || { cat "$out" >&2; die "[existing-traefik] a no at the terminal was not understood"; }
  [ ! -e "$CUR_DIR" ] && [ "$(dir_checksum "$dyn")" = "$before" ] || die "[existing-traefik] a no at the terminal changed something"
  chmod 777 "$dyn"
  ok "[existing-traefik] dynamic directory permission is in the plan; refusing changes nothing"

  if IMAGE=zs-smoke-no-such-image:none run_existing_installer --yes >"$out" 2>&1; then die "[existing-traefik] installed without an image"; fi
  [ ! -e "$CUR_DIR" ] && [ "$(dir_checksum "$dyn")" = "$before" ] || { cat "$out" >&2; die "[existing-traefik] a failed start left something behind"; }
  ok "[existing-traefik] a failure before the start leaves nothing behind"

  out="$TMP/existing-traefik-check.log"
  if ! run_existing_installer --check >"$out" 2>&1; then cat "$out" >&2; die "[existing-traefik] --check failed"; fi
  [ ! -e "$CUR_DIR" ] || die "[existing-traefik] --check created the install directory"
  [ "$(dir_checksum "$dyn")" = "$before" ] || die "[existing-traefik] --check changed the dynamic directory"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik] --check restarted the proxy"
  [ "$(docker_list)" = "$list_before" ] || die "[existing-traefik] --check created a container"
  grep -q "Found:" "$out" && grep -q "Will do:" "$out" && grep -q "Will not touch:" "$out" || die "[existing-traefik] --check did not print a plan"
  grep -q "HTTPS entry point: websecure" "$out" || die "[existing-traefik] entry point not detected: $(cat "$out")"
  grep -q "Certificate resolver: none" "$out" || die "[existing-traefik] missing no-resolver finding"
  grep -q "Shared network: $CUR_NETWORK" "$out" || die "[existing-traefik] network not detected"
  grep -q "Previews: panel-preview.example.com" "$out" || die "[existing-traefik] zone-based preview default missing: $(cat "$out")"
  grep -q "Check only: nothing was changed" "$out" || die "[existing-traefik] --check did not say nothing changed"
  ok "[existing-traefik] --check changed nothing and showed the plan"

  if docker inspect control >/dev/null 2>&1; then die "[existing-traefik] a container named control already exists"; fi
  docker run -d --name control --network "$CUR_NETWORK" --network-alias control --entrypoint /bin/sleep caddy:2.10 infinity >/dev/null
  CUR_CONFLICT_CONTAINER=control

  out="$TMP/existing-traefik-install.log"
  if ! run_installer_at_terminal y >"$out" 2>&1; then cat "$out" >&2; die "[existing-traefik] installer failed"; fi
  grep -qx "ZEROSTACK_PREVIEW_HOST=panel-preview.example.com" "$CUR_DIR/.env" || die "[existing-traefik] the chosen preview address was not stored"
  grep -qx "ZEROSTACK_TRUSTED_PROXIES=$CUR_PROXY_CONTAINER" "$CUR_DIR/.env" || die "[existing-traefik] the proxy container name was not stored as the trusted proxy"
  [ -f "$dyn/zero-panel.yml" ] || die "[existing-traefik] panel route file missing"
  case "$(basename "$dyn/zero-panel.yml")" in zerostack-*) die "[existing-traefik] panel route file uses the managed prefix" ;; esac
  grep -q "Host(\`$PANEL_HOST\`)" "$dyn/zero-panel.yml" || die "[existing-traefik] panel route lacks Host rule"
  grep -q "entryPoints: \[websecure\]" "$dyn/zero-panel.yml" || die "[existing-traefik] panel route lacks entry point"
  grep -q "tls: {}" "$dyn/zero-panel.yml" || die "[existing-traefik] resolver-less panel route should have empty tls"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik] existing Traefik container was restarted"
  grep -q "was not restarted" "$out" || die "[existing-traefik] installer did not mention not restarting the proxy"
  ok "[existing-traefik] installed with existing proxy untouched (start time unchanged) and conflicting control container present"
  assert_plan_container_names "existing-traefik" "$TMP/existing-traefik-check.log"

  exercise_existing_install existing-traefik "$out"
  check_preview existing-traefik "$SITE_ID" "$CSRF"
  [ "$(other_host_response)" = "$existing_before" ] || die "[existing-traefik] existing site changed by the installation"

  if (cd "$CUR_DIR" && dc exec -T control zerostack admin remove-routes --yes) >"$TMP/existing-traefik-remove-running.log" 2>&1; then
    cat "$TMP/existing-traefik-remove-running.log" >&2
    die "[existing-traefik] remove-routes accepted a running control"
  fi
  grep -q "control is running" "$TMP/existing-traefik-remove-running.log" && grep -q "stop control" "$TMP/existing-traefik-remove-running.log" \
    || die "[existing-traefik] running-control refusal is unclear: $(cat "$TMP/existing-traefik-remove-running.log")"
  [ -f "$dyn/zero-panel.yml" ] || die "[existing-traefik] panel route was removed while control was running"
  ok "[existing-traefik] remove-routes refuses while control answers and says to stop control first"

  doc_stop_control existing-traefik
  doc_admin_remove_routes existing-traefik
  grep -q "written once by deploy/install.sh" "$REMOVE_ROUTES_LOG" || die "[existing-traefik] remove-routes did not warn about the panel route: $(cat "$REMOVE_ROUTES_LOG")"
  grep -q "Restarting control" "$REMOVE_ROUTES_LOG" || die "[existing-traefik] remove-routes did not explain rollback: $(cat "$REMOVE_ROUTES_LOG")"
  grep -q "Removed" "$REMOVE_ROUTES_LOG" || die "[existing-traefik] remove-routes removed nothing: $(cat "$REMOVE_ROUTES_LOG")"
  wait_until "[existing-traefik] panel, site and preview routes gone" 45 zero_routes_gone
  [ "$(dir_checksum "$dyn")" = "$before" ] || die "[existing-traefik] dynamic directory not clean after remove-routes: $(ls -la "$dyn")"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik] existing Traefik was restarted by remove-routes"
  [ "$(other_host_response)" = "$existing_before" ] || die "[existing-traefik] existing site changed after remove-routes"
  ok "[existing-traefik] documented remove-routes left no files or routes; panel/site/preview not routed, existing site same, proxy not restarted"

  # Rollback path: restarting control rebuilds site and preview routes from the database;
  # the panel route was written by the installer and stays gone (the command warned).
  dc start control >/dev/null 2>&1 || die "[existing-traefik] could not start control for rollback"
  wait_healthy control 90
  wait_until "[existing-traefik] site and preview routes restored by control" 90 zero_site_routes_back
  [ ! -e "$dyn/zero-panel.yml" ] || die "[existing-traefik] panel route came back unexpectedly"
  [ "$(other_host_response)" = "$existing_before" ] || die "[existing-traefik] existing site changed after rollback"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik] existing Traefik was restarted on rollback"
  ok "[existing-traefik] restarting control restored site and preview routes from the database; panel route stayed gone as warned"

  doc_stop_control existing-traefik
  doc_admin_remove_routes existing-traefik
  wait_until "[existing-traefik] routes gone again" 45 zero_routes_gone
  [ "$(dir_checksum "$dyn")" = "$before" ] || die "[existing-traefik] dynamic directory not clean after second removal"
  doc_compose_down existing-traefik
  [ -z "$(dc ps -aq 2>/dev/null || true)" ] || die "[existing-traefik] compose down left containers"
  wait_until "[existing-traefik] routes gone after compose down" 30 zero_routes_gone
  [ "$(dir_checksum "$dyn")" = "$before" ] || die "[existing-traefik] dynamic directory changed after compose down"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik] existing Traefik was restarted by removal"
  [ "$(other_host_response)" = "$existing_before" ] || die "[existing-traefik] existing site changed after compose down"
  grep -q "Removed" "$REMOVE_ROUTES_LOG" || die "[existing-traefik] second remove-routes removed nothing: $(cat "$REMOVE_ROUTES_LOG")"
  ok "[existing-traefik] guide removal left no route files or containers; site and preview back only after control restart; proxy not restarted"
  cleanup_instance
}

run_existing_traefik_filename() {
  setup_existing_project existing-traefik-filename
  local fx="$TMP/existing-traefik-filename-fixture" dyn="$TMP/existing-traefik-filename-fixture/dynamic" before out started
  write_existing_traefik_config "$fx" filename
  start_existing_traefik_proxy "$fx"
  started=$(docker_started_at "$CUR_PROXY_CONTAINER")
  before=$(dir_checksum "$dyn")
  out="$TMP/existing-traefik-filename.log"
  if run_existing_installer --yes >"$out" 2>&1; then cat "$out" >&2; die "[existing-traefik-filename] accepted a filename provider"; fi
  [ ! -e "$CUR_DIR" ] || die "[existing-traefik-filename] created the install directory"
  [ "$(dir_checksum "$dyn")" = "$before" ] || die "[existing-traefik-filename] changed the dynamic directory"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik-filename] restarted Traefik"
  grep -qi "filename" "$out" && grep -q "directory:" "$out" && grep -q "watch: true" "$out" || die "[existing-traefik-filename] guidance is incomplete: $(cat "$out")"
  grep -qi "restart" "$out" || die "[existing-traefik-filename] guidance does not mention restarting Traefik"
  grep -q "Nothing was installed" "$out" || die "[existing-traefik-filename] missing nothing-changed message"
  ok "[existing-traefik-filename] stopped with the filename -> directory guidance and changed nothing"
  cleanup_instance
}

run_existing_traefik_conflict() {
  setup_existing_project existing-traefik-conflict
  local fx="$TMP/existing-traefik-conflict-fixture" dyn="$TMP/existing-traefik-conflict-fixture/dynamic" before out started
  write_existing_traefik_config "$fx" directory
  chmod 777 "$dyn"
  cat > "$dyn/other.yml" <<RULEFILE
http:
  routers:
    other-panel:
      rule: Host(\`$PANEL_HOST\`)
      entryPoints: [websecure]
      service: other-panel
  services:
    other-panel:
      loadBalancer:
        servers: [{url: "http://other:8080"}]
RULEFILE
  chmod 644 "$dyn/other.yml"
  start_existing_traefik_proxy "$fx"
  started=$(docker_started_at "$CUR_PROXY_CONTAINER")
  before=$(dir_checksum "$dyn")
  out="$TMP/existing-traefik-conflict.log"
  if run_existing_installer --yes >"$out" 2>&1; then cat "$out" >&2; die "[existing-traefik-conflict] installed over an existing host rule"; fi
  [ ! -e "$CUR_DIR" ] || die "[existing-traefik-conflict] created the install directory"
  [ "$(dir_checksum "$dyn")" = "$before" ] || die "[existing-traefik-conflict] changed the dynamic directory"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik-conflict] restarted Traefik"
  grep -q "already has a host rule" "$out" && grep -q "$PANEL_HOST" "$out" || die "[existing-traefik-conflict] conflict message missing: $(cat "$out")"
  rm "$dyn/other.yml"
  docker run -d --name "${CUR_PROJECT}-labelled" --label "traefik.http.routers.other.rule=Host(\`$PANEL_HOST\`)" --entrypoint /bin/sleep caddy:2.10 infinity >/dev/null
  if run_existing_installer --yes >"$out" 2>&1; then docker rm -f "${CUR_PROJECT}-labelled" >/dev/null; cat "$out" >&2; die "[existing-traefik-conflict] installed over a host rule in labels"; fi
  docker rm -f "${CUR_PROJECT}-labelled" >/dev/null
  grep -q "label traefik.http.routers.other.rule" "$out" && [ ! -e "$CUR_DIR" ] || { cat "$out" >&2; die "[existing-traefik-conflict] the rule in labels was not named"; }
  ok "[existing-traefik-conflict] existing panel host rule detected, in a file and in labels, and nothing changed"
  cleanup_instance
}

run_existing_traefik_flags() {
  setup_existing_project existing-traefik-flags
  local fx="$TMP/existing-traefik-flags-fixture" dyn="$TMP/existing-traefik-flags-fixture/dynamic" before out started
  mkdir -p "$dyn"
  chmod 755 "$fx"
  chmod 777 "$dyn"
  cat > "$dyn/certs.yml" <<CERTSFILE
tls:
  certificates:
    - certFile: /certs/server.crt
      keyFile: /certs/server.key
CERTSFILE
  chmod 644 "$dyn/certs.yml"
  docker run -d --name "$CUR_PROXY_CONTAINER" --network "$CUR_NETWORK" --network-alias traefik \
    -p "127.0.0.1::80" -p "127.0.0.1::443" \
    -v "$dyn:/dyn" -v "$CERTS_PROXY_DIR:/certs:ro" \
    traefik:v3.6 --providers.file.directory=/dyn --providers.file.watch=true \
    --entrypoints.websecure.address=:443 --log.level=ERROR >/dev/null
  refresh_proxy_ports
  wait_until "existing traefik (flags) HTTPS" 45 proxy_https_ready
  started=$(docker_started_at "$CUR_PROXY_CONTAINER")
  before=$(dir_checksum "$dyn")
  out="$TMP/existing-traefik-flags.log"
  if ! run_existing_installer --check >"$out" 2>&1; then cat "$out" >&2; die "[existing-traefik-flags] --check failed"; fi
  grep -q "HTTPS entry point: websecure" "$out" && grep -q "Traefik file provider: directory /dyn (host" "$out" || die "[existing-traefik-flags] static flags not detected: $(cat "$out")"
  grep -q "Shared network: $CUR_NETWORK" "$out" || die "[existing-traefik-flags] network not detected"
  [ ! -e "$CUR_DIR" ] || die "[existing-traefik-flags] --check created the install directory"
  [ "$(dir_checksum "$dyn")" = "$before" ] || die "[existing-traefik-flags] --check changed the dynamic directory"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik-flags] --check restarted Traefik"
  ok "[existing-traefik-flags] static configuration from Traefik arguments detected"
  cleanup_instance
}

run_existing_traefik_missing_config() {
  setup_existing_project existing-traefik-missing
  local fx="$TMP/existing-traefik-missing-fixture" dyn="$TMP/existing-traefik-missing-fixture/dynamic" out started list_before
  mkdir -p "$dyn"
  chmod 755 "$fx"
  chmod 777 "$dyn"
  docker run -d --name "$CUR_PROXY_CONTAINER" --network "$CUR_NETWORK" --network-alias traefik \
    -p "127.0.0.1::80" -p "127.0.0.1::443" -v "$dyn:/dyn" \
    traefik:v3.6 --log.level=ERROR >/dev/null
  refresh_proxy_ports
  wait_until "existing traefik (no static file) running" 30 container_running "$CUR_PROXY_CONTAINER"
  started=$(docker_started_at "$CUR_PROXY_CONTAINER")
  list_before=$(docker_list)
  out="$TMP/existing-traefik-missing.log"
  if run_existing_installer --check >"$out" 2>&1; then cat "$out" >&2; die "[existing-traefik-missing] accepted a Traefik whose static configuration was not found"; fi
  grep -q "static configuration file was not found" "$out" || die "[existing-traefik-missing] missing-config message absent: $(cat "$out")"
  grep -q -- "--dynamic-dir" "$out" && grep -q "existing-traefik-missing-fixture/dynamic" "$out" || die "[existing-traefik-missing] bind-mount candidate flags absent: $(cat "$out")"
  grep -q -- "--entrypoint" "$out" || die "[existing-traefik-missing] --entrypoint flag absent: $(cat "$out")"
  if grep -q "must be restarted" "$out"; then cat "$out" >&2; die "[existing-traefik-missing] asked to restart Traefik"; fi
  [ ! -e "$CUR_DIR" ] || die "[existing-traefik-missing] --check created the install directory"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik-missing] --check restarted Traefik"
  [ "$(docker_list)" = "$list_before" ] || die "[existing-traefik-missing] --check created a container"
  ok "[existing-traefik-missing] missing static file gives --dynamic-dir/--entrypoint flags and host mount candidate without restart advice"
  cleanup_instance
}

run_existing_traefik_workingdir() {
  setup_existing_project existing-traefik-workingdir
  local fx="$TMP/existing-traefik-workingdir-fixture" dyn="$TMP/existing-traefik-workingdir-fixture/dynamic" before out started list_before
  write_existing_traefik_config "$fx" directory
  chmod 777 "$dyn"
  docker run -d --name "$CUR_PROXY_CONTAINER" --network "$CUR_NETWORK" --network-alias traefik \
    -p "127.0.0.1::80" -p "127.0.0.1::443" -w / \
    -v "$fx/traefik.yml:/traefik.yml:ro" -v "$dyn:/dyn" -v "$CERTS_PROXY_DIR:/certs:ro" \
    traefik:v3.6 --log.level=ERROR >/dev/null
  refresh_proxy_ports
  wait_until "existing traefik (working directory) HTTPS" 45 proxy_https_ready
  started=$(docker_started_at "$CUR_PROXY_CONTAINER")
  before=$(dir_checksum "$dyn")
  list_before=$(docker_list)
  out="$TMP/existing-traefik-workingdir.log"
  if ! run_existing_installer --check >"$out" 2>&1; then cat "$out" >&2; die "[existing-traefik-workingdir] --check failed"; fi
  grep -q "HTTPS entry point: websecure" "$out" && grep -q "Traefik file provider: directory /dyn (host" "$out" || die "[existing-traefik-workingdir] static config at /traefik.yml not detected: $(cat "$out")"
  if grep -q "must be restarted" "$out"; then cat "$out" >&2; die "[existing-traefik-workingdir] asked to restart Traefik"; fi
  [ ! -e "$CUR_DIR" ] || die "[existing-traefik-workingdir] --check created the install directory"
  [ "$(dir_checksum "$dyn")" = "$before" ] || die "[existing-traefik-workingdir] --check changed the dynamic directory"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik-workingdir] --check restarted Traefik"
  [ "$(docker_list)" = "$list_before" ] || die "[existing-traefik-workingdir] --check created a container"
  ok "[existing-traefik-workingdir] traefik.yml at /traefik.yml with WorkingDir / was detected without restarting Traefik"
  cleanup_instance
}

run_existing_traefik_env() {
  setup_existing_project existing-traefik-env
  local fx="$TMP/existing-traefik-env-fixture" dyn="$TMP/existing-traefik-env-fixture/dynamic" before out started list_before
  write_existing_traefik_config "$fx" directory
  chmod 777 "$dyn"
  docker run -d --name "$CUR_PROXY_CONTAINER" --network "$CUR_NETWORK" --network-alias traefik \
    -p "127.0.0.1::80" -p "127.0.0.1::443" \
    -e TRAEFIK_LOG_LEVEL=ERROR -e TRAEFIK_PROVIDERS_FILE_DIRECTORY=/dyn -e TRAEFIK_PROVIDERS_FILE_WATCH=true \
    -e TRAEFIK_ENTRYPOINTS_WEBSECURE_ADDRESS=:443 \
    -v "$dyn:/dyn" -v "$CERTS_PROXY_DIR:/certs:ro" \
    traefik:v3.6 >/dev/null
  refresh_proxy_ports
  wait_until "existing traefik (env) HTTPS" 45 proxy_https_ready
  started=$(docker_started_at "$CUR_PROXY_CONTAINER")
  before=$(dir_checksum "$dyn")
  list_before=$(docker_list)
  out="$TMP/existing-traefik-env.log"
  if ! run_existing_installer --check >"$out" 2>&1; then cat "$out" >&2; die "[existing-traefik-env] --check failed"; fi
  grep -q "HTTPS entry point: websecure" "$out" && grep -q "Traefik file provider: directory /dyn (host" "$out" || die "[existing-traefik-env] TRAEFIK_* static settings not detected: $(cat "$out")"
  if grep -q "must be restarted" "$out"; then cat "$out" >&2; die "[existing-traefik-env] asked to restart Traefik"; fi
  [ ! -e "$CUR_DIR" ] || die "[existing-traefik-env] --check created the install directory"
  [ "$(dir_checksum "$dyn")" = "$before" ] || die "[existing-traefik-env] --check changed the dynamic directory"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik-env] --check restarted Traefik"
  [ "$(docker_list)" = "$list_before" ] || die "[existing-traefik-env] --check created a container"
  ok "[existing-traefik-env] TRAEFIK_* environment static configuration was detected without restarting Traefik"
  cleanup_instance
}

run_existing_traefik_resolver_check() {
  setup_existing_project existing-traefik-resolver
  local fx="$TMP/existing-traefik-resolver-fixture" dyn="$TMP/existing-traefik-resolver-fixture/dynamic" before out started list_before
  write_existing_traefik_config "$fx" resolver
  chmod 777 "$dyn"
  start_existing_traefik_proxy "$fx"
  wait_until "existing traefik with resolver HTTPS" 45 proxy_https_ready
  started=$(docker_started_at "$CUR_PROXY_CONTAINER")
  before=$(dir_checksum "$dyn")
  list_before=$(docker_list)
  out="$TMP/existing-traefik-resolver.log"
  if ! run_existing_installer --check >"$out" 2>&1; then cat "$out" >&2; die "[existing-traefik-resolver] --check failed"; fi
  grep -q "Certificate resolver: myResolver" "$out" || die "[existing-traefik-resolver] resolver not detected: $(cat "$out")"
  [ ! -e "$CUR_DIR" ] || die "[existing-traefik-resolver] --check created the install directory"
  [ "$(dir_checksum "$dyn")" = "$before" ] || die "[existing-traefik-resolver] --check changed the dynamic directory"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-traefik-resolver] --check restarted the proxy"
  [ "$(docker_list)" = "$list_before" ] || die "[existing-traefik-resolver] --check created a container"
  out="$TMP/existing-traefik-resolver-flags.log"
  if ! run_existing_installer --check --proxy traefik --network "$CUR_NETWORK" --dynamic-dir "$dyn" \
    --entrypoint websecure --cert-resolver "" --preview-host p.example.com >"$out" 2>&1; then cat "$out" >&2; die "[existing-traefik-resolver] --check with explicit flags failed"; fi
  grep -q "Certificate resolver: none" "$out" || die "[existing-traefik-resolver] --cert-resolver '' was not honoured"
  grep -q "Previews: p.example.com" "$out" || die "[existing-traefik-resolver] --preview-host was not honoured"
  if grep -q "Cloudflare" "$out"; then die "[existing-traefik-resolver] warning shown for an explicit single-level preview host"; fi
  [ ! -e "$CUR_DIR" ] || die "[existing-traefik-resolver] flag check created the install directory"
  ok "[existing-traefik-resolver] certificate resolver detected; manual flags override without prompts"
  cleanup_instance
}

run_existing_caddy() {
  setup_existing_project existing-caddy
  local fx="$TMP/existing-caddy-fixture" before out started list_before routes_before routes_after existing_before routes_now
  mkdir -p "$fx"
  chmod 755 "$fx"
  CUR_ADMIN_NETWORK="${CUR_PROJECT}-caddy-admin"
  docker network create --internal "$CUR_ADMIN_NETWORK" >/dev/null
  cat > "$fx/Caddyfile" <<CADDYFILE
{
	admin caddy-admin:2019 {
		origins caddy-admin:2019
	}
}
:443 {
	tls /certs/server.crt /certs/server.key
	respond "existing caddy" 404
}
CADDYFILE
  chmod 644 "$fx/Caddyfile"
  CUR_CADDY_PROJECT="${CUR_PROJECT}-caddy"
  CUR_CADDY_COMPOSE="$fx/compose.yml"
  cat > "$CUR_CADDY_COMPOSE" <<COMPOSEFILE
services:
  caddy:
    image: caddy:2.10
    container_name: $CUR_PROXY_CONTAINER
    command: ["caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile", "--resume"]
    restart: "no"
    networks:
      shared:
        aliases: [caddy]
      admin:
        aliases: [caddy-admin]
    ports:
      - "127.0.0.1::80"
      - "127.0.0.1::443"
    volumes:
      - $fx/Caddyfile:/etc/caddy/Caddyfile:ro
      - $CERTS_PROXY_DIR:/certs:ro
      - caddy_runtime_config:/config
      - caddy_runtime_data:/data
networks:
  shared:
    name: $CUR_NETWORK
    external: true
  admin:
    name: $CUR_ADMIN_NETWORK
    external: true
volumes:
  caddy_runtime_config:
  caddy_runtime_data:
COMPOSEFILE
  chmod 644 "$CUR_CADDY_COMPOSE"
  before=$(dir_checksum "$fx")
  docker compose -f "$CUR_CADDY_COMPOSE" -p "$CUR_CADDY_PROJECT" up -d >/dev/null
  refresh_proxy_ports
  wait_until "existing caddy admin API" 30 caddy_admin_ready
  wait_until "existing caddy HTTPS" 45 proxy_https_ready
  existing_before=$(other_host_response)
  started=$(docker_started_at "$CUR_PROXY_CONTAINER")
  list_before=$(docker_list)
  routes_before=$(caddy_admin_curl "http://caddy-admin:2019/config/apps/http/servers/srv0/routes" 2>/dev/null || true)

  out="$TMP/existing-caddy-check.log"
  if ! run_existing_installer --check >"$out" 2>&1; then cat "$out" >&2; die "[existing-caddy] --check failed"; fi
  grep -q "Caddy admin API:" "$out" && grep -q "Caddy HTTP server: srv0" "$out" && grep -q "Shared network: $CUR_NETWORK" "$out" || die "[existing-caddy] findings missing: $(cat "$out")"
  grep -q "Previews: panel-preview.example.com" "$out" || die "[existing-caddy] zone-based preview default missing: $(cat "$out")"
  [ ! -e "$CUR_DIR" ] || die "[existing-caddy] --check created the install directory"
  [ "$(dir_checksum "$fx")" = "$before" ] || die "[existing-caddy] --check changed the Caddyfile"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-caddy] --check restarted Caddy"
  [ "$(docker_list)" = "$list_before" ] || die "[existing-caddy] --check created a container"
  routes_after=$(caddy_admin_curl "http://caddy-admin:2019/config/apps/http/servers/srv0/routes" 2>/dev/null || true)
  [ "$routes_after" = "$routes_before" ] || die "[existing-caddy] --check changed Caddy routes"
  ok "[existing-caddy] --check changed nothing and showed the plan"

  out="$TMP/existing-caddy-install.log"
  if ! run_existing_installer --yes >"$out" 2>&1; then cat "$out" >&2; die "[existing-caddy] installer failed"; fi
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-caddy] existing Caddy container was restarted"
  grep -qx "ZEROSTACK_TRUSTED_PROXIES=$CUR_PROXY_CONTAINER" "$CUR_DIR/.env" || die "[existing-caddy] the proxy container name was not stored as the trusted proxy"
  [ "$(dir_checksum "$fx")" = "$before" ] || die "[existing-caddy] installer changed the Caddyfile"
  routes_after=$(caddy_admin_curl "http://caddy-admin:2019/config/apps/http/servers/srv0/routes" 2>/dev/null || true)
  printf '%s' "$routes_after" | grep -q '"zero-panel"' || die "[existing-caddy] panel route not added through admin API"
  printf '%s' "$routes_after" | grep -q "$PANEL_HOST" || die "[existing-caddy] panel route lacks the panel host"
  ok "[existing-caddy] installed through the admin API with existing Caddy untouched (start time unchanged)"
  assert_plan_container_names "existing-caddy" "$out"

  grep -q "reverse_proxy zerostack-control:8080" "$out" || die "[existing-caddy] the lines for the Caddyfile are missing"
  exercise_existing_install existing-caddy "$out"
  check_preview existing-caddy "$SITE_ID" "$CSRF"
  [ "$(other_host_response)" = "$existing_before" ] || die "[existing-caddy] existing route changed by the installation"

  log "recreating Caddy from its own compose (the admin network and alias must survive)"
  docker compose -f "$CUR_CADDY_COMPOSE" -p "$CUR_CADDY_PROJECT" up -d --force-recreate >/dev/null
  refresh_proxy_ports
  wait_until "existing caddy admin API after recreate" 30 caddy_admin_ready
  wait_until "existing caddy HTTPS after recreate" 45 proxy_https_ready
  wait_until "[existing-caddy] panel after Caddy recreate" 60 panel_healthy
  wait_until "[existing-caddy] site after Caddy recreate" 60 site_serves
  [ "$(other_host_response)" = "$existing_before" ] || die "[existing-caddy] existing route changed after Caddy recreate"
  started=$(docker_started_at "$CUR_PROXY_CONTAINER")
  ok "[existing-caddy] Caddy recreated from its own compose; network alias, admin API and routes persisted"

  if (cd "$CUR_DIR" && dc exec -T control zerostack admin remove-routes --yes) >"$TMP/existing-caddy-remove-running.log" 2>&1; then
    cat "$TMP/existing-caddy-remove-running.log" >&2
    die "[existing-caddy] remove-routes accepted a running control"
  fi
  grep -q "control is running" "$TMP/existing-caddy-remove-running.log" && grep -q "stop control" "$TMP/existing-caddy-remove-running.log" \
    || die "[existing-caddy] running-control refusal is unclear: $(cat "$TMP/existing-caddy-remove-running.log")"
  if ! caddy_admin_curl "http://caddy-admin:2019/config/apps/http/servers/srv0/routes" 2>/dev/null | grep -q '"zero-panel"'; then
    die "[existing-caddy] panel route disappeared while control was running"
  fi
  ok "[existing-caddy] remove-routes refuses while control answers and says to stop control first"

  doc_stop_control existing-caddy
  doc_admin_remove_routes existing-caddy
  grep -q "written once by deploy/install.sh" "$REMOVE_ROUTES_LOG" || die "[existing-caddy] remove-routes did not warn about the panel route: $(cat "$REMOVE_ROUTES_LOG")"
  grep -q "Restarting control" "$REMOVE_ROUTES_LOG" || die "[existing-caddy] remove-routes did not explain rollback: $(cat "$REMOVE_ROUTES_LOG")"
  grep -q "Removed" "$REMOVE_ROUTES_LOG" || die "[existing-caddy] remove-routes removed nothing: $(cat "$REMOVE_ROUTES_LOG")"
  wait_until "[existing-caddy] panel, site and preview routes gone" 45 zero_routes_gone
  routes_now=$(caddy_admin_curl "http://caddy-admin:2019/config/apps/http/servers/srv0/routes" 2>/dev/null || true)
  same_json "$routes_now" "$routes_before" || die "[existing-caddy] other routes changed or ours remain: $routes_now"
  wait_until "[existing-caddy] saved Caddy configuration clean" 20 caddy_autosave_clean
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-caddy] existing Caddy was restarted by remove-routes"
  [ "$(other_host_response)" = "$existing_before" ] || die "[existing-caddy] existing route changed after remove-routes"
  ok "[existing-caddy] admin remove-routes deleted only our route ids; saved config clean; panel/site/preview not routed, existing route same, proxy not restarted"

  # Rollback path: restarting control restores site and preview routes and certificates; the
  # panel route was added by the installer and stays gone (the command warned).
  dc start control >/dev/null 2>&1 || die "[existing-caddy] could not start control for rollback"
  wait_healthy control 90
  wait_until "[existing-caddy] site and preview routes restored by control" 90 zero_site_routes_back
  routes_now=$(caddy_admin_curl "http://caddy-admin:2019/config/apps/http/servers/srv0/routes" 2>/dev/null || true)
  if printf '%s' "$routes_now" | grep -q '"zero-panel"'; then die "[existing-caddy] panel route came back unexpectedly"; fi
  if ! printf '%s' "$routes_now" | grep -q 'zerostack-site-'; then die "[existing-caddy] site routes did not come back: $routes_now"; fi
  [ "$(other_host_response)" = "$existing_before" ] || die "[existing-caddy] existing route changed after rollback"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-caddy] existing Caddy was restarted on rollback"
  ok "[existing-caddy] restarting control restored site and preview routes from the database; panel route stayed gone as warned"

  doc_stop_control existing-caddy
  doc_admin_remove_routes existing-caddy
  wait_until "[existing-caddy] routes gone again" 45 zero_routes_gone
  routes_now=$(caddy_admin_curl "http://caddy-admin:2019/config/apps/http/servers/srv0/routes" 2>/dev/null || true)
  same_json "$routes_now" "$routes_before" || die "[existing-caddy] other routes changed after second removal: $routes_now"
  wait_until "[existing-caddy] saved Caddy configuration clean after second removal" 20 caddy_autosave_clean
  doc_compose_down existing-caddy
  [ -z "$(dc ps -aq 2>/dev/null || true)" ] || die "[existing-caddy] compose down left containers"
  wait_until "[existing-caddy] routes gone after compose down" 30 zero_routes_gone
  routes_now=$(caddy_admin_curl "http://caddy-admin:2019/config/apps/http/servers/srv0/routes" 2>/dev/null || true)
  same_json "$routes_now" "$routes_before" || die "[existing-caddy] Caddy routes changed by compose down: $routes_now"
  wait_until "[existing-caddy] saved Caddy configuration clean after compose down" 20 caddy_autosave_clean
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-caddy] existing Caddy was restarted by removal"
  [ "$(other_host_response)" = "$existing_before" ] || die "[existing-caddy] existing route changed after compose down"
  grep -q "Removed" "$REMOVE_ROUTES_LOG" || die "[existing-caddy] second remove-routes removed nothing: $(cat "$REMOVE_ROUTES_LOG")"
  ok "[existing-caddy] guide removal left no route ids or saved-config leftovers; control restart brings sites back; proxy not restarted"
  cleanup_instance
}

run_existing_nginx() {
  setup_existing_project existing-nginx
  CUR_PROXY_CONTAINER="${CUR_PROJECT}-nginx"
  docker run -d --name "$CUR_PROXY_CONTAINER" --network "$CUR_NETWORK" \
    -p "127.0.0.1::80" -p "127.0.0.1::443" nginx:alpine >/dev/null
  refresh_proxy_ports
  wait_until "existing nginx running" 60 container_running "$CUR_PROXY_CONTAINER"
  local started out
  started=$(docker_started_at "$CUR_PROXY_CONTAINER")
  out="$TMP/existing-nginx.log"
  if run_existing_installer --yes >"$out" 2>&1; then cat "$out" >&2; die "[existing-nginx] installer accepted nginx"; fi
  [ ! -e "$CUR_DIR" ] || die "[existing-nginx] installer created the install directory"
  [ "$(docker_started_at "$CUR_PROXY_CONTAINER")" = "$started" ] || die "[existing-nginx] installer restarted nginx"
  grep -qi "nginx" "$out" || die "[existing-nginx] message does not name nginx: $(cat "$out")"
  grep -q "is in use" "$out" || die "[existing-nginx] message does not say the port is in use"
  grep -q "Nothing was installed" "$out" || die "[existing-nginx] message does not say nothing changed"
  ok "[existing-nginx] recognised nginx and stopped with a clear message"
  cleanup_instance
}


for tool in docker openssl curl python3; do require_tool "$tool"; done
REAL_DOCKER=$(command -v docker)
export REAL_DOCKER
docker info >/dev/null 2>&1 || die "docker is not available"
docker compose version >/dev/null 2>&1 || die "docker compose is not available"

TMP=$(mktemp -d "${TMPDIR:-/tmp}/zerostack-install-smoke.XXXXXX")
chmod 755 "$TMP"

if [ "${SKIP_BUILD:-0}" != 1 ]; then
  log "building local image $IMAGE (never pushed)"
  if ! docker build -t "$IMAGE" "$ROOT" >"$TMP/build.log" 2>&1; then
    tail -80 "$TMP/build.log" >&2 || true
    die "local image build failed"
  fi
fi
docker image inspect "$IMAGE" >/dev/null 2>&1 || die "local image $IMAGE not found"

generate_certs
python3 - "$TMP/site.zip" <<'PY'
import sys, zipfile
with zipfile.ZipFile(sys.argv[1], "w", zipfile.ZIP_DEFLATED) as z:
    z.writestr("site/index.html", "<!doctype html><html><head><title>Install Smoke</title></head><body><h1>install-smoke-site-ok</h1><p>" + "static content " * 200 + "</p></body></html>")
PY
chmod 644 "$TMP/site.zip"
check_preview_names
check_traefik_owner_helpers
check_installer_security_helpers
check_traefik_discovery
check_version_and_ref
check_port_helpers
check_security_advice
check_one_installation
check_requirements

for proxy in ${SMOKE_ONLY:-caddy traefik standalone existing-traefik existing-traefik-missing existing-traefik-workingdir existing-traefik-env existing-traefik-flags existing-traefik-filename existing-traefik-conflict existing-traefik-resolver existing-caddy existing-nginx}; do
  case "$proxy" in
    caddy | traefik) run_example "$proxy" ;;
    standalone) run_installer ;;
    existing-traefik) run_existing_traefik ;;
    existing-traefik-missing) run_existing_traefik_missing_config ;;
    existing-traefik-workingdir) run_existing_traefik_workingdir ;;
    existing-traefik-env) run_existing_traefik_env ;;
    existing-traefik-flags) run_existing_traefik_flags ;;
    existing-traefik-filename) run_existing_traefik_filename ;;
    existing-traefik-conflict) run_existing_traefik_conflict ;;
    existing-traefik-resolver) run_existing_traefik_resolver_check ;;
    existing-caddy) run_existing_caddy ;;
    existing-nginx) run_existing_nginx ;;
    *) die "unknown install-smoke target $proxy" ;;
  esac
done

log "install smoke passed (${SMOKE_ONLY:-caddy, traefik, standalone, existing-proxies})"
