#!/usr/bin/env bash
# Panel writing paths against a real Compose installation and the real image.
#
# The browser tests run control + origin from the host binary and several of them mock the
# server in the page. This rehearsal builds the local image (never pushed) with a throwaway
# update signing key and starts the standalone Compose stack from deploy/compose/standalone
# on a temporary project. It then calls the panel's writing endpoints through Caddy over HTTPS:
# ZIP upload, file upload/text/mkdir/rename/delete, Git source/deploy key/webhook, WebP, minify,
# analyze/optimize, load test, domain check and certificate retry, update settings/check, MinIO
# backup/restore, and audit retention/archive download. The image runs with its real read-only
# root, uid 65532 and Compose memory limits; no security setting is relaxed (no DEV mode, real
# CSRF/Origin checks, HTTPS via Caddy with its local CA).
#
# Only the project name, containers and volumes created by this run (plus its MinIO and test
# update server containers) are removed; no prune command is used and no other container or
# port is touched. Time is printed at the end.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
STAMP="$(date +%s)-$$"
PROJECT="zs-e2e-${STAMP}"
IMAGE=${ZEROSTACK_IMAGE:-zs-e2e:${STAMP}}
BUILD_IMAGE=1
if [ "${SKIP_BUILD:-0}" = 1 ]; then
  BUILD_IMAGE=0
fi
# See scripts/recovery-rehearsal.sh about this image.
MINIO_IMAGE=${ZEROSTACK_MINIO_IMAGE:-alpine/minio:RELEASE.2025-10-15T17-29-55Z@sha256:cf23643a6cf9ce159c57643ceb88279e431262282428c9e0bf3a7ef1a97e84b4}
UPDATE_IMAGE=${ZEROSTACK_UPDATE_IMAGE:-caddy:2.10}
PANEL_HOST=localhost
ADMIN_USER=admin
ADMIN_PASSWORD="e2e compose password 12345"
BUCKET=zerostack-writes
S3_PREFIX=zerostack
S3_ACCESS=writesaccesskey
S3_SECRET=writessecretkey123456
S3_REGION=auto
START_EPOCH=$(date +%s)

TMP=$(mktemp -d "${TMPDIR:-/tmp}/zerostack-e2e-compose.XXXXXX")
chmod 755 "$TMP"
COMPOSE_DIR="$TMP/compose"
CA_CERT="$TMP/ca.crt"
RELEASE_DIR="$TMP/update-release"
CONTEXT="$TMP/context"

HTTPS_PORT=""
HTTP_PORT=""
MINIO_PORT=""
UPDATE_PORT=""
MINIO_CONTAINER=""
UPDATE_CONTAINER=""
PROJECT_NET=""
CONTROL_VOLUME=""

log() { printf '== %s\n' "$*"; }
ok() { printf 'ok  %s\n' "$*"; }

die() {
  printf 'E2E COMPOSE FAIL: %s\n' "$*" >&2
  if [ -d "${COMPOSE_DIR:-}" ] && [ -f "${COMPOSE_DIR:-}/compose.yml" ]; then
    echo "--- compose ps" >&2
    dc ps >&2 2>/dev/null || true
    echo "--- compose logs" >&2
    dc logs --tail 100 control origin caddy >&2 2>/dev/null || true
  fi
  if [ -n "${UPDATE_CONTAINER:-}" ]; then
    echo "--- update fake logs" >&2
    docker logs --tail 20 "$UPDATE_CONTAINER" >&2 2>/dev/null || true
  fi
  if [ -n "${MINIO_CONTAINER:-}" ]; then
    echo "--- minio logs" >&2
    docker logs --tail 20 "$MINIO_CONTAINER" >&2 2>/dev/null || true
  fi
  exit 1
}

dc() {
  (cd "$COMPOSE_DIR" && docker compose -p "$PROJECT" "$@")
}

compose_port() { # compose_port <service> <container port>
  local mapping
  mapping=$(dc port "$1" "$2" 2>/dev/null | head -n 1 || true)
  [ -n "$mapping" ] || die "docker compose did not publish $1:$2"
  printf '%s\n' "${mapping##*:}"
}

published_port() { # published_port <container> <container port>
  local mapping
  mapping=$(docker port "$1" "$2" 2>/dev/null | head -n 1 || true)
  [ -n "$mapping" ] || die "docker did not publish $1:$2"
  printf '%s\n' "${mapping##*:}"
}

cleanup() {
  local code=$?
  trap - EXIT
  # Remove the extra test containers first so Compose can remove its network.
  if [ -n "${UPDATE_CONTAINER:-}" ]; then docker rm -f "$UPDATE_CONTAINER" >/dev/null 2>&1 || true; fi
  if [ -n "${MINIO_CONTAINER:-}" ]; then docker rm -f "$MINIO_CONTAINER" >/dev/null 2>&1 || true; fi
  if [ -d "${COMPOSE_DIR:-}" ] && [ -f "${COMPOSE_DIR:-}/compose.yml" ]; then
    dc down --volumes --remove-orphans >/dev/null 2>&1 || true
  fi
  local ids
  ids=$(docker ps -aq --filter "label=com.docker.compose.project=$PROJECT" 2>/dev/null || true)
  if [ -n "$ids" ]; then
    # shellcheck disable=SC2086
    docker rm -f $ids >/dev/null 2>&1 || true
  fi
  for v in control content releases caddy_data caddy_config; do
    docker volume rm "${PROJECT}_$v" >/dev/null 2>&1 || true
  done
  local minio_vol="${PROJECT}-minio-data"
  docker volume rm "$minio_vol" >/dev/null 2>&1 || true
  docker network rm "${PROJECT}_default" >/dev/null 2>&1 || true
  if [ "$BUILD_IMAGE" = 1 ] && [ -n "${IMAGE:-}" ]; then
    docker rmi -f "$IMAGE" >/dev/null 2>&1 || true
  fi
  if [ -n "${TMP:-}" ] && [ -d "${TMP:-}" ]; then rm -rf "$TMP"; fi
  exit "$code"
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP

require_tool() { command -v "$1" >/dev/null 2>&1 || die "required tool not found: $1"; }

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

health_ok() {
  curl -fsS --noproxy '*' --cacert "$CA_CERT" --max-time 3 \
    "https://$PANEL_HOST:$HTTPS_PORT/api/health" >/dev/null 2>&1
}

copy_caddy_ca() {
  local cid
  cid=$(dc ps -q caddy 2>/dev/null | head -n 1 || true)
  [ -n "$cid" ] || die "caddy container not found"
  wait_until "caddy local CA" 30 docker cp "$cid:/data/caddy/pki/authorities/local/root.crt" "$CA_CERT"
  chmod 644 "$CA_CERT"
}

extract_setup_code() {
  local code
  code=$(dc logs --no-log-prefix control 2>&1 | grep -oE 'setup_code[=": ]+[A-Za-z0-9_-]+' | head -n 1 | sed -E 's/^setup_code[=": ]+//' || true)
  [ -n "$code" ] || return 1
  printf '%s' "$code"
}

wait_setup_code() {
  SETUP_CODE=$(extract_setup_code) || return 1
  [ -n "$SETUP_CODE" ]
}

build_image() {
  mkdir -p "$CONTEXT"
  (cd "$ROOT" && git ls-files -z --cached --others --exclude-standard | tar --null -T - -cf -) | tar -xf - -C "$CONTEXT"
  chmod 755 "$CONTEXT"

  # A throwaway release key exists only in the temporary build context, so the update check
  # can be exercised against a locally signed release. It is never committed.
  (cd "$ROOT" && go build -o "$TMP/releasesign" ./tools/releasesign)
  "$TMP/releasesign" keygen -out "$TMP/release.key" >"$TMP/keygen.out"
  chmod 600 "$TMP/release.key"
  local line
  line=$(grep -E '^[0-9a-f]{16} ' "$TMP/keygen.out" | head -n 1)
  [ -n "$line" ] || die "releasesign keygen did not print a public key"
  {
    echo "# Throwaway test key for the e2e compose rehearsal only; never committed."
    echo "$line"
  } >"$CONTEXT/internal/update/keys.txt"
  chmod 644 "$CONTEXT/internal/update/keys.txt"

  log "building local image $IMAGE (never pushed) with a throwaway update key"
  if ! docker build -t "$IMAGE" \
    --build-arg VERSION=v0.1.0 --build-arg COMMIT=rehearsal --build-arg DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    "$CONTEXT" >"$TMP/build.log" 2>&1; then
    tail -80 "$TMP/build.log" >&2 || true
    die "local image build failed"
  fi

  local arch
  arch=$(docker image inspect -f '{{.Architecture}}' "$IMAGE")
  [ "$arch" = amd64 ] || [ "$arch" = arm64 ] || die "unexpected image architecture $arch"
  mkdir -p "$RELEASE_DIR/channel-stable"
  python3 - "$RELEASE_DIR/channel-stable/release.json" "$arch" <<'PY'
import json, sys, time
path, arch = sys.argv[1], sys.argv[2]
release = {
    "format": 1,
    "version": "v0.2.0",
    "min_updatable_from": "v0.1.0",
    "schema_version": 100,
    "published_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    "changelog_md": "## E2E release\n\n- update check over the Compose network",
    "assets": {
        f"linux/{arch}": {
            "url": f"https://example.com/zerostack_linux_{arch}",
            "sha256": "0" * 64,
            "size": 1234,
        }
    },
}
json.dump(release, open(path, "w"))
PY
  ZEROSTACK_RELEASE_KEY=$(cat "$TMP/release.key") "$TMP/releasesign" sign "$RELEASE_DIR/channel-stable/release.json"
  chmod 644 "$RELEASE_DIR/channel-stable/release.json" "$RELEASE_DIR/channel-stable/release.json.sig"
}

# --- main -------------------------------------------------------------------------------

for tool in docker openssl curl python3 git; do require_tool "$tool"; done
docker info >/dev/null 2>&1 || die "docker is not available"
docker compose version >/dev/null 2>&1 || die "docker compose is not available"
if [ "$BUILD_IMAGE" = 1 ]; then
  require_tool go
  build_image
fi
docker image inspect "$IMAGE" >/dev/null 2>&1 || die "local image $IMAGE not found"

log "preparing Compose stack $PROJECT"
mkdir -p "$COMPOSE_DIR"
cp "$ROOT/deploy/compose/standalone/compose.yml" "$COMPOSE_DIR/compose.yml"
cp "$ROOT/deploy/compose/standalone/Caddyfile" "$COMPOSE_DIR/Caddyfile"
chmod 644 "$COMPOSE_DIR/compose.yml" "$COMPOSE_DIR/Caddyfile"
cat >"$COMPOSE_DIR/compose.override.yml" <<'YAML'
services:
  control:
    extra_hosts:
      - "cert.example.com:203.0.113.10"
YAML
chmod 644 "$COMPOSE_DIR/compose.override.yml"
SECRET_KEY=$(openssl rand -base64 32 | tr -d '\r\n')
cat >"$COMPOSE_DIR/.env" <<ENVFILE
ZEROSTACK_PANEL_HOST=$PANEL_HOST
ZEROSTACK_PUBLIC_IPS=
ZEROSTACK_PREVIEW_HOST=off
ZEROSTACK_SECRET_KEY=$SECRET_KEY
ZEROSTACK_IMAGE=$IMAGE
ZEROSTACK_HTTP_PORT=0
ZEROSTACK_HTTPS_PORT=0
ZEROSTACK_CADDY_OPTION=local_certs
ZEROSTACK_UPDATE_MODE=in-app
ZEROSTACK_UPDATE_URL=http://updatefake:8080
ZEROSTACK_BACKUP_TIME=03:00
ZEROSTACK_LOG_FORMAT=text
ZEROSTACK_LOG_LEVEL=info
ENVFILE
chmod 600 "$COMPOSE_DIR/.env"

if ! dc up -d >"$TMP/up.log" 2>&1; then
  cat "$TMP/up.log" >&2
  die "docker compose up failed"
fi
HTTP_PORT=$(compose_port caddy 80)
HTTPS_PORT=$(compose_port caddy 443)
copy_caddy_ca
wait_until "panel HTTPS /api/health" 120 health_ok
ok "Compose stack is healthy behind Caddy over HTTPS"

PROJECT_NET=$(docker network ls --filter "label=com.docker.compose.project=$PROJECT" \
  --filter "label=com.docker.compose.network=default" --format '{{.Name}}' 2>/dev/null | head -n 1 || true)
[ -n "$PROJECT_NET" ] || PROJECT_NET="${PROJECT}_default"
CONTROL_VOLUME=$(docker volume ls --filter "label=com.docker.compose.project=$PROJECT" \
  --filter "label=com.docker.compose.volume=control" --format '{{.Name}}' 2>/dev/null | head -n 1 || true)
[ -n "$CONTROL_VOLUME" ] || CONTROL_VOLUME="${PROJECT}_control"

MINIO_CONTAINER="${PROJECT}-minio"
UPDATE_CONTAINER="${PROJECT}-update"
docker volume create "${PROJECT}-minio-data" >/dev/null
docker run -d --name "$MINIO_CONTAINER" --user root --network "$PROJECT_NET" --network-alias minio \
  -p "127.0.0.1::9000" \
  -e "MINIO_ROOT_USER=$S3_ACCESS" -e "MINIO_ROOT_PASSWORD=$S3_SECRET" -e "MINIO_SITE_REGION=$S3_REGION" \
  -v "${PROJECT}-minio-data:/data" "$MINIO_IMAGE" server /data --address :9000 --console-address :9001 >/dev/null
MINIO_PORT=$(published_port "$MINIO_CONTAINER" 9000)
minio_ready() {
  curl -fsS --max-time 2 "http://127.0.0.1:$MINIO_PORT/minio/health/live" >/dev/null 2>&1
}
update_fake_ok() {
  curl -fsS --max-time 2 "http://127.0.0.1:$UPDATE_PORT/channel-stable/release.json" >/dev/null 2>&1
}
docker run -d --name "$UPDATE_CONTAINER" --network "$PROJECT_NET" --network-alias updatefake \
  -p "127.0.0.1::8080" -v "$RELEASE_DIR:/srv:ro" \
  "$UPDATE_IMAGE" caddy file-server --root /srv --listen :8080 >/dev/null
UPDATE_PORT=$(published_port "$UPDATE_CONTAINER" 8080)
wait_until "MinIO health" 40 minio_ready
wait_until "update fake server" 30 update_fake_ok
ok "MinIO (S3) and the update release server are on the Compose network"

wait_until "setup code in control logs" 45 wait_setup_code

set +e
COMPOSE_DIR="$COMPOSE_DIR" PROJECT="$PROJECT" PANEL_HOST="$PANEL_HOST" HTTPS_PORT="$HTTPS_PORT" \
  CA_CERT="$CA_CERT" SETUP_CODE="$SETUP_CODE" ADMIN_USER="$ADMIN_USER" ADMIN_PASSWORD="$ADMIN_PASSWORD" \
  PROJECT_NET="$PROJECT_NET" CONTROL_VOLUME="$CONTROL_VOLUME" MINIO_IMAGE="$MINIO_IMAGE" \
  MINIO_PORT="$MINIO_PORT" S3_REGION="$S3_REGION" BUCKET="$BUCKET" S3_PREFIX="$S3_PREFIX" \
  S3_ACCESS="$S3_ACCESS" S3_SECRET="$S3_SECRET" TMP="$TMP" \
  python3 "$ROOT/scripts/e2e-compose.py"
code=$?
set -e
[ "$code" = 0 ] || die "panel writing paths failed"
log "e2e compose passed in $(( $(date +%s) - START_EPOCH )) seconds"
