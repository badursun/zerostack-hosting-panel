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
IMAGE=${ZEROSTACK_IMAGE:-zerostack:install-smoke}
PANEL_HOST=panel.example.com
SITE_HOST=smoke.example.com
SITE_MARKER=install-smoke-site-ok
ADMIN_USER=admin
ADMIN_PASSWORD="install smoke password 12345"

TMP=""
CUR_PROJECT=""
CUR_DIR=""
CUR_PROXY_CONTAINER=""
CUR_NETWORK=""
HTTPS_PORT=""
ADMIN_PORT=""
CA_CERT=""
CERTS_PROXY_DIR=""
PROBE_DIR=""
SUBNET=""
SETUP_CODE=""
CSRF=""
SITE_ID=""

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
  docker compose -p "$CUR_PROJECT" -f "$CUR_DIR/compose.yml" -f "$CUR_DIR/override.yml" \
    --project-directory "$CUR_DIR" --env-file "$CUR_DIR/.env" "$@"
}

cleanup_instance() {
  if [ -n "${CUR_PROJECT:-}" ] && [ -n "${CUR_DIR:-}" ] && [ -f "${CUR_DIR:-}/compose.yml" ]; then
    dc down --volumes --remove-orphans >/dev/null 2>&1 || true
  fi
  if [ -n "${CUR_PROXY_CONTAINER:-}" ]; then
    docker rm -f "$CUR_PROXY_CONTAINER" >/dev/null 2>&1 || true
  fi
  if [ -n "${CUR_NETWORK:-}" ]; then
    docker network rm "$CUR_NETWORK" >/dev/null 2>&1 || true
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
  HTTPS_PORT=""
  ADMIN_PORT=""
}

cleanup_all() {
  cleanup_instance
  if [ -n "${TMP:-}" ] && [ -d "${TMP:-}" ]; then rm -rf "$TMP"; fi
}
trap cleanup_all EXIT

require_tool() {
  command -v "$1" >/dev/null 2>&1 || die "required tool not found: $1"
}

free_port() {
  python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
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
    printf 'subjectAltName=DNS:%s,DNS:%s\nbasicConstraints=CA:FALSE\nkeyUsage=digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\n' \
      "$PANEL_HOST" "$SITE_HOST" > ext.cnf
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

panel() {
  curl -sS --noproxy '*' --cacert "$CA_CERT" \
    --connect-to "$PANEL_HOST:443:127.0.0.1:$HTTPS_PORT" "$@"
}

caddy_admin_ready() {
  [ "$(curl -s --noproxy '*' -o /dev/null -w '%{http_code}' --max-time 3 \
    "http://127.0.0.1:$ADMIN_PORT/config/" 2>/dev/null || true)" = 200 ]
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
	admin 0.0.0.0:2019 {
		origins caddy:2019 127.0.0.1:$ADMIN_PORT
	}
}
https://$PANEL_HOST {
	tls /certs/server.crt /certs/server.key
	reverse_proxy control:8080
}
CADDYFILE
      chmod 644 "$CUR_DIR/Caddyfile"
      docker run -d --name "$CUR_PROXY_CONTAINER" --network "$CUR_NETWORK" --network-alias caddy \
        -p "127.0.0.1:$HTTPS_PORT:443" -p "127.0.0.1:$ADMIN_PORT:2019" \
        -v "$CUR_DIR/Caddyfile:/etc/caddy/Caddyfile:ro" -v "$CERTS_PROXY_DIR:/certs:ro" \
        caddy:2.10 caddy run --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null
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
        servers: [{url: "http://control:8080"}]
PANELFILE
      cat > "$dyn/certs.yml" <<CERTSFILE
tls:
  certificates:
    - certFile: /certs/server.crt
      keyFile: /certs/server.key
CERTSFILE
      chmod 644 "$dyn/panel.yml" "$dyn/certs.yml"
      docker run -d --name "$CUR_PROXY_CONTAINER" --network "$CUR_NETWORK" --network-alias traefik \
        -p "127.0.0.1:$HTTPS_PORT:443" \
        -v "$dyn:/dyn" -v "$CERTS_PROXY_DIR:/certs:ro" \
        traefik:v3.6 --providers.file.directory=/dyn --providers.file.watch=true \
        --entrypoints.websecure.address=:443 --log.level=ERROR >/dev/null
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
ZEROSTACK_TRUSTED_PROXIES=$SUBNET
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
  HTTPS_PORT=$(free_port)
  ADMIN_PORT=$(free_port)
  if [ "$ADMIN_PORT" = "$HTTPS_PORT" ]; then ADMIN_PORT=$(free_port); fi

  log "[$proxy] project=$CUR_PROJECT https=127.0.0.1:$HTTPS_PORT"
  cp "$ROOT/deploy/compose/$proxy/compose.yml" "$CUR_DIR/compose.yml"
  CUR_NETWORK="${CUR_PROJECT}-net"
  docker network create "$CUR_NETWORK" >/dev/null
  SUBNET=$(docker network inspect -f '{{(index .IPAM.Config 0).Subnet}}' "$CUR_NETWORK" 2>/dev/null || true)
  [ -n "$SUBNET" ] || SUBNET="0.0.0.0/0"

  write_env_and_override "$proxy"
  start_proxy "$proxy"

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

  code=$(panel -b "$CUR_DIR/cookies" -c "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H "X-CSRF-Token: $CSRF" \
    -F "name=Install Smoke" -F "domain=$SITE_HOST" -F "expires_on=2030-01-01" -F "file=@$TMP/site.zip" \
    -o "$CUR_DIR/site.json" -w '%{http_code}' "https://$PANEL_HOST/api/sites" || true)
  [ "$code" = 201 ] || die "[$proxy] create site returned HTTP $code: $(cat "$CUR_DIR/site.json" 2>/dev/null || true)"
  SITE_ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["site"]["id"])' "$CUR_DIR/site.json")
  [ -n "$SITE_ID" ] || die "[$proxy] site response missing id"
  ok "[$proxy] site $SITE_ID published"

  wait_until "site HTTPS through $proxy" 120 site_serves
  ok "[$proxy] site fetched through proxy over HTTPS with the local CA"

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
  HTTPS_PORT=$(free_port)
  http_port=$(free_port)
  log "[$proxy] project=$CUR_PROJECT https=127.0.0.1:$HTTPS_PORT"
  installer() {
    COMPOSE_PROJECT_NAME="$CUR_PROJECT" ZEROSTACK_IMAGE="$IMAGE" ZEROSTACK_HTTP_PORT="$http_port" ZEROSTACK_HTTPS_PORT="$HTTPS_PORT" \
      ZEROSTACK_CADDY_OPTION=local_certs bash -s -- --source "$ROOT" --dir "$CUR_DIR" --ip 203.0.113.10 "$@" <"$ROOT/deploy/install.sh"
  }

  # What it must refuse, without leaving anything behind.
  if installer --domain "not a domain" --yes >"$TMP/refused.log" 2>&1 || [ -e "$CUR_DIR" ]; then die "[$proxy] accepted a wrong domain"; fi
  python3 -m http.server "$HTTPS_PORT" --bind 127.0.0.1 >/dev/null 2>&1 &
  local busy=$!
  port_open() { (exec 3<>"/dev/tcp/127.0.0.1/$HTTPS_PORT") 2>/dev/null; }
  wait_until "a busy port" 10 port_open
  if installer --domain "$PANEL_HOST" --yes >"$TMP/refused.log" 2>&1 || [ -e "$CUR_DIR" ]; then kill "$busy"; die "[$proxy] accepted a port in use"; fi
  kill "$busy"
  wait "$busy" 2>/dev/null || true
  grep -q "is in use" "$TMP/refused.log" || die "[$proxy] did not say why: $(cat "$TMP/refused.log")"
  ok "[$proxy] refuses a wrong domain and a port in use"

  out="$TMP/installer.log"
  installer --domain "$PANEL_HOST" --yes >"$out" 2>&1 || { cat "$out" >&2; die "[$proxy] installer failed"; }
  echo "services: {}" >"$CUR_DIR/override.yml"
  [ "$(python3 -c 'import os,sys; print(oct(os.stat(sys.argv[1]).st_mode & 0o777))' "$CUR_DIR/.env")" = 0o600 ] || die "[$proxy] .env is readable by others"
  SETUP_CODE=$(sed -n 's/.*one-time code: \([A-Za-z0-9_-]*\)$/\1/p' "$out")
  [ -n "$SETUP_CODE" ] || { cat "$out" >&2; die "[$proxy] no one-time code shown"; }
  ok "[$proxy] installed; panel address and one-time code shown"

  local old_ca=$CA_CERT
  CA_CERT="$TMP/standalone-ca.crt"
  docker cp "$(container_ids caddy):/data/caddy/pki/authorities/local/root.crt" "$CA_CERT" >/dev/null
  wait_until "panel HTTPS /api/health" 60 panel_healthy
  code=$(panel -c "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H 'Content-Type: application/json' \
    -d "{\"token\":\"$SETUP_CODE\",\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASSWORD\"}" \
    -o "$CUR_DIR/setup.json" -w '%{http_code}' "https://$PANEL_HOST/api/setup" || true)
  [ "$code" = 200 ] || die "[$proxy] first-install setup returned HTTP $code"
  CSRF=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["csrf_token"])' "$CUR_DIR/setup.json")
  code=$(panel -b "$CUR_DIR/cookies" -H "Origin: https://$PANEL_HOST" -H "X-CSRF-Token: $CSRF" \
    -F "name=Install Smoke" -F "domain=$SITE_HOST" -F "expires_on=2030-01-01" -F "file=@$TMP/site.zip" \
    -o "$CUR_DIR/site.json" -w '%{http_code}' "https://$PANEL_HOST/api/sites" || true)
  [ "$code" = 201 ] || die "[$proxy] create site returned HTTP $code"
  wait_until "site HTTPS through its own Caddy" 60 site_serves
  ok "[$proxy] site published and served over HTTPS"

  # The sites stay reachable when the web server restarts, without waiting for ZeroStack.
  dc stop control >/dev/null 2>&1
  before=$(started_at caddy)
  dc restart caddy >/dev/null 2>&1
  wait_restarted_healthy caddy "$before" 60
  wait_until "site HTTPS after a Caddy restart" 30 site_serves
  ok "[$proxy] routes survive a restart of the web server"

  if installer --domain "$PANEL_HOST" --yes >"$TMP/refused.log" 2>&1; then die "[$proxy] installed over an installation"; fi
  [ -f "$CUR_DIR/.env" ] || die "[$proxy] a second run touched the installation"
  ok "[$proxy] a second run changes nothing"
  CA_CERT=$old_ca
  cleanup_instance
  ok "[$proxy] instance cleaned up"
}

for tool in docker openssl curl python3; do require_tool "$tool"; done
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

for proxy in ${SMOKE_ONLY:-caddy traefik standalone}; do
  if [ "$proxy" = standalone ]; then run_installer; else run_example "$proxy"; fi
done

log "install smoke passed (${SMOKE_ONLY:-caddy, traefik, standalone})"
