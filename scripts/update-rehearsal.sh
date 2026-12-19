#!/usr/bin/env bash
# Docker Compose update rehearsal (P9 / ADR-0006).
#
# Builds a local vA image (never pushed) with a throwaway signing key embedded only in a
# temporary build context, builds vB and vC binaries for the same platform (also signed with
# the throwaway key), serves them from a local HTTPS release server, and runs control+origin
# with docker compose under the project name zs-rehearsal.
#
# It checks:
#   1. vA -> vB from the panel API under constant site load: zero failed requests, origin
#      re-execs into vB without a container restart, control comes back as vB.
#   2. Container restart keeps running vB and the published site.
#   3. vC fails its health gate: launcher takes it back twice, restores the pre-update database
#      snapshot (a setting written through the vC panel is gone), vC is blocked and origin
#      never switches to it.
#   4. admin rollback from vB to the embedded vA works with control and origin stopped.
#
# The test key exists only in the temporary directory and is never written into the source
# tree or committed. Only the zs-rehearsal project's own containers, volumes and network and
# its own local image are removed; no prune command is used and no other container, volume or
# port is touched.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
PROJECT=zs-rehearsal
VERSION_A=v0.1.0
VERSION_B=v0.2.0
VERSION_C=v0.3.0
PANEL_HOST=127.0.0.1
SITE_HOST=rehearsal.example.com
SITE_MARKER=update-rehearsal-site-ok
ADMIN_USER=admin
ADMIN_PASSWORD="update rehearsal password 12345"
RELEASE_HOST=host.docker.internal

TMP=$(mktemp -d /tmp/zerostack-update-rehearsal.XXXXXX)
chmod 755 "$TMP"
CUR_DIR="$TMP/compose"
mkdir -p "$CUR_DIR"

IMAGE=""
RELEASE_PID=""
LOAD_PID=""
CONTROL_PORT=""
ORIGIN_PORT=""
ORIGIN_ADMIN_PORT=""
RELEASE_PORT=""
ARCH=""
CSRF=""
PANEL=""

log() { printf '== %s\n' "$*"; }
ok() { printf 'ok  %s\n' "$*"; }

dc() {
  docker compose -p "$PROJECT" -f "$CUR_DIR/compose.yml" --project-directory "$CUR_DIR" --env-file "$CUR_DIR/.env" "$@"
}

die() {
  printf 'UPDATE REHEARSAL FAIL: %s\n' "$*" >&2
  if [ -n "${CUR_DIR:-}" ] && [ -f "$CUR_DIR/compose.yml" ]; then
    echo "--- compose ps" >&2
    dc ps >&2 2>/dev/null || true
    echo "--- compose logs" >&2
    dc logs --tail 80 control origin >&2 2>/dev/null || true
  fi
  if [ -f "$TMP/release.log" ]; then
    echo "--- release server log" >&2
    tail -20 "$TMP/release.log" >&2 || true
  fi
  if [ -f "$TMP/load.log" ]; then
    echo "--- load log" >&2
    tail -20 "$TMP/load.log" >&2 || true
  fi
  exit 1
}

cleanup() {
  if [ -n "${LOAD_PID:-}" ]; then
    kill "$LOAD_PID" >/dev/null 2>&1 || true
    wait "$LOAD_PID" >/dev/null 2>&1 || true
  fi
  if [ -n "${RELEASE_PID:-}" ]; then
    kill "$RELEASE_PID" >/dev/null 2>&1 || true
    wait "$RELEASE_PID" >/dev/null 2>&1 || true
  fi
  if [ -n "${CUR_DIR:-}" ] && [ -f "${CUR_DIR:-}/compose.yml" ]; then
    dc down --volumes --remove-orphans >/dev/null 2>&1 || true
  fi
  # Fallback by exact own names in case the compose file could not be parsed.
  for v in "${PROJECT}_control" "${PROJECT}_content" "${PROJECT}_releases"; do
    docker volume rm "$v" >/dev/null 2>&1 || true
  done
  docker network rm "${PROJECT}_default" >/dev/null 2>&1 || true
  if [ -n "${IMAGE:-}" ]; then
    docker rmi -f "$IMAGE" >/dev/null 2>&1 || true
  fi
  if [ -d "${TMP:-}" ]; then rm -rf "$TMP"; fi
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP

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

json_get() { # json_get <file> <dotted path>
  python3 - "$1" "$2" <<'PY'
import json, sys
data = json.load(open(sys.argv[1]))
for part in sys.argv[2].split("."):
    if isinstance(data, list):
        data = data[int(part)]
    elif isinstance(data, dict):
        data = data.get(part)
    else:
        data = None
if data is True:
    print("true")
elif data is False:
    print("false")
elif data is None:
    print("")
elif isinstance(data, (dict, list)):
    print(json.dumps(data, separators=(",", ":")))
else:
    print(data)
PY
}

build_context() {
  mkdir -p "$TMP/context"
  # Tracked and untracked-but-not-ignored source: the working tree is what gets rehearsed.
  (cd "$ROOT" && git ls-files -z --cached --others --exclude-standard | tar --null -T - -cf -) | tar -xf - -C "$TMP/context"
  chmod 755 "$TMP/context"
}

generate_test_key() {
  (cd "$ROOT" && go build -o "$TMP/releasesign" ./tools/releasesign)
  "$TMP/releasesign" keygen -out "$TMP/release.key" >"$TMP/keygen.out"
  chmod 600 "$TMP/release.key"
  local line
  line=$(grep -E '^[0-9a-f]{16} ' "$TMP/keygen.out" | head -n 1)
  [ -n "$line" ] || die "releasesign keygen did not print a public key"
  {
    echo "# Throwaway test key for the update rehearsal only; never committed."
    echo "$line"
  } >"$TMP/keys.txt"
  chmod 644 "$TMP/keys.txt"
  cp "$TMP/keys.txt" "$TMP/context/internal/update/keys.txt"
}

generate_tls() {
  mkdir -p "$TMP/tls"
  (
    cd "$TMP/tls"
    openssl req -x509 -newkey rsa:2048 -nodes -keyout ca.key -out ca.crt -days 2 \
      -subj "/CN=ZeroStack Update Rehearsal CA" >/dev/null 2>&1
    openssl req -newkey rsa:2048 -nodes -keyout server.key -out server.csr \
      -subj "/CN=$RELEASE_HOST" >/dev/null 2>&1
    printf 'subjectAltName=DNS:%s\nbasicConstraints=CA:FALSE\nkeyUsage=digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\n' \
      "$RELEASE_HOST" > ext.cnf
    openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
      -out server.crt -days 2 -sha256 -extfile ext.cnf >/dev/null 2>&1
  )
  chmod 644 "$TMP/tls/ca.crt" "$TMP/tls/server.crt" "$TMP/tls/server.key"
}

start_release_server() {
  mkdir -p "$TMP/release"
  chmod 755 "$TMP/release"
  cat >"$TMP/releaseserver.py" <<'PY'
import functools, http.server, ssl, sys
port = int(sys.argv[1])
directory, cert, key = sys.argv[2], sys.argv[3], sys.argv[4]

class Handler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, fmt, *args):
        pass

httpd = http.server.ThreadingHTTPServer(("0.0.0.0", port), functools.partial(Handler, directory=directory))
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(cert, key)
httpd.socket = ctx.wrap_socket(httpd.socket, server_side=True)
httpd.serve_forever()
PY
  RELEASE_PORT=$(free_port)
  python3 "$TMP/releaseserver.py" "$RELEASE_PORT" "$TMP/release" "$TMP/tls/server.crt" "$TMP/tls/server.key" >"$TMP/release.log" 2>&1 &
  RELEASE_PID=$!
  local deadline=$(( $(date +%s) + 15 ))
  while [ "$(date +%s)" -lt "$deadline" ]; do
    if curl -sk --noproxy '*' -o /dev/null --max-time 2 "https://127.0.0.1:$RELEASE_PORT/" 2>/dev/null; then
      return 0
    fi
    sleep 0.3
  done
  die "local HTTPS release server did not start"
}

build_image() {
  IMAGE="zs-rehearsal:vA-$$"
  log "building local $VERSION_A image $IMAGE with a throwaway test key (never pushed)"
  if ! docker build -t "$IMAGE" \
    --build-arg "VERSION=$VERSION_A" --build-arg COMMIT=rehearsal --build-arg "DATE=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    "$TMP/context" >"$TMP/build.log" 2>&1; then
    tail -80 "$TMP/build.log" >&2 || true
    die "local image build failed"
  fi
  ARCH=$(docker image inspect -f '{{.Architecture}}' "$IMAGE")
  [ "$ARCH" = amd64 ] || [ "$ARCH" = arm64 ] || die "unexpected image architecture $ARCH"
}

prepare_vc_overlay() {
  mkdir -p "$TMP/vc"
  python3 - "$ROOT" "$TMP" <<'PY'
import json, pathlib, re, sys
root, tmp = pathlib.Path(sys.argv[1]), pathlib.Path(sys.argv[2])
server = (root / "internal/control/server.go").read_text()
# gofmt aligns the values, so the number of spaces changes with the fields around it.
server, n = re.subn(r"healthGateTimeout: +120 \* time\.Second,", "healthGateTimeout: 12 * time.Second,", server)
assert n == 1, f"healthGateTimeout line found {n} times"
(tmp / "vc/server.go").write_text(server)
svc = (root / "internal/control/update_service.go").read_text()
old = "func (s *Server) healthSelfTest(ctx context.Context) error {\n"
assert old in svc, "healthSelfTest signature not found"
(tmp / "vc/update_service.go").write_text(
    svc.replace(old, old + '\treturn errors.New("rehearsal: this release must fail its health gate")\n', 1)
)
json.dump({"Replace": {
    str(root / "internal/update/keys.txt"): str(tmp / "keys.txt"),
    str(root / "internal/control/server.go"): str(tmp / "vc/server.go"),
    str(root / "internal/control/update_service.go"): str(tmp / "vc/update_service.go"),
}}, open(tmp / "overlay-vC.json", "w"))
json.dump({"Replace": {
    str(root / "internal/update/keys.txt"): str(tmp / "keys.txt"),
}}, open(tmp / "overlay-vB.json", "w"))
PY
}

build_binary() { # build_binary <version> <overlay> <output>
  local version=$1 overlay=$2 out=$3
  (cd "$ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -trimpath -tags nodynamic \
    -overlay "$overlay" \
    -ldflags "-s -w \
      -X github.com/badursun/zerostack-hosting-panel/internal/buildinfo.Version=$version \
      -X github.com/badursun/zerostack-hosting-panel/internal/buildinfo.Commit=rehearsal \
      -X github.com/badursun/zerostack-hosting-panel/internal/buildinfo.Date=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    -o "$out" ./cmd/zerostack)
}

publish_release() { # publish_release <version> <overlay>
  local version=$1 overlay=$2
  local stage="$TMP/stage-$version"
  mkdir -p "$stage"
  local bin="$stage/zerostack_$version"
  build_binary "$version" "$overlay" "$bin"
  python3 - "$version" "$bin" "$ARCH" "$RELEASE_PORT" "$RELEASE_HOST" "$ROOT" "$stage" <<'PY'
import hashlib, json, os, sys, time
version, binary, arch, port, host, root, stage = sys.argv[1:]
data = open(binary, "rb").read()
migrations = [f for f in os.listdir(os.path.join(root, "internal/db/migrations")) if f.endswith(".sql")]
release = {
    "format": 1,
    "version": version,
    "min_updatable_from": "v0.1.0",
    "schema_version": len(migrations),
    "published_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    "changelog_md": "Rehearsal release " + version,
    "assets": {
        f"linux/{arch}": {
            "url": f"https://{host}:{port}/zerostack_{version}",
            "sha256": hashlib.sha256(data).hexdigest(),
            "size": len(data),
        }
    },
}
json.dump(release, open(os.path.join(stage, "release.json"), "w"))
PY
  ZEROSTACK_RELEASE_KEY=$(cat "$TMP/release.key") "$TMP/releasesign" sign "$stage/release.json"
  cp "$bin" "$TMP/release/zerostack_$version"
  chmod 644 "$TMP/release/zerostack_$version"
  # Signature before description: a reader sees either the old pair or the new one.
  cp "$stage/release.json.sig" "$TMP/release/release.json.sig.tmp"
  mv "$TMP/release/release.json.sig.tmp" "$TMP/release/release.json.sig"
  cp "$stage/release.json" "$TMP/release/release.json.tmp"
  mv "$TMP/release/release.json.tmp" "$TMP/release/release.json"
}

write_compose() {
  CONTROL_PORT=$(free_port)
  ORIGIN_PORT=$(free_port)
  ORIGIN_ADMIN_PORT=$(free_port)
  [ "$ORIGIN_PORT" != "$CONTROL_PORT" ] && [ "$ORIGIN_ADMIN_PORT" != "$CONTROL_PORT" ] && [ "$ORIGIN_ADMIN_PORT" != "$ORIGIN_PORT" ] || die "port allocation clash"
  local secret
  secret=$(openssl rand -base64 32 | tr -d '\r\n')
  cat >"$CUR_DIR/.env" <<ENVFILE
ZEROSTACK_PANEL_HOST=$PANEL_HOST
ZEROSTACK_DEV=true
ZEROSTACK_SECRET_KEY=$secret
ZEROSTACK_PROXY=none
ZEROSTACK_PREVIEW_HOST=off
ZEROSTACK_TRUSTED_PROXIES=127.0.0.1/32
ZEROSTACK_BUSINESS_TZ=UTC
ZEROSTACK_LOG_FORMAT=text
ZEROSTACK_LOG_LEVEL=info
ZEROSTACK_ORIGIN_RELOAD=200ms
ZEROSTACK_ORIGIN_ADMIN_ADDR=0.0.0.0:8091
ZEROSTACK_UPDATE_MODE=in-app
ZEROSTACK_UPDATE_URL=https://$RELEASE_HOST:$RELEASE_PORT
ENVFILE
  cat >"$CUR_DIR/compose.yml" <<COMPOSEFILE
name: $PROJECT

x-zerostack: &zerostack
  image: $IMAGE
  env_file: .env
  user: "65532:65532"
  read_only: true
  cap_drop: [ALL]
  security_opt: [no-new-privileges:true]
  restart: unless-stopped

services:
  control:
    <<: *zerostack
    command: ["control"]
    volumes:
      - control:/var/lib/zerostack/control
      - content:/var/lib/zerostack/content
      - releases:/var/lib/zerostack/releases
      - $TMP/tls:/certs:ro
    environment:
      SSL_CERT_FILE: /certs/ca.crt
    extra_hosts:
      - "$RELEASE_HOST:host-gateway"
    ports:
      - "127.0.0.1:$CONTROL_PORT:8080"
    healthcheck:
      test: ["CMD", "/usr/local/bin/zerostack", "healthcheck", "control"]
      interval: 2s
      timeout: 5s
      retries: 30
      start_period: 5s

  origin:
    <<: *zerostack
    command: ["origin"]
    volumes:
      # nocopy: only control fills the new volumes, or both at once get in each other's way.
      - content:/var/lib/zerostack/content:ro,nocopy
      - releases:/var/lib/zerostack/releases:ro,nocopy
    ports:
      - "127.0.0.1:$ORIGIN_PORT:8081"
      - "127.0.0.1:$ORIGIN_ADMIN_PORT:8091"
    healthcheck:
      test: ["CMD", "/usr/local/bin/zerostack", "healthcheck", "origin"]
      interval: 2s
      timeout: 5s
      retries: 30
      start_period: 5s

volumes:
  control:
  content:
  releases:
COMPOSEFILE
  chmod 644 "$CUR_DIR/.env" "$CUR_DIR/compose.yml"
  PANEL="http://$PANEL_HOST:$CONTROL_PORT"
}

container_id() { # container_id <service>
  dc ps -q "$1" 2>/dev/null | head -n 1 || true
}

health_status() { # health_status <service>
  local cid st
  cid=$(container_id "$1")
  if [ -z "$cid" ]; then
    echo missing
    return 0
  fi
  st=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$cid" 2>/dev/null || true)
  [ -n "$st" ] || st=missing
  echo "$st"
}

restart_count() { # restart_count <service>
  local cid
  cid=$(container_id "$1")
  [ -n "$cid" ] || { echo 0; return 0; }
  docker inspect -f '{{.RestartCount}}' "$cid" 2>/dev/null || echo 0
}

wait_healthy() { # wait_healthy <service> <seconds>
  local svc=$1 limit=$2
  local deadline=$(( $(date +%s) + limit )) st=starting
  while [ "$(date +%s)" -lt "$deadline" ]; do
    st=$(health_status "$svc")
    if [ "$st" = healthy ]; then
      return 0
    fi
    sleep 1
  done
  die "$svc healthcheck not healthy after ${limit}s (last: $st)"
}

extract_setup_code() {
  local cid logs token
  cid=$(container_id control)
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

panel() {
  curl -sS --noproxy '*' --max-time 30 -b "$CUR_DIR/cookies" -c "$CUR_DIR/cookies" -H "Origin: $PANEL" "$@"
}

control_version() {
  curl -s --noproxy '*' --max-time 2 "$PANEL/api/health" 2>/dev/null | python3 -c '
import json, sys
try:
    print(json.load(sys.stdin).get("version", ""))
except Exception:
    print("")
' 2>/dev/null || true
}

origin_version() {
  curl -s --noproxy '*' --max-time 2 "http://127.0.0.1:$ORIGIN_ADMIN_PORT/healthz" 2>/dev/null | python3 -c '
import json, sys
try:
    print(json.load(sys.stdin).get("version", ""))
except Exception:
    print("")
' 2>/dev/null || true
}

wait_version() { # wait_version control|origin <expected> <seconds>
  local which=$1 want=$2 limit=$3
  local deadline=$(( $(date +%s) + limit )) seen=""
  while [ "$(date +%s)" -lt "$deadline" ]; do
    if [ "$which" = control ]; then seen=$(control_version); else seen=$(origin_version); fi
    if [ "$seen" = "$want" ]; then
      return 0
    fi
    sleep 0.3
  done
  die "$which version is '$seen', want $want after ${limit}s"
}

site_ok() {
  local body
  body=$(curl -s --noproxy '*' --max-time 3 -H "Host: $SITE_HOST" "http://127.0.0.1:$ORIGIN_PORT/" 2>/dev/null || true)
  case "$body" in
    *"$SITE_MARKER"*) return 0 ;;
    *) return 1 ;;
  esac
}

setup_admin() {
  wait_until "setup code in control logs" 40 wait_setup_code
  local code
  code=$(panel -H 'Content-Type: application/json' \
    -d "{\"token\":\"$SETUP_CODE\",\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASSWORD\"}" \
    -o "$CUR_DIR/setup.json" -w '%{http_code}' "$PANEL/api/setup" || true)
  [ "$code" = 200 ] || die "setup returned HTTP $code: $(cat "$CUR_DIR/setup.json" 2>/dev/null || true)"
  CSRF=$(json_get "$CUR_DIR/setup.json" csrf_token)
  [ -n "$CSRF" ] || die "setup response has no csrf_token"
  ok "administrator created through the setup token"
}

publish_site() {
  python3 - "$TMP/site.zip" "$SITE_MARKER" <<'PY'
import sys, zipfile
with zipfile.ZipFile(sys.argv[1], "w", zipfile.ZIP_DEFLATED) as z:
    z.writestr("index.html", "<!doctype html><html><head><title>Update Rehearsal</title></head><body><h1>" +
               sys.argv[2] + "</h1><p>" + "static content " * 200 + "</p></body></html>")
PY
  local code
  code=$(panel -H "X-CSRF-Token: $CSRF" \
    -F "name=Rehearsal" -F "domain=$SITE_HOST" -F "expires_on=2030-01-01" -F "file=@$TMP/site.zip" \
    -o "$CUR_DIR/site.json" -w '%{http_code}' "$PANEL/api/sites" || true)
  [ "$code" = 201 ] || die "site creation returned HTTP $code: $(cat "$CUR_DIR/site.json" 2>/dev/null || true)"
  wait_until "published site on origin" 40 site_ok
  ok "site published and served by origin"
}

check_update() {
  panel -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' -d '{}' \
    -o "$CUR_DIR/update.json" -w '%{http_code}' "$PANEL/api/update/check" || true
}

check_expect_available() { # check_expect_available <version>
  local want=$1 code avail have
  code=$(check_update)
  [ "$code" = 200 ] || die "update check returned HTTP $code: $(cat "$CUR_DIR/update.json" 2>/dev/null || true)"
  avail=$(json_get "$CUR_DIR/update.json" available)
  have=$(json_get "$CUR_DIR/update.json" release.version)
  [ "$avail" = true ] || die "update check did not offer $want (available=$avail): $(cat "$CUR_DIR/update.json")"
  [ "$have" = "$want" ] || die "update check offered '$have', want $want"
  ok "update check offers $want"
}

apply_update() { # apply_update <version> -> prints HTTP code, body in apply.json
  local version=$1
  panel -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' \
    -d "{\"version\":\"$version\",\"password\":\"$ADMIN_PASSWORD\"}" \
    -o "$CUR_DIR/apply.json" -w '%{http_code}' "$PANEL/api/update/apply" || true
}

start_load() {
  rm -f "$TMP/load.stop" "$TMP/load.ready" "$TMP/load.result"
  cat >"$TMP/load.py" <<'PY'
import http.client, json, os, sys, threading, time
host, port, site, marker, stop_file, ready_file, result_file = (
    sys.argv[1], int(sys.argv[2]), sys.argv[3], sys.argv[4], sys.argv[5], sys.argv[6], sys.argv[7])
lock = threading.Lock()
stats = {"total": 0, "failed": 0, "errors": []}

def record(ok, err=None):
    with lock:
        stats["total"] += 1
        if not ok:
            stats["failed"] += 1
            if len(stats["errors"]) < 10:
                stats["errors"].append(str(err))

def attempt(conn):
    conn.request("GET", "/", headers={"Host": site, "Connection": "keep-alive"})
    res = conn.getresponse()
    body = res.read()
    if res.status != 200 or marker.encode() not in body:
        raise RuntimeError(f"status {res.status}, {len(body)} bytes")

def worker_keepalive():
    conn = None
    while not os.path.exists(stop_file):
        try:
            if conn is None:
                conn = http.client.HTTPConnection(host, port, timeout=5)
            try:
                attempt(conn)
                record(True)
            except (http.client.RemoteDisconnected, ConnectionResetError, BrokenPipeError):
                # An idle keep-alive connection closed between requests: reconnect once,
                # as HTTP clients do; this is not a failed request.
                try:
                    conn.close()
                except Exception:
                    pass
                conn = http.client.HTTPConnection(host, port, timeout=5)
                attempt(conn)
                record(True)
        except Exception as e:
            record(False, e)
            try:
                conn.close()
            except Exception:
                pass
            conn = None
        time.sleep(0.005)

def worker_new():
    while not os.path.exists(stop_file):
        conn = http.client.HTTPConnection(host, port, timeout=5)
        try:
            attempt(conn)
            record(True)
        except Exception as e:
            record(False, e)
        finally:
            try:
                conn.close()
            except Exception:
                pass
        time.sleep(0.005)

workers = [threading.Thread(target=worker_keepalive) for _ in range(4)] + \
          [threading.Thread(target=worker_new) for _ in range(4)]
for w in workers:
    w.start()
time.sleep(0.2)
open(ready_file, "w").write("ready")
while not os.path.exists(stop_file):
    time.sleep(0.05)
for w in workers:
    w.join(timeout=10)
with lock:
    data = dict(stats)
json.dump(data, open(result_file, "w"))
PY
  python3 "$TMP/load.py" 127.0.0.1 "$ORIGIN_PORT" "$SITE_HOST" "$SITE_MARKER" \
    "$TMP/load.stop" "$TMP/load.ready" "$TMP/load.result" >"$TMP/load.log" 2>&1 &
  LOAD_PID=$!
  wait_until "load generator ready" 20 test -f "$TMP/load.ready"
  sleep 0.5
}

stop_load() {
  touch "$TMP/load.stop"
  wait "$LOAD_PID" >/dev/null 2>&1 || true
  LOAD_PID=""
  [ -f "$TMP/load.result" ] || die "load generator wrote no result"
  local summary
  if ! summary=$(python3 - "$TMP/load.result" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
print(f"{d['total']} requests, {d['failed']} failed", d.get("errors", [])[:5])
sys.exit(0 if d["failed"] == 0 and d["total"] >= 100 else 1)
PY
  ); then
    die "site load saw failures or too few requests: $summary"
  fi
  ok "site load: $summary"
}

put_language() { # put_language <code> -> prints HTTP code
  local lang=$1
  panel -X PUT -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' \
    -d "{\"public_pages_language\":\"$lang\"}" \
    -o "$CUR_DIR/settings.json" -w '%{http_code}' "$PANEL/api/settings" || true
}

language() {
  panel -o "$CUR_DIR/settings-get.json" "$PANEL/api/settings" >/dev/null 2>&1 || true
  json_get "$CUR_DIR/settings-get.json" public_pages_language
}

update_field() { # update_field <dotted path> from GET /api/update
  panel -o "$CUR_DIR/update-view.json" "$PANEL/api/update" >/dev/null 2>&1 || true
  json_get "$CUR_DIR/update-view.json" "$1"
}

blocked_has() { # blocked_has <version>
  panel -o "$CUR_DIR/update-view.json" "$PANEL/api/update" >/dev/null 2>&1 || true
  python3 - "$CUR_DIR/update-view.json" "$1" <<'PY'
import json, sys
data = json.load(open(sys.argv[1]))
sys.exit(0 if sys.argv[2] in data.get("blocked", []) else 1)
PY
}

# --- main -------------------------------------------------------------------------------

for tool in docker go openssl curl python3 git; do require_tool "$tool"; done
docker info >/dev/null 2>&1 || die "docker is not available"
docker compose version >/dev/null 2>&1 || die "docker compose is not available"

log "generating a throwaway release key in $TMP (never committed)"
build_context
generate_test_key
generate_tls
start_release_server
build_image
prepare_vc_overlay
write_compose

log "starting compose project $PROJECT (control+origin on random localhost ports)"
if ! dc up -d >"$CUR_DIR/up.log" 2>&1; then
  cat "$CUR_DIR/up.log" >&2
  die "docker compose up failed"
fi
wait_healthy control 180
wait_healthy origin 180
wait_version control "$VERSION_A" 60
wait_version origin "$VERSION_A" 60
ok "control and origin run $VERSION_A"

setup_admin
publish_site

# Publish vB and update through the panel API under constant load.
publish_release "$VERSION_B" "$TMP/overlay-vB.json"
check_expect_available "$VERSION_B"

control_restarts_before=$(restart_count control)
origin_restarts_before=$(restart_count origin)
start_load
log "applying $VERSION_B from the panel API under load"
code=$(apply_update "$VERSION_B")
[ "$code" = 202 ] || die "apply $VERSION_B returned HTTP $code: $(cat "$CUR_DIR/apply.json" 2>/dev/null || true)"
wait_version control "$VERSION_B" 120
ok "control is back as $VERSION_B"
wait_version origin "$VERSION_B" 60
ok "origin handed over to $VERSION_B"
# Let the load generator observe the new version for a moment.
sleep 1
stop_load

control_restarts_after=$(restart_count control)
origin_restarts_after=$(restart_count origin)
[ "$control_restarts_after" -gt "$control_restarts_before" ] || die "control container did not restart for the update (restarts $control_restarts_before -> $control_restarts_after)"
[ "$origin_restarts_after" = "$origin_restarts_before" ] || die "origin container restarted during hand-over (restarts $origin_restarts_before -> $origin_restarts_after)"
ok "control restarted for the update; origin switched in place (container restarts unchanged)"
wait_until "site on origin after update" 30 site_ok

# Container restart keeps vB (image vA launcher picks the healthy vB release).
log "restarting the compose containers"
dc restart control origin >/dev/null
wait_healthy control 180
wait_healthy origin 180
wait_version control "$VERSION_B" 90
wait_version origin "$VERSION_B" 90
wait_until "site after container restart" 30 site_ok
lang=$(language)
[ "$lang" = en ] || die "settings after restart: '$lang', want en"
ok "container restart kept $VERSION_B and the published site"

# vC fails its health gate: the launcher takes it back and restores the database snapshot.
publish_release "$VERSION_C" "$TMP/overlay-vC.json"
check_expect_available "$VERSION_C"
origin_restarts_before=$(restart_count origin)
log "applying $VERSION_C (deliberately failing health gate) and writing a setting during its trial"
code=$(apply_update "$VERSION_C")
[ "$code" = 202 ] || die "apply $VERSION_C returned HTTP $code: $(cat "$CUR_DIR/apply.json" 2>/dev/null || true)"
wrote=0
deadline=$(( $(date +%s) + 90 ))
while [ "$(date +%s)" -lt "$deadline" ]; do
  v=$(control_version)
  if [ "$v" = "$VERSION_C" ] && [ "$wrote" = 0 ]; then
    code=$(put_language tr)
    [ "$code" = 200 ] || die "writing a setting during the vC trial returned HTTP $code: $(cat "$CUR_DIR/settings.json" 2>/dev/null || true)"
    wrote=1
    ok "wrote a setting through the vC trial panel"
  fi
  if [ "$wrote" = 1 ] && [ "$v" = "$VERSION_B" ]; then
    break
  fi
  sleep 0.1
done
[ "$wrote" = 1 ] || die "never saw vC control on trial"
wait_version control "$VERSION_B" 120
wait_version origin "$VERSION_B" 60
ok "launcher took back $VERSION_C and $VERSION_B is running again"
wait_until "site after vC take-back" 30 site_ok

lang=$(language)
[ "$lang" = en ] || die "database was not restored: public_pages_language is '$lang', want en"
ok "database restored: setting written during the vC trial is gone"
blocked_has "$VERSION_C" || die "$VERSION_C is not in blocked list: $(cat "$CUR_DIR/update-view.json" 2>/dev/null || true)"
ok "$VERSION_C is blocked"
rb_avail=$(update_field rollback.available)
rb_ver=$(update_field rollback.version)
[ "$rb_avail" = true ] && [ "$rb_ver" = "$VERSION_A" ] || die "rollback after vC take-back: available=$rb_avail version=$rb_ver"
job_state=$(update_field job.state)
job_error=$(update_field job.error)
[ "$job_state" = failed ] && [ "$job_error" = update.interrupted ] || die "update job after take-back: state=$job_state error=$job_error"
code=$(apply_update "$VERSION_C")
[ "$code" = 409 ] || die "apply of blocked $VERSION_C returned HTTP $code: $(cat "$CUR_DIR/apply.json" 2>/dev/null || true)"
[ "$(json_get "$CUR_DIR/apply.json" error.code)" = update.blocked ] || die "apply of blocked $VERSION_C: $(cat "$CUR_DIR/apply.json" 2>/dev/null || true)"
origin_restarts_after=$(restart_count origin)
[ "$origin_restarts_after" = "$origin_restarts_before" ] || die "origin container restarted during vC trial"
ok "origin stayed on $VERSION_B throughout the vC trial"

# admin rollback with the panel stopped: vB back to the embedded vA, database kept.
log "stopping control and origin and running zerostack admin rollback"
dc stop control origin >/dev/null
out=""
if ! out=$(dc run --rm --no-deps -T control admin rollback 2>&1); then
  printf '%s\n' "$out" >&2
  die "admin rollback command failed"
fi
printf '%s\n' "$out" | sed 's/^/   /'
case "$out" in
  *"rolled back from $VERSION_B"*) ;;
  *) die "unexpected admin rollback output: $out" ;;
esac
case "$out" in
  *"embedded binary"*) ;;
  *) die "admin rollback did not fall back to the embedded binary: $out" ;;
esac
dc up -d >/dev/null 2>&1 || die "compose up after admin rollback failed"
wait_healthy control 180
wait_healthy origin 180
wait_version control "$VERSION_A" 60
wait_version origin "$VERSION_A" 60
wait_until "site after admin rollback" 40 site_ok
blocked_has "$VERSION_B" || die "$VERSION_B is not blocked after admin rollback"
blocked_has "$VERSION_C" || die "$VERSION_C is not blocked after admin rollback"
rb_avail=$(update_field rollback.available)
[ "$rb_avail" = false ] || die "rollback still offered after rollback: $(cat "$CUR_DIR/update-view.json" 2>/dev/null || true)"
ok "admin rollback returned to $VERSION_A with the panel stopped; database data kept"

log "update rehearsal passed ($VERSION_A -> $VERSION_B under load, failed $VERSION_C taken back, restart, admin rollback)"
