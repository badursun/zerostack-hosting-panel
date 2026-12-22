#!/usr/bin/env bash
# Real systemd rehearsal on Linux, using a container named zs-systemd (systemd as PID 1).
#
# Follows deploy/systemd/README.md as written (user, directories, environment file, units,
# enable --now, admin rollback), then exercises the update flow with a throwaway signing key
# and a local HTTPS release server:
#   - vA -> vB from the panel API under constant site load: control restarts because of exit
#     75, origin switches to vB in place (same MainPID), zero failed requests;
#   - a vC that fails its health gate is taken back, the database snapshot is restored and
#     vC is blocked;
#   - the README's admin rollback command brings the installation back to vA.
#
# The throwaway key exists only in the temporary directory and is never written to the source
# tree. Only the zs-systemd container, the temporary systemd base image and the temporary
# directory are removed; no prune command is used and no other container, volume or port is
# touched.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=scripts/api-version.sh
. "$ROOT/scripts/api-version.sh"
CONTAINER=zs-systemd
VERSION_A=v0.1.0
VERSION_B=v0.2.0
VERSION_C=v0.3.0
SITE_HOST=rehearsal.example.com
SITE_MARKER=update-rehearsal-site-ok
ADMIN_USER=admin
ADMIN_PASSWORD="systemd rehearsal password 12345"

TMP=$(mktemp -d /tmp/zerostack-systemd-rehearsal.XXXXXX)
chmod 755 "$TMP"
SHARE="$TMP/share"
mkdir -p "$SHARE"
BASE_IMAGE="zs-systemd-base:$$"
RELEASE_PID=""
LOAD_PID=""
RELEASE_PORT=""
ARCH=""
CSRF=""
CODE=""
RESP=""

log() { printf '== %s\n' "$*"; }
ok() { printf 'ok  %s\n' "$*"; }

cexec() { docker exec "$CONTAINER" "$@"; }

die() {
  printf 'SYSTEMD REHEARSAL FAIL: %s\n' "$*" >&2
  if docker inspect "$CONTAINER" >/dev/null 2>&1; then
    echo "--- systemctl status" >&2
    cexec systemctl status zerostack-control.service zerostack-origin.service --no-pager >&2 2>/dev/null || true
    echo "--- journal (control)" >&2
    cexec journalctl -u zerostack-control.service -n 60 --no-pager >&2 2>/dev/null || true
    echo "--- journal (origin)" >&2
    cexec journalctl -u zerostack-origin.service -n 30 --no-pager >&2 2>/dev/null || true
  fi
  if [ -f "$TMP/release.log" ]; then
    echo "--- release server log" >&2
    tail -20 "$TMP/release.log" >&2 || true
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
  docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
  if [ -n "${BASE_IMAGE:-}" ]; then
    docker rmi -f "$BASE_IMAGE" >/dev/null 2>&1 || true
  fi
  if [ -d "${TMP:-}" ]; then rm -rf "$TMP"; fi
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP

require_tool() {
  command -v "$1" >/dev/null 2>&1 || die "required tool not found: $1"
}

wait_until() { # wait_until <description> <seconds> <command...>
  local desc=$1 limit=$2
  shift 2
  local deadline=$(( $(date +%s) + limit ))
  while [ "$(date +%s)" -lt "$deadline" ]; do
    if "$@" >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.3
  done
  die "timed out waiting for $desc"
}

json_get() { # json_get <json string> <dotted path>
  printf '%s' "$1" | python3 -c '
import json, sys
data = json.load(sys.stdin)
for part in sys.argv[1].split("."):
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
' "$2"
}

build_base_image() {
  mkdir -p "$TMP/base"
  cat >"$TMP/base/Dockerfile" <<'DOCKERFILE'
FROM ubuntu:24.04
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update -qq && apt-get install -y -qq systemd python3 curl openssl ca-certificates sudo >/dev/null && rm -rf /var/lib/apt/lists/*
STOPSIGNAL SIGRTMIN+3
CMD ["/lib/systemd/systemd"]
DOCKERFILE
  log "building temporary systemd base image $BASE_IMAGE"
  if ! docker build -q -t "$BASE_IMAGE" "$TMP/base" >"$TMP/base-build.log" 2>&1; then
    tail -60 "$TMP/base-build.log" >&2 || true
    die "systemd base image build failed"
  fi
  ARCH=$(docker image inspect -f '{{.Architecture}}' "$BASE_IMAGE")
  [ "$ARCH" = amd64 ] || [ "$ARCH" = arm64 ] || die "unexpected image architecture $ARCH"
}

generate_test_key() {
  (cd "$ROOT" && go build -o "$TMP/releasesign" ./tools/releasesign)
  "$TMP/releasesign" keygen -out "$TMP/release.key" >"$TMP/keygen.out"
  chmod 600 "$TMP/release.key"
  local line
  line=$(grep -E '^[0-9a-f]{16} ' "$TMP/keygen.out" | head -n 1)
  [ -n "$line" ] || die "releasesign keygen did not print a public key"
  {
    echo "# Throwaway test key for the systemd rehearsal only; never committed."
    echo "$line"
  } >"$TMP/keys.txt"
  chmod 644 "$TMP/keys.txt"
}

prepare_overlays() {
  mkdir -p "$TMP/vc"
  python3 - "$ROOT" "$TMP" <<'PY'
import json, pathlib, re, sys
root, tmp = pathlib.Path(sys.argv[1]), pathlib.Path(sys.argv[2])
json.dump({"Replace": {str(root / "internal/update/keys.txt"): str(tmp / "keys.txt")}}, open(tmp / "overlay-vA.json", "w"))
json.dump({"Replace": {str(root / "internal/update/keys.txt"): str(tmp / "keys.txt")}}, open(tmp / "overlay-vB.json", "w"))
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

generate_tls() {
  mkdir -p "$TMP/tls"
  (
    cd "$TMP/tls"
    openssl req -x509 -newkey rsa:2048 -nodes -keyout ca.key -out ca.crt -days 2 \
      -subj "/CN=ZeroStack Systemd Rehearsal CA" >/dev/null 2>&1
    openssl req -newkey rsa:2048 -nodes -keyout server.key -out server.csr \
      -subj "/CN=host.docker.internal" >/dev/null 2>&1
    printf 'subjectAltName=DNS:host.docker.internal\nbasicConstraints=CA:FALSE\nkeyUsage=digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\n' > ext.cnf
    openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
      -out server.crt -days 2 -sha256 -extfile ext.cnf >/dev/null 2>&1
  )
  cp "$TMP/tls/ca.crt" "$SHARE/ca.crt"
  chmod 644 "$SHARE/ca.crt"
}

start_release_server() {
  mkdir -p "$TMP/release"
  chmod 755 "$TMP/release"
  cat >"$TMP/releaseserver.py" <<'PY'
import functools, http.server, os, ssl, sys
port_file, directory, cert, key = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4]

class Handler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, fmt, *args):
        pass

httpd = http.server.ThreadingHTTPServer(("0.0.0.0", 0), functools.partial(Handler, directory=directory))
port = httpd.server_address[1]
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(cert, key)
httpd.socket = ctx.wrap_socket(httpd.socket, server_side=True)
with open(port_file + ".tmp", "w") as f:
    f.write(str(port))
os.replace(port_file + ".tmp", port_file)
httpd.serve_forever()
PY
  rm -f "$TMP/release.port"
  python3 "$TMP/releaseserver.py" "$TMP/release.port" "$TMP/release" "$TMP/tls/server.crt" "$TMP/tls/server.key" >"$TMP/release.log" 2>&1 &
  RELEASE_PID=$!
  wait_until "local HTTPS release server port" 15 test -s "$TMP/release.port"
  RELEASE_PORT=$(cat "$TMP/release.port")
  local deadline=$(( $(date +%s) + 15 ))
  while [ "$(date +%s)" -lt "$deadline" ]; do
    if curl -sk --noproxy '*' -o /dev/null --max-time 2 "https://127.0.0.1:$RELEASE_PORT/" 2>/dev/null; then
      return 0
    fi
    sleep 0.3
  done
  die "local HTTPS release server did not start"
}

publish_release() { # publish_release <version> <overlay>
  local version=$1 overlay=$2
  local stage="$TMP/stage-$version"
  mkdir -p "$stage" "$TMP/release/channel-stable"
  local bin="$stage/zerostack_$version"
  build_binary "$version" "$overlay" "$bin"
  python3 - "$version" "$bin" "$ARCH" "$RELEASE_PORT" "$ROOT" "$stage" <<'PY'
import hashlib, json, os, sys, time
version, binary, arch, port, root, stage = sys.argv[1:]
data = open(binary, "rb").read()
migrations = [f for f in os.listdir(os.path.join(root, "internal/db/migrations")) if f.endswith(".sql")]
release = {
    "format": 1,
    "version": version,
    "min_updatable_from": "v0.1.0",
    "schema_version": len(migrations),
    "published_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    "changelog_md": "Systemd rehearsal release " + version,
    "assets": {
        f"linux/{arch}": {
            "url": f"https://host.docker.internal:{port}/zerostack_{version}",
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
  cp "$stage/release.json.sig" "$TMP/release/channel-stable/release.json.sig.tmp"
  mv "$TMP/release/channel-stable/release.json.sig.tmp" "$TMP/release/channel-stable/release.json.sig"
  cp "$stage/release.json" "$TMP/release/channel-stable/release.json.tmp"
  mv "$TMP/release/channel-stable/release.json.tmp" "$TMP/release/channel-stable/release.json"
}

start_container() {
  log "starting container $CONTAINER (systemd as PID 1)"
  docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
  docker run -d --name "$CONTAINER" --hostname "$CONTAINER" \
    --privileged --cgroupns=host \
    --tmpfs /run --tmpfs /run/lock --tmpfs /tmp \
    -v /sys/fs/cgroup:/sys/fs/cgroup:rw \
    -v "$SHARE:/share:ro" -v "$ROOT:/src:ro" \
    --add-host "host.docker.internal:host-gateway" \
    "$BASE_IMAGE" >/dev/null
  local deadline=$(( $(date +%s) + 40 )) state=""
  while [ "$(date +%s)" -lt "$deadline" ]; do
    state=$(cexec systemctl is-system-running 2>/dev/null || true)
    case "$state" in
      running | degraded) return 0 ;;
    esac
    sleep 0.5
  done
  die "systemd did not become ready in $CONTAINER (state: $state)"
}

install_from_readme() {
  log "applying deploy/systemd/README.md install steps"
  # 1. System user and data directory
  cexec useradd --system --user-group --home-dir /var/lib/zerostack --shell /usr/sbin/nologin zerostack
  cexec install -d -o zerostack -g zerostack -m 0750 /var/lib/zerostack

  # 2. Binary and environment file
  docker exec -w /share "$CONTAINER" install -D -m 0755 zerostack /usr/local/bin/zerostack
  cexec install -d -o root -g zerostack -m 0750 /etc/zerostack
  cexec install -o root -g zerostack -m 0640 /dev/null /etc/zerostack/zerostack.env

  local secret
  secret=$(cexec /usr/local/bin/zerostack admin gen-key)
  [ "${#secret}" -ge 40 ] || die "could not generate the secret key"
  docker exec -i "$CONTAINER" sh -c 'cat > /etc/zerostack/zerostack.env' <<ENV
ZEROSTACK_DATA_DIR=/var/lib/zerostack
ZEROSTACK_PANEL_HOST=localhost
ZEROSTACK_DEV=true
ZEROSTACK_SECRET_KEY=$secret
ZEROSTACK_PROXY=none
ZEROSTACK_PREVIEW_HOST=off
ZEROSTACK_BUSINESS_TZ=UTC
ZEROSTACK_LOG_FORMAT=text
ZEROSTACK_UPDATE_MODE=in-app
ZEROSTACK_UPDATE_URL=https://host.docker.internal:$RELEASE_PORT
SSL_CERT_FILE=/share/ca.crt
ENV

  # 3. Units
  docker exec -w /src "$CONTAINER" install -m 0644 deploy/systemd/zerostack-control.service deploy/systemd/zerostack-origin.service /etc/systemd/system/
  cexec systemctl daemon-reload
  cexec systemctl enable --now zerostack-control.service zerostack-origin.service
  cexec systemctl status zerostack-control.service zerostack-origin.service --no-pager >/dev/null || die "systemctl status failed"
  ok "systemd units enabled and started from the README steps"
}

control_version() {
  cexec curl -s --max-time 2 http://localhost:8080/api/health 2>/dev/null | python3 -c '
import json, sys
try: print(json.load(sys.stdin).get("version", ""))
except Exception: print("")
' 2>/dev/null || true
}

origin_version() {
  cexec curl -s --max-time 2 http://127.0.0.1:8091/healthz 2>/dev/null | python3 -c '
import json, sys
try: print(json.load(sys.stdin).get("version", ""))
except Exception: print("")
' 2>/dev/null || true
}

wait_version() { # wait_version control|origin <expected> <seconds>
  local which=$1 want=$2 limit=$3
  local deadline=$(( $(date +%s) + limit )) seen=""
  while [ "$(date +%s)" -lt "$deadline" ]; do
    if [ "$which" = control ]; then seen=$(control_version); else seen=$(origin_version); fi
    if [ "$seen" = "$want" ]; then return 0; fi
    sleep 0.3
  done
  die "$which version is '$seen', want $want after ${limit}s"
}

main_pid() {
  cexec systemctl show -p MainPID --value "$1" | tr -d '[:space:]'
}

restart_count() {
  cexec systemctl show -p NRestarts --value "$1" | tr -d '[:space:]'
}

wait_setup_code() {
  local code
  code=$(cexec journalctl -u zerostack-control.service --no-pager -o cat 2>/dev/null | grep -oE 'setup_code[=": ]+[A-Za-z0-9_-]+' | head -n 1 | sed -E 's/^setup_code[=": ]+//' || true)
  [ -n "$code" ] || return 1
  SETUP_CODE=$code
}

request() { # request <method> <path> [curl args...]; sets RESP and CODE
  local method=$1 path=$2
  shift 2
  local out
  out=$(cexec curl -sS --max-time 30 -X "$method" -b /tmp/cookies -c /tmp/cookies \
    -H "Origin: http://localhost:8080" -H "X-CSRF-Token: $CSRF" -w $'\n%{http_code}' "$@" "http://localhost:8080$path") || return 1
  CODE=${out##*$'\n'}
  RESP=${out%$'\n'*}
}

site_ok() {
  local body
  body=$(cexec curl -s --max-time 3 -H "Host: $SITE_HOST" http://127.0.0.1:8081/ 2>/dev/null || true)
  case "$body" in
    *"$SITE_MARKER"*) return 0 ;;
    *) return 1 ;;
  esac
}

setup_admin() {
  log "creating the first administrator through the setup token and HTTP API"
  wait_until "setup code in control logs" 40 wait_setup_code
  local out
  out=$(cexec curl -sS --max-time 30 -c /tmp/cookies -H "Origin: http://localhost:8080" -H 'Content-Type: application/json' \
    -d "{\"token\":\"$SETUP_CODE\",\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASSWORD\"}" \
    -w $'\n%{http_code}' http://localhost:8080/api/setup) || true
  CODE=${out##*$'\n'}
  RESP=${out%$'\n'*}
  [ "$CODE" = 200 ] || die "setup returned HTTP $CODE: $RESP"
  CSRF=$(json_get "$RESP" csrf_token)
  [ -n "$CSRF" ] || die "setup response has no csrf_token"
  ok "administrator created through the setup token"
}

login_panel() {
  cexec rm -f /tmp/cookies
  local out
  out=$(cexec curl -sS --max-time 30 -c /tmp/cookies -H "Origin: http://localhost:8080" -H 'Content-Type: application/json' \
    -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASSWORD\"}" \
    -w $'\n%{http_code}' http://localhost:8080/api/session) || true
  CODE=${out##*$'\n'}
  RESP=${out%$'\n'*}
  [ "$CODE" = 200 ] || die "login returned HTTP $CODE: $RESP"
  CSRF=$(json_get "$RESP" csrf_token)
  [ -n "$CSRF" ] || die "login response has no csrf_token"
  ok "signed in again after the restored database ended the old session"
}

publish_site() {
  log "publishing a site through the panel API"
  python3 - "$SHARE/site.zip" "$SITE_MARKER" <<'PY'
import sys, zipfile
with zipfile.ZipFile(sys.argv[1], "w", zipfile.ZIP_DEFLATED) as z:
    z.writestr("index.html", "<!doctype html><html><head><title>Systemd Rehearsal</title></head><body><h1>" +
               sys.argv[2] + "</h1><p>" + "static content " * 200 + "</p></body></html>")
PY
  chmod 644 "$SHARE/site.zip"
  request POST /api/sites -F name=Rehearsal -F "domain=$SITE_HOST" -F expires_on=2030-01-01 -F "file=@/share/site.zip" || die "site request failed"
  [ "$CODE" = 201 ] || die "site creation returned HTTP $CODE: $RESP"
  wait_until "published site on origin" 40 site_ok
  ok "site published and served by origin"
}

install_load_tool() {
  cat >"$SHARE/load.py" <<'PY'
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
}

start_load() {
  cexec sh -c 'rm -f /tmp/load.stop /tmp/load.ready /tmp/load.result'
  docker exec "$CONTAINER" python3 /share/load.py 127.0.0.1 8081 "$SITE_HOST" "$SITE_MARKER" \
    /tmp/load.stop /tmp/load.ready /tmp/load.result >/dev/null 2>&1 &
  LOAD_PID=$!
  wait_until "load generator ready" 20 cexec test -f /tmp/load.ready
  sleep 0.5
}

stop_load() {
  cexec touch /tmp/load.stop
  wait "$LOAD_PID" >/dev/null 2>&1 || true
  LOAD_PID=""
  local result summary
  result=$(cexec cat /tmp/load.result 2>/dev/null || true)
  [ -n "$result" ] || die "load generator wrote no result"
  if ! summary=$(printf '%s' "$result" | python3 -c '
import json, sys
d = json.load(sys.stdin)
print("%d requests, %d failed" % (d["total"], d["failed"]), d.get("errors", [])[:5])
sys.exit(0 if d["failed"] == 0 and d["total"] >= 100 else 1)
'); then
    die "site load saw failures or too few requests: $summary"
  fi
  ok "site load: $summary"
}

check_update() {
  request POST /api/update/check -H 'Content-Type: application/json' -d '{}' || die "update check failed"
  [ "$CODE" = 200 ] || die "update check returned HTTP $CODE: $RESP"
  local avail have
  avail=$(json_get "$RESP" available)
  have=$(json_get "$RESP" release.version)
  [ "$avail" = true ] && [ "$have" = "$1" ] || die "update check: available=$avail version=$have, want $1 ($RESP)"
  ok "update check offers $1"
}

apply_update() {
  request POST /api/update/apply -H 'Content-Type: application/json' \
    -d "{\"version\":\"$1\",\"password\":\"$ADMIN_PASSWORD\"}" || die "update apply failed"
  [ "$CODE" = 202 ] || die "apply $1 returned HTTP $CODE: $RESP"
}

blocked_has() {
  request GET /api/update || return 1
  printf '%s' "$RESP" | python3 -c '
import json, sys
data = json.load(sys.stdin)
sys.exit(0 if sys.argv[1] in data.get("blocked", []) else 1)
' "$1"
}

setup_client_tool() {
  install_load_tool
}

# --- main -------------------------------------------------------------------------------

for tool in docker go openssl curl python3 git; do require_tool "$tool"; done
docker info >/dev/null 2>&1 || die "docker is not available"

build_base_image
generate_test_key
prepare_overlays
generate_tls
start_release_server
build_binary "$VERSION_A" "$TMP/overlay-vA.json" "$SHARE/zerostack"
chmod 644 "$SHARE/zerostack"
setup_client_tool
start_container
install_from_readme

wait_until "control active" 30 cexec systemctl is-active --quiet zerostack-control.service
wait_until "origin active" 30 cexec systemctl is-active --quiet zerostack-origin.service
wait_version control "$VERSION_A" 60
wait_version origin "$VERSION_A" 60
ok "control and origin run $VERSION_A under systemd"
control_pid_a=$(main_pid zerostack-control.service)
origin_pid_a=$(main_pid zerostack-origin.service)
[ "$control_pid_a" != 0 ] && [ "$origin_pid_a" != 0 ] || die "systemd MainPID is 0"

setup_admin
publish_site

# vA -> vB under constant load
log "publishing $VERSION_B and applying it from the panel API under load"
publish_release "$VERSION_B" "$TMP/overlay-vB.json"
check_update "$VERSION_B"
restarts_before=$(restart_count zerostack-control.service)
origin_restarts_before=$(restart_count zerostack-origin.service)
control_pid_before=$(main_pid zerostack-control.service)
origin_pid_before=$(main_pid zerostack-origin.service)
start_load
apply_update "$VERSION_B"
wait_version control "$VERSION_B" 120
ok "control is back as $VERSION_B"
wait_version origin "$VERSION_B" 60
ok "origin is serving $VERSION_B"
sleep 1
stop_load
control_pid_after=$(main_pid zerostack-control.service)
origin_pid_after=$(main_pid zerostack-origin.service)
restarts_after=$(restart_count zerostack-control.service)
origin_restarts_after=$(restart_count zerostack-origin.service)
[ "$control_pid_after" != "$control_pid_before" ] || die "control MainPID did not change after exit 75"
[ "$restarts_after" -gt "$restarts_before" ] || die "systemd did not restart control (NRestarts $restarts_before -> $restarts_after)"
[ "$origin_pid_after" = "$origin_pid_before" ] || die "origin MainPID changed ($origin_pid_before -> $origin_pid_after); expected in-place exec"
[ "$origin_restarts_after" = "$origin_restarts_before" ] || die "origin unit restarted during hand-over"
ok "control restarted by systemd (PID $control_pid_before -> $control_pid_after); origin switched in place (PID $origin_pid_after)"
wait_until "site on origin after update" 30 site_ok

# vC fails its health gate -> launcher takes it back and restores the database snapshot.
log "publishing $VERSION_C (failing health gate) and applying it"
publish_release "$VERSION_C" "$TMP/overlay-vC.json"
check_update "$VERSION_C"
origin_pid_before_vc=$(main_pid zerostack-origin.service)
apply_update "$VERSION_C"
wrote=0
deadline=$(( $(date +%s) + 120 ))
while [ "$(date +%s)" -lt "$deadline" ]; do
  v=$(control_version)
  if [ "$v" = "$VERSION_C" ] && [ "$wrote" = 0 ]; then
    request GET /api/settings || die "trial settings read failed"
    [ "$CODE" = 200 ] || die "reading a setting during the vC trial returned HTTP $CODE: $RESP"
    trial_body=$(api_with_version '{"public_pages_language":"tr"}' "$(api_version "$RESP" version)")
    request PUT /api/settings -H 'Content-Type: application/json' -d "$trial_body" || die "trial settings write failed"
    [ "$CODE" = 200 ] || die "writing a setting during the vC trial returned HTTP $CODE: $RESP"
    wrote=1
    ok "wrote a setting through the vC trial panel"
  fi
  if [ "$wrote" = 1 ] && [ "$v" = "$VERSION_B" ]; then break; fi
  sleep 0.2
done
[ "$wrote" = 1 ] || die "never saw vC control on trial"
wait_version control "$VERSION_B" 120
wait_version origin "$VERSION_B" 60
ok "launcher took back $VERSION_C and $VERSION_B is running again"
wait_until "site after vC take-back" 30 site_ok
old_session=$(cexec curl -s -o /dev/null -w '%{http_code}' -b /tmp/cookies http://localhost:8080/api/update || true)
[ "$old_session" = 401 ] || die "session from before the restore is still accepted (HTTP $old_session)"
ok "old session rejected after the database restore"
login_panel
origin_pid_after_vc=$(main_pid zerostack-origin.service)
[ "$origin_pid_after_vc" = "$origin_pid_before_vc" ] || die "origin restarted during the vC trial"
request GET /api/settings || die "settings read failed"
[ "$CODE" = 200 ] || die "settings read returned HTTP $CODE"
[ "$(json_get "$RESP" public_pages_language)" = en ] || die "database was not restored: language is $(json_get "$RESP" public_pages_language)"
ok "database restored: setting written during the vC trial is gone"
blocked_has "$VERSION_C" || die "$VERSION_C is not blocked"
ok "$VERSION_C is blocked"
request GET /api/update || die "update view failed"
[ "$(json_get "$RESP" rollback.available)" = true ] && [ "$(json_get "$RESP" rollback.version)" = "$VERSION_A" ] || die "rollback view after vC: $RESP"
[ "$(json_get "$RESP" job.state)" = failed ] && [ "$(json_get "$RESP" job.error)" = update.interrupted ] || die "update job after vC: $(json_get "$RESP" job.state)/$(json_get "$RESP" job.error)"
request POST /api/update/apply -H 'Content-Type: application/json' \
  -d "{\"version\":\"$VERSION_C\",\"password\":\"$ADMIN_PASSWORD\"}" || true
[ "$CODE" = 409 ] && [ "$(json_get "$RESP" error.code)" = update.blocked ] || die "apply of blocked $VERSION_C: $CODE $RESP"
ok "origin stayed on $VERSION_B; $VERSION_C refused"

# Manual rollback from the README, with the services stopped. The channel offers the healthy
# vB again so the panel offers it after the rollback to vA (the running panel is still vB).
publish_release "$VERSION_B" "$TMP/overlay-vB.json"
request POST /api/update/check -H 'Content-Type: application/json' -d '{}' || die "update check before rollback failed"
[ "$CODE" = 200 ] || die "update check before rollback returned HTTP $CODE: $RESP"
[ "$(json_get "$RESP" release.version)" = "$VERSION_B" ] || die "update check before rollback fetched $(json_get "$RESP" release.version), want $VERSION_B"
log "stopping services and running the README admin rollback command"
cexec systemctl stop zerostack-control.service zerostack-origin.service
out=""
if ! out=$(docker exec "$CONTAINER" sudo -u zerostack /usr/local/bin/zerostack admin rollback --config /etc/zerostack/zerostack.env 2>&1); then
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
cexec systemctl start zerostack-control.service zerostack-origin.service
wait_until "control active" 30 cexec systemctl is-active --quiet zerostack-control.service
wait_until "origin active" 30 cexec systemctl is-active --quiet zerostack-origin.service
wait_version control "$VERSION_A" 60
wait_version origin "$VERSION_A" 60
wait_until "site after admin rollback" 40 site_ok
if blocked_has "$VERSION_B"; then
  die "$VERSION_B is blocked after the administrator rolled it back"
fi
blocked_has "$VERSION_C" || die "$VERSION_C is not blocked after admin rollback"
request GET /api/update || die "update view after rollback failed"
[ "$(json_get "$RESP" rollback.available)" = false ] || die "rollback still offered after admin rollback"
[ "$(json_get "$RESP" available)" = true ] && [ "$(json_get "$RESP" release.version)" = "$VERSION_B" ] || die "rolled-back release is not offered again: $RESP"
ok "admin rollback returned to $VERSION_A with the services stopped; $VERSION_B is offered again"

log "systemd rehearsal passed ($VERSION_A -> $VERSION_B under load, failed $VERSION_C taken back, admin rollback)"
