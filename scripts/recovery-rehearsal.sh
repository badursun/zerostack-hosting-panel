#!/usr/bin/env bash
# Server-loss recovery rehearsal.
#
# Builds a local image (never pushed), installs the standalone Compose stack with deploy/install.sh,
# stores backups in a real MinIO container (S3 protocol), fills it with the data a real installation
# carries (non-UTF-8 Turkish page, redirects, second domain, WebP and minify, maintenance page with
# logo, forms settings with a Turnstile key, owner and subscription dates), takes a backup and then
# deletes the whole installation. On a fresh empty installation it follows deploy/OPERATIONS.md
# "After losing the server" literally: restore --list, restore --snapshot latest, up -d.
#
# It checks every site file byte for byte against the origin, the response headers (ETag,
# Content-Type), settings, logo, redirects, maintenance page, decryptable secrets, and that form
# messages are absent from the backup and the panel opens with an empty forms.db. It also tries a
# wrong ZEROSTACK_SECRET_KEY on the fresh installation: a clear error, untouched data, then the
# right key succeeds on the same fresh installation.
#
# Only the project name created by this run, its volumes, and the MinIO container/volume/network
# created by this run are removed; no prune command is used and no other container or port is touched.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=scripts/api-version.sh
. "$ROOT/scripts/api-version.sh"
STAMP="$(date +%s)-$$"
PROJECT="zs-recovery-${STAMP}"
export COMPOSE_PROJECT_NAME="$PROJECT"
IMAGE=${ZEROSTACK_IMAGE:-zs-recovery:${STAMP}}
BUILD_IMAGE=1
if [ "${SKIP_BUILD:-0}" = 1 ]; then
  BUILD_IMAGE=0
fi
# MinIO no longer publishes images. This one is made by others from the same release; its digest keeps it the one
# that was tried.
MINIO_IMAGE=${ZEROSTACK_MINIO_IMAGE:-alpine/minio:RELEASE.2025-10-15T17-29-55Z@sha256:cf23643a6cf9ce159c57643ceb88279e431262282428c9e0bf3a7ef1a97e84b4}
MINIO_CONTAINER="${PROJECT}-minio"
MINIO_VOLUME="${PROJECT}-minio-data"
MINIO_NETWORK="${PROJECT}-minio-net"
BUCKET=zerostack-recovery
S3_PREFIX=zerostack-test
S3_ACCESS=recoveryaccesskey
S3_SECRET=recoverysecretkey123456
S3_REGION=auto
PANEL_HOST=panel.example.com
SITE_A=kafe.example.com
SITE_A2=kafe2.example.com
SITE_B=bakim.example.com
SITE_MARKER=kafe-recovery-marker
ADMIN_USER=admin
ADMIN_PASSWORD="recovery rehearsal password 12345"
TURNSTILE_SITE_KEY=0x4AAAAAAATestSiteKey
TURNSTILE_SECRET=0x4AAAAAAATestSecret
MAIL_PASSWORD=mail-password-secret

TMP=$(mktemp -d "${TMPDIR:-/tmp}/zerostack-recovery-rehearsal.XXXXXX")
chmod 755 "$TMP"
OLD_DIR="$TMP/old"
NEW_DIR="$TMP/new"
FIXTURES="$TMP/fixtures"
COOKIES="$TMP/cookies"
CA_CERT="$TMP/ca.crt"
OLD_INSTALL_LOG="$TMP/install-old.log"
START_EPOCH=$(date +%s)

CUR_DIR=""
HTTPS_PORT=""
MINIO_PORT=""
CSRF=""
OLD_SECRET=""
SITE_A_ID=""
SITE_B_ID=""
SNAPSHOT_ID=""

log() { printf '== %s\n' "$*"; }
ok() { printf 'ok  %s\n' "$*"; }

die() {
  printf 'RECOVERY REHEARSAL FAIL: %s\n' "$*" >&2
  if [ -n "${CUR_DIR:-}" ] && [ -f "${CUR_DIR:-}/compose.yml" ] && [ -f "${CUR_DIR:-}/.env" ]; then
    echo "--- compose ps ($CUR_DIR)" >&2
    dc ps >&2 2>/dev/null || true
    echo "--- compose logs" >&2
    dc logs --tail 80 control origin caddy >&2 2>/dev/null || true
  fi
  if [ -n "${MINIO_CONTAINER:-}" ]; then
    echo "--- minio logs" >&2
    docker logs --tail 30 "$MINIO_CONTAINER" >&2 2>/dev/null || true
  fi
  exit 1
}

dc() {
  docker compose -p "$PROJECT" -f "$CUR_DIR/compose.yml" \
    --project-directory "$CUR_DIR" --env-file "$CUR_DIR/.env" "$@"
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
  # MinIO may still be attached to the fresh project's network; remove it first so the
  # project network can be removed too.
  docker rm -f "$MINIO_CONTAINER" >/dev/null 2>&1 || true
  if [ -n "${CUR_DIR:-}" ] && [ -f "${CUR_DIR:-}/compose.yml" ] && [ -f "${CUR_DIR:-}/.env" ]; then
    dc down --volumes --remove-orphans >/dev/null 2>&1 || true
  fi
  # Anything left of this exact project (containers, volumes, default network), by own name.
  local ids
  ids=$(docker ps -aq --filter "label=com.docker.compose.project=$PROJECT" 2>/dev/null || true)
  if [ -n "$ids" ]; then
    # shellcheck disable=SC2086
    docker rm -f $ids >/dev/null 2>&1 || true
  fi
  for v in control content releases caddy_data caddy_config; do
    docker volume rm "${PROJECT}_$v" >/dev/null 2>&1 || true
  done
  docker network rm "${PROJECT}_default" >/dev/null 2>&1 || true
  docker volume rm "$MINIO_VOLUME" >/dev/null 2>&1 || true
  docker network rm "$MINIO_NETWORK" >/dev/null 2>&1 || true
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

header_value() { # header_value <headerfile> <name>
  grep -i "^$2:" "$1" 2>/dev/null | head -n 1 | sed 's/^[^:]*: *//' | tr -d '\r' || true
}

panel() {
  curl -sS --noproxy '*' --cacert "$CA_CERT" \
    --connect-to "$PANEL_HOST:443:127.0.0.1:$HTTPS_PORT" \
    -b "$COOKIES" -c "$COOKIES" -H "Origin: https://$PANEL_HOST" "$@"
}

api_call() { # api_call <method> <path> <data|""> <outfile> -> prints HTTP code
  local method=$1 path=$2 data=${3-} out=$4
  local args=(-sS --noproxy '*' --cacert "$CA_CERT"
    --connect-to "$PANEL_HOST:443:127.0.0.1:$HTTPS_PORT"
    -b "$COOKIES" -c "$COOKIES" -H "Origin: https://$PANEL_HOST"
    -X "$method" -o "$out" -w '%{http_code}')
  if [ -n "${CSRF:-}" ]; then args+=(-H "X-CSRF-Token: $CSRF"); fi
  if [ -n "$data" ]; then args+=(-H 'Content-Type: application/json' -d "$data"); fi
  curl "${args[@]}" "https://$PANEL_HOST$path" || true
}

api_ok() { # api_ok <label> <method> <path> <data|""> <outfile> <want code>
  local label=$1 method=$2 path=$3 data=$4 out=$5 want=$6 code
  local dir
  dir=$(dirname "$out")
  mkdir -p "$dir"
  code=$(api_call "$method" "$path" "$data" "$out")
  [ "$code" = "$want" ] || die "$label: HTTP $code (want $want): $(cat "$out" 2>/dev/null || true)"
}

versioned_body() { # versioned_body <get path> <version key> <json body> [field=version] -> prints body
  local get=$1 key=$2 body=$3 field=${4:-version} code version
  local file="$TMP/version-get.json"
  mkdir -p "$TMP"
  code=$(api_call GET "$get" "" "$file")
  [ "$code" = 200 ] || die "read $get before write: HTTP $code: $(cat "$file" 2>/dev/null || true)"
  version=$(api_version "$(cat "$file")" "$key")
  api_with_version "$body" "$version" "$field"
}

api_ok_versioned() { # api_ok_versioned <label> <method> <path> <get path> <version key> <field> <body> <outfile> <want code>
  local label=$1 method=$2 path=$3 get=$4 key=$5 field=$6 body=$7 out=$8 want=$9
  body=$(versioned_body "$get" "$key" "$body" "$field")
  api_ok "$label" "$method" "$path" "$body" "$out" "$want"
}

site_http() { # site_http <host> <path> <headerfile> <bodyfile> [curl args...] -> prints HTTP code
  local host=$1 path=$2 hdr=$3 body=$4
  shift 4
  mkdir -p "$(dirname "$body")"
  curl -sS --noproxy '*' --cacert "$CA_CERT" \
    --connect-to "$host:443:127.0.0.1:$HTTPS_PORT" \
    -D "$hdr" -o "$body" -w '%{http_code}' "$@" "https://$host$path" || true
}

panel_healthy() {
  local code
  code=$(curl -s --noproxy '*' --cacert "$CA_CERT" \
    --connect-to "$PANEL_HOST:443:127.0.0.1:$HTTPS_PORT" \
    -o /dev/null -w '%{http_code}' --max-time 5 "https://$PANEL_HOST/api/health" 2>/dev/null || true)
  [ "$code" = 200 ]
}

wait_healthy() { # wait_healthy <service> <seconds>
  local svc=$1 limit=$2
  local deadline=$(( $(date +%s) + limit )) st=starting cid
  while [ "$(date +%s)" -lt "$deadline" ]; do
    cid=$(dc ps -q "$svc" 2>/dev/null | head -n 1 || true)
    st=missing
    if [ -n "$cid" ]; then
      st=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$cid" 2>/dev/null || true)
      [ -n "$st" ] || st=missing
    fi
    if [ "$st" = healthy ]; then
      return 0
    fi
    sleep 1
  done
  die "$svc healthcheck not healthy after ${limit}s (last: $st)"
}

copy_caddy_ca() { # copy_caddy_ca <output file>
  local out=$1 cid
  cid=$(dc ps -q caddy 2>/dev/null | head -n 1 || true)
  [ -n "$cid" ] || die "caddy container not found"
  wait_until "caddy local CA" 30 docker cp "$cid:/data/caddy/pki/authorities/local/root.crt" "$out"
  chmod 644 "$out"
}

site_serves() { # site_serves <host> <path> <marker>
  local code
  code=$(site_http "$1" "$2" "$TMP/site-check.hdr" "$TMP/site-check.body")
  [ "$code" = 200 ] && grep -q -- "$3" "$TMP/site-check.body"
}

origin_file_is() { # origin_file_is <host> <path> <status> <content-type>
  local code ct
  code=$(site_http "$1" "$2" "$TMP/site-check.hdr" "$TMP/site-check.body")
  ct=$(header_value "$TMP/site-check.hdr" "Content-Type")
  [ "$code" = "$3" ] && [ "$ct" = "$4" ]
}

forms_token_ok() {
  local code
  code=$(site_http "$SITE_A" "/_zerostack/form/token" "$TMP/token.hdr" "$TMP/token.body")
  [ "$code" = 200 ] || return 1
  python3 - "$TMP/token.body" <<'PY'
import json, sys
data = json.load(open(sys.argv[1]))
token = data.get("token")
if not isinstance(token, str) or not token:
    raise SystemExit(1)
PY
}

make_fixtures() {
  mkdir -p "$FIXTURES"
  python3 - "$FIXTURES" "$SITE_MARKER" <<'PY'
import base64
import os, struct, sys, zipfile, zlib
out, marker = sys.argv[1], sys.argv[2]

def chunk(kind, data):
    return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data) & 0xffffffff)

HERO_JPEG_B64 = """
/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAMCAgMCAgMDAwMEAwMEBQgFBQQEBQoHBwYIDAoMDAsKCwsNDhIQDQ4RDgsLEBYQERMUFRUVDA8X
GBYUGBIUFRT/2wBDAQMEBAUEBQkFBQkUDQsNFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBT/wAAR
CADwAUADASIAAhEBAxEB/8QAHwAAAQUBAQEBAQEAAAAAAAAAAAECAwQFBgcICQoL/8QAtRAAAgEDAwIEAwUFBAQAAAF9AQIDAAQRBRIhMUEG
E1FhByJxFDKBkaEII0KxwRVS0fAkM2JyggkKFhcYGRolJicoKSo0NTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqDhIWG
h4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXGx8jJytLT1NXW19jZ2uHi4+Tl5ufo6erx8vP09fb3+Pn6/8QAHwEAAwEBAQEB
AQEBAQAAAAAAAAECAwQFBgcICQoL/8QAtREAAgECBAQDBAcFBAQAAQJ3AAECAxEEBSExBhJBUQdhcRMiMoEIFEKRobHBCSMzUvAVYnLRChYk
NOEl8RcYGRomJygpKjU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6goOEhYaHiImKkpOUlZaXmJmaoqOkpaanqKmqsrO0
tba3uLm6wsPExcbHyMnK0tPU1dbX2Nna4uPk5ebn6Onq8vP09fb3+Pn6/9oADAMBAAIRAxEAPwD6Ogjq5HHVOBxxV2Nx61/nmrnymCwmxKIw
Kd5ftSK4p3mCuync/QMDhNhpjFHlil8wUbxXp07n22GwmgqxipUjFRhxmpUcV6MLnp/VNCZIxVmOMVXjcVZRxXXG55WJwmhMsYxT/LpquKfv
GPWuync+KxuE3InjFU54xzV13GKqTOOa9ehc+AxuEMu6jHNYt5GOa2rpxzWPeSDmvqcLfQ+JxWEMG8j61iXcfWty8cc1iXbjmvscJfQ+Yr4Q
x7iMHNUJIxWhcSA5qhK4r6zD3seHVwhD5dSxx1HvGetSRuK9mF7HjVcIXYI8Vq2sfSsyBxmtS1kHFau558sIa1rH0rYtYxxWRauOK2LV+lYS
uaU8JqadvGOK0IYxVC3ccVoROKjU+jwmE1RajjxUyxioo3HFTK4reFz7/AYTYkWMVIqCo1cVKjiu6Fz9IwGE2Jkjq1FHVaNxVqJxXXG59xhs
JoXYI+laNvHWfA445rRgcetXqep9U0NCCOr0UdUoHHFXonHFNXPPrYTQnWOhoxSq4xQzjFddO9z5jE4Q+bILsYHNXY7setcfBqXvVyPUx61/
nYsMx4KC0OqF4PWnfbB61zI1IetO/tL3rrp4Zn6BgYLQ6P7WPWk+1j1rnP7S96P7S969SnhmfbYeCsdKt4PWpUux61y41IetSpqXvXoQwzPU
5FY6uO8HrViO8HrXJx6l71ZTUh611xwzPJxMFY6pbwetP+1gd65ldS96f/aXvXZTwzPisbBam+94PWqk92MHmsd9SHrVSfUh617FDDM/P8bB
amhdXY55rGu7wc81VudS681jXmpjnmvqMLhmfFYqCJ7y7HPNYl3eDnmq95qXXmsO71Ic819lhMO9D5ivBF24uxzzVCS8HrWVcan71Qk1Ietf
WYfDs8OrBG99rGetSx3g9a5f+0vepY9SGete1DDM8arBHYwXg9a1LW7HHNcPBqXvWrbal05rR4Znnygju7W8HHNa9tdj1rhLXUunNbFrqY45
rCWGZpTgrncW92OOavxXg9a4y31Icc1oQ6l71H1Zn0eEgro65LwetTreD1rlY9T96mXUvet4YZn3+XwWh1C3g9akW8HrXMLqQ9akXUveu2GG
Z+kYCC0OqS796txXg9a5FNS96tRal711xwzPuMNBWOygvB61owXg45rioNS960YNT960+rM9TkVjtILscc1fiuxgc1xsGpjjmr0WpdOaawzP
PrQR1i3gx1oa8GOtc2up+9DamPWuunhmfMYmCPk6DVsd6ux6tx96uAg1X3q7HqvvX8FrB+R4+Cg9DuF1b3p39rf7VcWuq+9L/anvXXTwfkfo
GBg9Dsv7W96P7V9643+1Pek/tXPevUp4M+2w0HY7Uat/tVImre9cQNV96lTVfevQhgz0+R2O6TVv9qrCat/tVwqar71Yj1X/AGq644PyPKxM
HY7ldW96f/auO9cUuq+9P/tU+tdkMGfE42D1OvfVv9qqc+q8fermH1X/AGqqTarx96vYoYPyPgcbBm/dat1+asa81brzWNdar15rGvNU6819
RhcH5HxOKgzWvdW681iXercn5qyLzVevNYd3qvXmvssJg9tD5ivBm5catyeaoSatz96ucuNU681ny6r719Zh8H5HhVoM646tz1qSPVeetcR/
avPWpY9V969mGD8jx6sGegQar/tVqW2q9Oa85t9V/wBqtS11TpzWrwfkefKDPSrXVenNa9rq3+1Xm1pqvTmte21Xp81YSwfkaU4O56Pb6t/t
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
2NXY7Y+laUGn8Dirkene1f5jKurn45gsW9DHW2PpTvs3tW4unn0p39nnHSuynXR+gYHFvQwPsx9KPs3tW8dPPpR/Z/tXp066PtsNi3bcwxan
0qRLU+lbQ0/2qVNPOelejCuj0/rbtuZEdsfSrMdsfStWPTj6VZj08+ldca6PKxOLdjIW2PpTvspx0rcXT+OlO/s8+ldlOuj4nG4t6nPPbe1U
57Y88V1T6efSqc2nnHSvYoV0fAY3FvU466tTzxWNd2vXiu3utP68Vj3mnHnivqMLXR8VisWzhLy268ViXdt14rurzTzzxWHd6ccnivssJXWh
8xXxb7nFXNsfSqEtsc9K624085PFUJNP5PFfWYeujwq2Lfc5z7Nz0qSO2OelbX9nnPSpY9P56V7MK6PHq4t9zOgtfatS1tjxxVq30/pxWra6
eeOK0ddHnyxbILW2PHFa9ranjip7XT+nFbFtp59KxlXRpTxbvuVbe1NaENqfSr1vp544rQh08+lR7dH0WExbutTLjtvap1tj6VsR6efSpl08
+lbRro/QMvxb01MVbU+lSrbe1bK6f7VKun89K7oV0fpGAxb01MiO29qtRWp9K1E04+lWotPPpXXGuj7jDYt2M+C1PHFaMFr7Vdg0/wBq0YNP
9q09uj1PrbtuUoLY8cVeitT6VoQaeeOKvRaecdKFXR59fFuxkrbe1DWx9K3l08+lDaecdK66ddHzGJxbPKoNK4HFXY9K/wBmung0npxV2PSf
9mv8qFjPM+BwUtjkRpP+zS/2Vx0rsxpHtS/2R/s1108b5n6BgZbHF/2V7fpSf2T/ALNdr/ZH+z+lJ/ZH+zXqU8b5n22GlocaNK9qlTSvauvX
Sf8AZqVNJ/2a9GGM8z1ObQ5OPSvarCaV/s11keke1WE0j/ZrrjjfM8nEy0OSXSv9mn/2UT2rsV0j/Zp/9kcfdrshjfM+Jxstzh30r/ZqpPpX
X5a9AfSf9mqc+kcfdr2KGM8z4HGy3POLnSuD8tY13pXB4r0260jr8tY15pPX5a+owuM8z4nFSPL7zSuvy1iXek9flr0+80jr8tYl3pHX5a+x
wmM8z5ivJnmlzpXtVCXSv9mvQ7jSevy1Qk0jn7tfWYfGeZ4dWRwv9lc/dqWPSj6V1/8AZHP3alj0jnpXtQxnmePVkczb6T7VqWulcjiugg0n
/ZrUttI6fLWjxnmedKRhWuldPlrYtdK6cVu2uk9PlrXttJ6cVjLG+ZpTlqYFvpXA+Wr8Ole1dLb6R/s1fh0j/ZrP675n0eElqjlk0nPap10r
H8NdbHpPtU66T/s1vHG+Z9/gJbHHrpX+zUiaT/s12C6T/s1IukdOK7oYzzP0jAS2OSj0n/Zq1DpXT5a6qPSP9mrcWk9PlrrjjPM+4w0tDmYN
KPHy1oQaUf7tdJBpHT5a0YNJ/wBmr+u+Z6nNoc3BpXT5avxaTn+Gulg0jp8tX4tIwPu01jPM8+tI5NdK/wBmhtK/2a7RdJ46UNpH+zXXTxvm
fMYmR5fBpg44q7HpftW1BZDjirkdkPSv8oliWfG4KutDnxpfHSl/sz/ZrpRZe1O+xD0rsp4ln6Dga60OY/swf3aP7L9q6b7F7UfYh6V6dPEs
+1w1dWOaGmD0qVNM9q6JbIZ6VKlkPSvRhiWep7dWMCPTB6VYj0z2rejsh6VZjsh6V1xxLPJxNdWOfXTMdqf/AGYP7tdIlkPSnmyHpXZDEs+K
xtdanKPpntVSfTBzxXZPZD0qpNZcHivYoYlnwGNrrU4W60vrxWNd6Z1+Wu/urEc8Vj3lkOeK+owuJZ8Tiq6PPLzSxzxWJd6Z14r0G8shzxWJ
d2Q54r7LCYlnzNeujgrjTPaqEul89K7W4shzxVCWyHPFfWYfEs8KtXRyf9l89Klj0v2rovsQz0qWOyHpXswxLPHq10Y0Gl9OK1LbS+nFacFk
PStS1sunFaPEs8+VdFC10sccVr2umdOKv2tkOOK2LWyHHFYyxLLp11czbfTBxxV+HTB6Vr29kOOK0IbIelZ/WWfR4SurmGml+1TLpeO1dClk
PSplsh6VvDEs+/wFdaHOrpftUi6X7V0S2Q9KlWyHHFd0MSz9JwFdaHPx6Z7Vbi0selbiWQz0q1FZD0rrjiWfb4aurGPBpnT5a0INL9q14LIe
laEFkOOK0+ss9X26sZMGmdOKvRaXntWzBZD0q9FZDjimsSzzq1dGCul+1DaYB2rplsh6UNZe1dVPEs+ZxNdHikEIx0q5HCKhgq7GK/y/Umfl
OCx22oLDS+SPSpRTq7KbZ+gYHH7akHkik8kVPmivTpyZ9thsfpuRCEelSpCKctSIa9GEmep9e03HJCKsRwimx1ZSuuMmeTicdpuCwin+TUiY
p1dlOTPisbjt9Sq8I9KqTQitJ6pz4wa9ihJn5/jcdvqY11DwaxryEc1v3WOaxrw9a+owsmfFYrHeZzt5COaxLuEZPFdDed6xLuvscJJ6HzFf
H+ZhXMIyaoSw8nitW4qhL1NfW4eTseHVx3mU/JqWOEelO71JHXswbseNVx3mWLeEccVqWsI4qjBWrbdq0cmefLHeZo2sI44rXtYRxxWda9q1
7XHFYNs0p4/XcvW8I4rQhhGOlVrftWhFgVHMz6LCY7VakkcI9KnWEHtSR1OtbwbP0DL8dtqNWEVKsI9KUVKuK7oSZ+kYDHbahHCPSrUUI9KY
mKtRV1xkz7jDY7TcsQQjitG3hHpVSDtWjb1fMz1Pr2m5aghFXooRioIOlXou1NSZ59fHeY5YR6UNCMVMtDYrrpydz5jE47zPnmCTirkclZME
vTmrsctf5tqJ+VYKrLQ0BJS7+KqCSnebXZTifoOBqy0LO8UnmVW8ygS16dOJ9rhqsrFtXqVJKoLJUqS16MInqe1lY0UkqzHJWbHJVmOSuuMT
ycTVlY0Fkp++qSyU/wAyuyET4rG1ZakzvVSaQU55KpzycGvYoRPgMbVlqVrqTrWNeP1q/dSdaxruTrX1GFjsfE4qrIzbyTrWHdv1rSvJOtYl
3J1r7LCRPmK9WRSuH61nyPzU1xL1qhLJ1r6zDx0PDq1ZEm+pY3qh5lSxy17MInj1asjYt3rUtZMYrBgkrUtZOnNauJ58qsrnRWsnSte1k6Vz
1rL0rXtZelYSiXTqyub1vJ0rQhesa3l6c1filqOU+jwlWV0asb1MslZ8clTrJW0In3+X1ZaF5ZKkV6orLUqyV3QifpGAqy0NBJKtxSVlRy81
bikrrjE+4w1WVjXgfpWjbvWLBJWjBL0rTlPU9rKxtQPV6J6yIJOlXopKaiefWqysaSyUjScVWWWhpOK6qcdT5jE1ZHznBJwKuRy1kQS9KuRy
+9f5yKByYLAy00NJZKXzaprNS+b712U4H6DgcDLTQtebR5lVPO96BL716dOB9rhsDK2xdWSpUlrPEtSpNXowgep9RdjTjkqxHJWWktWY5a64
wPKxOBlbY0kk4p/m1RWan+biuyED4nG4F66E7yVUnk60PLxVSaXrXsUIHwGNwL10K91J1rGvJetXrqXrWNeTdea+owsD4nFYF9jOvJetYd3L
1rRvJetYl3L1r7HCQPma+Bl2KdxJyaoSScmpLmbrWfLLzX1mHhoeFWwMuxN5vNSxye9Z/m89aljmr2oQ0PHq4F9jZt5ORzWpaydKwLeXkVqW
svStHA8+WBlfY6O1k6Vr2snSuctZelbFrL05rGUDSngXfY37eTpWhDJWJby9K0IZaz5D6LCYGV1oa0clTLJWdHLUyy1vGB9/l+BemhoLLUiy
1QWapFmruhA/ScBgZaaGkklW4pKyY5verUMvSuuMD7fDYF22NqCWtG3l96woJelaMEtXyHq/UXbY3IJfer0UvFY0EvSr0UtNQPOr4GVtjUWS
hpKprLQ0tddOB8zicC+x83QXHA5q7Hce9czBe9Oaux3vvX+daos+wwWWrTQ31ufel+0e9Yq3vvS/bRjrXZTos/QcDlq00Nk3PvSfafesf7b7
0fbfevTp0Wfa4fLVbY2hce9SpcD1rBF771Kl7716MKLPU/s1W2OhjuferCXHvXPJe+9WI733rrjRZ5OJy1W2OgW496f9o461hre8daf9t967
IUWfFY3LVroaz3FU57gY61Re996qTXvvXsUKLPgMblq10Jrq5681jXlz15our3rzWNeXvXmvqMLRZ8TistXYZeXHXmsS7uOvNOvL0c81iXV6
Oea+ywlF6HzNfLV2HXFzz1qhJce9Vbm9561QlvevNfWYeieFVy1djT+0c9aljuPesH7b71LHej1r2YUXY8erlq7HTwXHTmtS1uOnNclb3vI5
rUtb3pzWros8+WWq+x2NrcdOa17a46Vx1rfdOa2LW96c1hKizSnlqvsddb3HSr8Nz71y0F705rQivenNZqifRYTLVdaHSR3HvUy3HvWBHej1
qdb33reNFn3+Ay1aaG6tx71Itx71hLej1qVb0etd0KLP0nAZatNDfjuPercVz71zcd6PWrUN7z1rrjRZ9vhstVtjqILitGC46c1ysF771oQX
o9a09iz1P7NVtjq4LjpzV2K4965mC96c1divR601RZ59fLV2OiW5oa4461jLe+9DXvHWuqnRPmcTlq7HyxBqXTmrsepe9cJBqvvVyPVePvV/
AKwnkexgqK0O1GpZ707+0h61x66r70v9q8fersp4TyP0HA0VodcdTHrSf2kP71cl/avvSDVfevTp4TyPtcNRVjsRqQ9akTUveuMGq/7VSrqv
vXowwnkep7FWO2TUverMepe9cOmq+9WY9V96644Q8nE0VY7ZdS96cdTHrXHLqvHWn/2r712Qwh8VjaK1OrfUveqc+pcHmucfVf8AaqpNqvvX
sUMJ5HwGNorU27rUuvNY15qXXmsq61XrzWNear1+avqMLhD4nFUUaV7qXXmsS71LrzWZear15rDu9V6819lhMJtofMV6KNi41LOeaoSal71g
XOq9fmqhLqvJ5r6zD4TyPDrUUdR/aQz1qWPUveuM/tX3qWPVfevZhhDx6tFHeQakPWtW11Mcc153b6ryOa1bXVfetHhDzpUUejWupdOa17XU
unzV5za6r05rYtdV6fNWMsJ5GlOirnodvqQ45q/DqfvXAwar05rQi1XpzWawnkfR4Siro7lNS96nXUveuKj1X/aqZdV/2q3hhPI+/wAvorQ7
NdS96lXUveuMXVfepV1X/aruhhPI/SMBRWh2kepf7VW4tSx3rho9V96tRarz1rrjhD7jDUVY72DUunNaMGpdOa8/g1X/AGq0oNV6fNWn1Q9T
2Ksd/BqXvV6LUuOtcFBqvTmr0Oq+9NYQ8+vRVjt11L3obUveuRGq/wC1SNqvHWuqnhD5jE0Uf//Z
"""


def hero_jpeg():
    return base64.b64decode("".join(HERO_JPEG_B64.split()))


def png(width, height, seed):
    rows = bytearray()
    state = seed
    for _y in range(height):
        rows.append(0)
        for _x in range(width):
            state = (state * 1103515245 + 12345) & 0x7fffffff
            r = (state >> 16) & 255
            state = (state * 1103515245 + 12345) & 0x7fffffff
            g = (state >> 16) & 255
            state = (state * 1103515245 + 12345) & 0x7fffffff
            b = (state >> 16) & 255
            rows += bytes((r, g, b))
    return (b"\x89PNG\r\n\x1a\n" +
            chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)) +
            chunk(b"IDAT", zlib.compress(bytes(rows), 6)) +
            chunk(b"IEND", b""))

def zip_write(path, files):
    with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED) as z:
        for name, data in files.items():
            info = zipfile.ZipInfo(name, date_time=(2025, 1, 2, 3, 4, 6))
            info.compress_type = zipfile.ZIP_DEFLATED
            z.writestr(info, data)

css = ["/* generated stylesheet; comments go away when minified */"]
for i in range(140):
    css.append(f"/* rule number {i} explains card {i} with a few distinct words */\n"
               f".card-{i} {{ margin: 0px; padding: {i % 9}px; color: #{i * 12345 % 0xffffff:06x}; }}")
js = ["// generated script; comments go away when minified"]
for i in range(90):
    js.append(f"// function {i} adds {i} to its argument after a deliberately wordy explanation\n"
              f"function fn{i}(value) {{ const local{i} = {i} + 1; return value + local{i}; }}")
html = f"""<!doctype html>
<html lang="tr">
  <head>
    <meta charset="windows-1254">
    <title>Kafe</title>
    <link rel="stylesheet" href="css/site.css">
    <!-- a comment that the minifier drops -->
  </head>
  <body>
    <h1>{marker} Merhaba dünya! İİşşÜüÖöÇçĞğ</h1>
    <p>İstanbul'da güneşli bir gün. Çayınızı için.</p>
    <img src="img/hero.jpg" alt="Kafe">
    <script src="js/app.js"></script>
"""
for i in range(35):
    html += f"    <!-- filler comment {i}: minify removes this line from the served page -->\n"
html += "  </body>\n</html>\n"

zip_write(os.path.join(out, "kafe.zip"), {
    "index.html": html.encode("cp1254"),
    "css/site.css": "\n".join(css).encode("utf-8"),
    "js/app.js": "\n".join(js).encode("utf-8"),
    "img/hero.jpg": hero_jpeg(),
})
zip_write(os.path.join(out, "bakim.zip"), {
    "index.html": ("<!doctype html>\n<html lang=\"tr\"><head><meta charset=\"utf-8\"><title>Bakim</title></head>"
                   "<body><p>bakim-recovery-marker Asıl sayfa.</p></body></html>\n").encode("utf-8"),
    "robots.txt": b"User-agent: *\nDisallow: /gizli\n",
})
open(os.path.join(out, "logo.png"), "wb").write(png(96, 32, 99))
PY
}

create_s3_bucket() {
  python3 - "$MINIO_PORT" "$BUCKET" "$S3_ACCESS" "$S3_SECRET" "$S3_REGION" <<'PY'
import datetime, hashlib, hmac, sys, urllib.error, urllib.request
port, bucket, access, secret, region = sys.argv[1:]
host = f"127.0.0.1:{port}"
now = datetime.datetime.now(datetime.timezone.utc)
amzdate, datestamp = now.strftime("%Y%m%dT%H%M%SZ"), now.strftime("%Y%m%d")
payload = hashlib.sha256(b"").hexdigest()
headers = f"host:{host}\nx-amz-content-sha256:{payload}\nx-amz-date:{amzdate}\n"
signed = "host;x-amz-content-sha256;x-amz-date"
canonical = f"PUT\n/{bucket}\n\n{headers}\n{signed}\n{payload}"
scope = f"{datestamp}/{region}/s3/aws4_request"
to_sign = f"AWS4-HMAC-SHA256\n{amzdate}\n{scope}\n{hashlib.sha256(canonical.encode()).hexdigest()}"
def sign(key, msg):
    return hmac.new(key, msg.encode(), hashlib.sha256).digest()
key = sign(("AWS4" + secret).encode(), datestamp)
key = sign(key, region)
key = sign(key, "s3")
key = sign(key, "aws4_request")
sig = hmac.new(key, to_sign.encode(), hashlib.sha256).hexdigest()
auth = f"AWS4-HMAC-SHA256 Credential={access}/{scope}, SignedHeaders={signed}, Signature={sig}"
req = urllib.request.Request(f"http://{host}/{bucket}", method="PUT",
                             headers={"x-amz-date": amzdate, "x-amz-content-sha256": payload, "Authorization": auth})
try:
    with urllib.request.urlopen(req, timeout=10) as res:
        print(res.status)
except urllib.error.HTTPError as e:
    body = e.read().decode(errors="replace")
    if e.code == 409 and "BucketAlreadyOwnedByYou" in body:
        print("exists")
    else:
        print(f"HTTP {e.code}: {body}", file=sys.stderr)
        raise SystemExit(1)
PY
}

minio_ready() {
  curl -fsS --max-time 2 "http://127.0.0.1:$MINIO_PORT/minio/health/live" >/dev/null 2>&1
}

project_network() { # project_network -> default compose network of the current project
  docker network ls --filter "label=com.docker.compose.project=$PROJECT" \
    --filter "label=com.docker.compose.network=default" --format '{{.Name}}' 2>/dev/null | head -n 1 || true
}

extract_setup_code() {
  local cid logs token
  cid=$(dc ps -q control 2>/dev/null | head -n 1 || true)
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

setup_admin() {
  wait_until "setup code in control logs" 45 wait_setup_code
  : > "$COOKIES"
  local code
  code=$(panel -H 'Content-Type: application/json' \
    -d "{\"token\":\"$SETUP_CODE\",\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASSWORD\"}" \
    -o "$TMP/setup.json" -w '%{http_code}' "https://$PANEL_HOST/api/setup" || true)
  [ "$code" = 200 ] || die "setup returned HTTP $code: $(cat "$TMP/setup.json" 2>/dev/null || true)"
  CSRF=$(json_get "$TMP/setup.json" csrf_token)
  [ -n "$CSRF" ] || die "setup response has no csrf_token"
  ok "administrator created through the setup token"
}

login_admin() {
  : > "$COOKIES"
  local code
  code=$(panel -H 'Content-Type: application/json' \
    -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASSWORD\"}" \
    -o "$TMP/login.json" -w '%{http_code}' "https://$PANEL_HOST/api/session" || true)
  [ "$code" = 200 ] || die "login on restored installation returned HTTP $code: $(cat "$TMP/login.json" 2>/dev/null || true)"
  CSRF=$(json_get "$TMP/login.json" csrf_token)
  [ -n "$CSRF" ] || die "login response has no csrf_token"
  ok "the old administrator logs in on the restored installation"
}

create_site() { # create_site <name> <domain> <opens> <expires> <owner> <notice> <zip> <outfile> -> prints id
  local name=$1 domain=$2 opens=$3 expires=$4 owner=$5 notice=$6 zip=$7 out=$8 code
  code=$(panel -X POST -H "X-CSRF-Token: $CSRF" \
    -F "name=$name" -F "domain=$domain" -F "opens_on=$opens" -F "expires_on=$expires" \
    -F "owner_email=$owner" -F "owner_notice=$notice" -F "file=@$zip" \
    -o "$out" -w '%{http_code}' "https://$PANEL_HOST/api/sites" || true)
  [ "$code" = 201 ] || die "create site $name: HTTP $code: $(cat "$out" 2>/dev/null || true)"
  json_get "$out" site.id
}

capture_http() { # capture_http <meta> <bodydir> <rel> <label> <host> <path>
  local meta=$1 bodydir=$2 rel=$3 label=$4 host=$5 path=$6 code ct et loc
  mkdir -p "$bodydir/$(dirname "$rel")"
  code=$(site_http "$host" "$path" "$TMP/.hdr" "$bodydir/$rel")
  ct=$(header_value "$TMP/.hdr" "Content-Type")
  et=$(header_value "$TMP/.hdr" "ETag")
  loc=$(header_value "$TMP/.hdr" "Location")
  printf '%s\t%s\t%s\t%s\t%s\n' "$label" "$code" "$ct" "$et" "$loc" >> "$meta"
}

capture_site_content() { # capture_site_content <outdir> <key> <siteid> <host> <alt host>
  local out=$1 key=$2 sid=$3 host=$4 alt=${5-}
  local meta="$out/origin/$key/meta.tsv"
  mkdir -p "$out/origin/$key/body" "$out/raw/$key"
  : > "$meta"
  python3 - "$out/files-$key.json" <<'PY' > "$TMP/paths.$key"
import json, sys
data = json.load(open(sys.argv[1]))
print("/")
for f in data.get("files", []):
    print(f["path"])
PY
  local path rel
  while IFS= read -r path; do
    [ -n "$path" ] || continue
    rel=$(python3 -c 'import sys; p=sys.argv[1]; print("ROOT" if p == "/" else p.lstrip("/"))' "$path")
    capture_http "$meta" "$out/origin/$key/body" "$rel" "$path" "$host" "$path"
    if [ "$path" != "/" ]; then
      local q rawcode
      q=$(python3 -c 'import sys, urllib.parse; print(urllib.parse.quote(sys.argv[1], safe=""))' "$path")
      api_ok "raw download $key $path" GET "/api/sites/$sid/files/raw?path=$q" "" "$out/raw/$key/$rel" 200
    fi
  done < "$TMP/paths.$key"
  capture_http "$meta" "$out/origin/$key/body" "REDIRECT_ESKI" "/eski" "$host" "/eski"
  if [ -n "$alt" ]; then
    capture_http "$meta" "$out/origin/$key/body" "ALT_ROOT" "ALT:/" "$alt" "/"
  fi
}

capture_state() { # capture_state <outdir>
  local out=$1
  mkdir -p "$out"
  api_ok "capture settings" GET /api/settings "" "$out/settings.json" 200
  api_ok "capture mail settings" GET /api/mail/settings "" "$out/mail.json" 200
  api_ok "capture site A" GET "/api/sites/$SITE_A_ID" "" "$out/site-a.json" 200
  api_ok "capture site B" GET "/api/sites/$SITE_B_ID" "" "$out/site-b.json" 200
  api_ok "capture redirects A" GET "/api/sites/$SITE_A_ID/redirects" "" "$out/redirects-a.json" 200
  api_ok "capture holding B" GET "/api/sites/$SITE_B_ID/holding" "" "$out/holding-b.json" 200
  api_ok "capture files A" GET "/api/sites/$SITE_A_ID/files" "" "$out/files-a.json" 200
  api_ok "capture files B" GET "/api/sites/$SITE_B_ID/files" "" "$out/files-b.json" 200
  api_ok "capture forms A" GET "/api/sites/$SITE_A_ID/forms" "" "$out/forms-a.json" 200
  api_ok "capture turnstile A" GET "/api/sites/$SITE_A_ID/forms/turnstile" "" "$out/turnstile-a.json" 200
  api_ok "capture performance A" GET "/api/sites/$SITE_A_ID/performance" "" "$out/perf-a.json" 200
  api_ok "capture form messages A" GET "/api/sites/$SITE_A_ID/forms/messages" "" "$out/messages-a.json" 200
  capture_site_content "$out" a "$SITE_A_ID" "$SITE_A" "$SITE_A2"
  capture_site_content "$out" b "$SITE_B_ID" "$SITE_B" ""
}

write_verify_py() {
  cat > "$TMP/verify.py" <<'PY'
import json
import os
import sys


def fail(message):
    print("RECOVERY CHECK FAIL: " + message, file=sys.stderr)
    sys.exit(1)


def check(condition, message):
    if not condition:
        fail(message)


def load(path):
    with open(path, encoding="utf-8") as f:
        return json.load(f)


def read_meta(path):
    rows = {}
    with open(path, encoding="utf-8") as f:
        for line in f:
            parts = line.rstrip("\n").split("\t")
            while len(parts) < 5:
                parts.append("")
            rows[parts[0]] = tuple(parts[1:5])
    return rows


def read_tree(root):
    files = {}
    for dirpath, _dirs, names in os.walk(root):
        for name in names:
            p = os.path.join(dirpath, name)
            rel = os.path.relpath(p, root)
            with open(p, "rb") as f:
                files[rel] = f.read()
    return files


def file_listing(data):
    return [(f["path"], f["size"], f["type"], f["etag"]) for f in data.get("files", [])]


def site_details(site, other):
    keys = ["name", "state", "maintenance_until", "opens_on", "expires_on", "owner_email", "owner_notice", "fingerprint"]
    check(all(site.get(k) == other.get(k) for k in keys),
          f"site details changed: {[(k, site.get(k), other.get(k)) for k in keys if site.get(k) != other.get(k)]}")
    domains = lambda s: sorted((d.get("name"), d.get("primary"), d.get("redirect")) for d in s.get("domains", []))
    check(domains(site) == domains(other), f"site domains changed: {domains(site)} -> {domains(other)}")


def check_old(out, site_a_id, site_b_id):
    settings = load(os.path.join(out, "settings.json"))
    check(settings.get("public_pages_language") == "tr", "old public pages language is not tr")
    check(bool((settings.get("holding_page") or {}).get("logo")), "old holding page has no logo")
    mail = load(os.path.join(out, "mail.json"))
    smtp = mail.get("smtp") or {}
    check(smtp.get("configured") is True and smtp.get("password_set") is True,
          f"old SMTP password was not stored: {smtp}")
    forms = load(os.path.join(out, "forms-a.json"))
    fs = forms.get("settings") or {}
    check(forms.get("enabled") is True and forms.get("state") == "ready", f"old forms not ready: {forms}")
    check(fs.get("turnstile_site_key") == "0x4AAAAAAATestSiteKey", "old Turnstile site key missing")
    check(fs.get("turnstile_secret_set") is True, "old Turnstile secret was not stored")
    check(fs.get("recipients") == ["form@example.com"] and fs.get("retention_days") == 90 and fs.get("mails_per_hour") == 7,
          f"old form settings missing: {fs}")
    messages = load(os.path.join(out, "messages-a.json")).get("messages") or []
    check(len(messages) >= 1, "old installation has no form message before the backup")
    perf = load(os.path.join(out, "perf-a.json"))
    check(perf.get("minify_enabled") is True, "old site minify is not enabled")
    images = ((perf.get("images") or {}).get("result") or {})
    check(images.get("converted", 0) >= 1, f"old WebP conversion did not convert an image: {images}")
    minify = ((perf.get("minify") or {}).get("result") or {})
    check(minify.get("enabled") is True, f"old minify result not enabled: {minify}")
    site_a = load(os.path.join(out, "site-a.json"))["site"]
    check(site_a.get("owner_email") == "owner@example.com" and site_a.get("owner_notice") is True,
          "old site A owner missing")
    check(site_a.get("opens_on") == "2025-01-01" and site_a.get("expires_on") == "2030-12-31", "old site A dates changed")
    check({d["name"] for d in site_a.get("domains", [])} == {"kafe.example.com", "kafe2.example.com"},
          f"old site A domains: {site_a.get('domains')}")
    site_b = load(os.path.join(out, "site-b.json"))["site"]
    check(site_b.get("state") == "maintenance" and site_b.get("maintenance_until") == "2030-01-01T00:00:00Z",
          f"old site B not in maintenance: {site_b}")
    check(site_b.get("owner_email") == "bakim@example.com", "old site B owner missing")
    check(site_b.get("opens_on") == "2024-06-01" and site_b.get("expires_on") == "2029-05-31", "old site B dates changed")
    holding = load(os.path.join(out, "holding-b.json"))["holding"]
    check(holding.get("use_default") is False and (holding.get("page") or {}).get("title") == "Bakımdayız",
          f"old site B holding page missing: {holding}")
    files_a = load(os.path.join(out, "files-a.json"))
    paths = {f["path"]: f for f in files_a.get("files", [])}
    check("/img/hero.webp" in paths and paths["/img/hero.webp"]["type"] == "image/webp", "old site A has no WebP file")
    check(paths.get("/index.html", {}).get("type") == "text/html; charset=windows-1254",
          f"old Turkish page encoding changed: {paths.get('/index.html')}")
    meta_a = read_meta(os.path.join(out, "origin", "a", "meta.tsv"))
    check(meta_a.get("/", ("", "", "", ""))[0] == "200", "old origin did not serve site A root")
    check(meta_a["/"][1] == "text/html; charset=windows-1254", f"old root content type: {meta_a['/']}")
    check(meta_a.get("/img/hero.webp", ("", "", "", ""))[0] == "200" and meta_a["/img/hero.webp"][1] == "image/webp",
          f"old origin did not serve WebP: {meta_a.get('/img/hero.webp')}")
    check(meta_a.get("/eski", ("", "", "", ""))[0] == "301" and "/yeni" in meta_a["/eski"][3],
          f"old redirect wrong: {meta_a.get('/eski')}")
    check(meta_a.get("ALT:/", ("", "", "", ""))[0] == "200", f"old second domain not served: {meta_a.get('ALT:/')}")
    bodies_a = read_tree(os.path.join(out, "origin", "a", "body"))
    root = bodies_a.get("ROOT", b"")
    check(b"hero.webp" in root, "old root page was not rewritten for WebP")
    check(b"kafe-recovery-marker" in root, "old root page marker missing")
    check(bodies_a.get("ALT_ROOT") == root, "old second domain does not serve the same page")
    css_body = bodies_a.get("css/site.css", b"")
    js_body = bodies_a.get("js/app.js", b"")
    check(b"generated stylesheet" not in css_body and b"generated script" not in js_body,
          "old CSS or JS was not minified")
    meta_b = read_meta(os.path.join(out, "origin", "b", "meta.tsv"))
    check(meta_b.get("/", ("", "", "", ""))[0] == "503", f"old maintenance site did not answer 503: {meta_b.get('/')}")
    bodies_b = read_tree(os.path.join(out, "origin", "b", "body"))
    page = bodies_b.get("ROOT", b"").decode("utf-8", errors="replace")
    check("data:image/png;base64," in page and "Bakımdayız" in page, "old maintenance page or logo missing")
    print("ok  old installation data and served files verified")


def check_compare(before, after):
    for name in ["settings.json", "mail.json", "redirects-a.json", "holding-b.json"]:
        check(load(os.path.join(before, name)) == load(os.path.join(after, name)), f"{name} changed after restore")
    for key in ["a", "b"]:
        check(file_listing(load(os.path.join(before, f"files-{key}.json"))) ==
              file_listing(load(os.path.join(after, f"files-{key}.json"))),
              f"site {key} file listing changed after restore")
        check(load(os.path.join(before, f"site-{key}.json"))["site"].get("id") ==
              load(os.path.join(after, f"site-{key}.json"))["site"].get("id"), f"site {key} id changed")
        site_details(load(os.path.join(before, f"site-{key}.json"))["site"],
                     load(os.path.join(after, f"site-{key}.json"))["site"])
        old_meta = read_meta(os.path.join(before, "origin", key, "meta.tsv"))
        new_meta = read_meta(os.path.join(after, "origin", key, "meta.tsv"))
        check(old_meta == new_meta, f"site {key} origin headers/status changed: {old_meta} -> {new_meta}")
        check(read_tree(os.path.join(before, "origin", key, "body")) ==
              read_tree(os.path.join(after, "origin", key, "body")), f"site {key} served bytes changed")
        check(read_tree(os.path.join(before, "raw", key)) == read_tree(os.path.join(after, "raw", key)),
              f"site {key} stored file bytes changed")
    forms_before = load(os.path.join(before, "forms-a.json"))
    forms_after = load(os.path.join(after, "forms-a.json"))
    for field in ["enabled", "settings", "owner_email", "recipients_effective", "state", "turnstile_problem"]:
        check(forms_before.get(field) == forms_after.get(field), f"forms field {field} changed after restore")
    check((forms_after.get("settings") or {}).get("turnstile_secret_set") is True,
          "Turnstile secret cannot be read on the restored installation")
    check((load(os.path.join(after, "mail.json")).get("smtp") or {}).get("password_set") is True,
          "SMTP password cannot be read on the restored installation")
    turn_before = load(os.path.join(before, "turnstile-a.json"))
    turn_after = load(os.path.join(after, "turnstile-a.json"))
    for field in ["domains", "enabled", "site_key", "secret_set", "problem"]:
        check(turn_before.get(field) == turn_after.get(field), f"Turnstile field {field} changed after restore")
    perf_before = load(os.path.join(before, "perf-a.json"))
    perf_after = load(os.path.join(after, "perf-a.json"))
    check(perf_before.get("minify_enabled") is True and perf_after.get("minify_enabled") is True,
          "minify setting changed after restore")
    check((perf_before.get("images") or {}).get("result") == (perf_after.get("images") or {}).get("result"),
          "WebP conversion result changed after restore")
    check((perf_before.get("minify") or {}).get("result") == (perf_after.get("minify") or {}).get("result"),
          "minify result changed after restore")
    messages_before = load(os.path.join(before, "messages-a.json")).get("messages") or []
    messages_after = load(os.path.join(after, "messages-a.json")).get("messages") or []
    check(len(messages_before) >= 1, "no form message before the backup")
    check(messages_after == [], f"form messages came back from the backup: {messages_after}")
    counts_after = load(os.path.join(after, "forms-a.json")).get("counts") or {}
    check(all(n == 0 for n in counts_after.values()), f"restored forms.db is not empty: {counts_after}")
    print("ok  restored installation matches: site files byte for byte, headers (ETag, Content-Type), settings, logo, secrets")


if __name__ == "__main__":
    mode = sys.argv[1]
    if mode == "old":
        check_old(sys.argv[2], sys.argv[3], sys.argv[4])
    elif mode == "compare":
        check_compare(sys.argv[2], sys.argv[3])
    else:
        fail("unknown mode")
PY
}

perf_ready() { # perf_ready <job images|minify> -> 0 ready, 2 failed, 1 waiting
  python3 - "$TMP/perf.json" "$1" <<'PY'
import json, sys
job = sys.argv[2]
d = json.load(open(sys.argv[1]))
if (d.get("failed") or {}).get(job):
    raise SystemExit(2)
if (d.get("pending") or {}).get(job):
    raise SystemExit(1)
if job == "images":
    result = (d.get("images") or {}).get("result") or {}
    raise SystemExit(0 if result.get("converted", 0) >= 1 else 1)
result = (d.get("minify") or {}).get("result") or {}
raise SystemExit(0 if d.get("minify_enabled") is True and result.get("enabled") is True else 1)
PY
}

wait_perf_job() { # wait_perf_job <label> <job>
  local label=$1 job=$2 deadline code rc
  deadline=$(( $(date +%s) + 90 ))
  while [ "$(date +%s)" -lt "$deadline" ]; do
    code=$(api_call GET "/api/sites/$SITE_A_ID/performance" "" "$TMP/perf.json")
    [ "$code" = 200 ] || die "$label: performance HTTP $code: $(cat "$TMP/perf.json" 2>/dev/null || true)"
    rc=0
    perf_ready "$job" || rc=$?
    if [ "$rc" = 0 ]; then return 0; fi
    if [ "$rc" = 2 ]; then die "$label: job failed: $(cat "$TMP/perf.json")"; fi
    sleep 0.5
  done
  die "$label: timed out: $(cat "$TMP/perf.json" 2>/dev/null || true)"
}

# --- setup: build image, MinIO, old installation -------------------------------------------

for tool in docker openssl curl python3 bash; do require_tool "$tool"; done
docker info >/dev/null 2>&1 || die "docker is not available"
docker compose version >/dev/null 2>&1 || die "docker compose is not available"

if [ "$BUILD_IMAGE" = 1 ]; then
  log "building local image $IMAGE (never pushed)"
  if ! docker build -t "$IMAGE" \
    --build-arg VERSION=rehearsal --build-arg COMMIT="$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo none)" \
    --build-arg DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$ROOT" >"$TMP/build.log" 2>&1; then
    tail -80 "$TMP/build.log" >&2 || true
    die "local image build failed"
  fi
fi
docker image inspect "$IMAGE" >/dev/null 2>&1 || die "local image $IMAGE not found"

make_fixtures
write_verify_py

log "starting MinIO container $MINIO_CONTAINER on the documentation test ports"
docker network create "$MINIO_NETWORK" >/dev/null
docker volume create "$MINIO_VOLUME" >/dev/null
docker run -d --name "$MINIO_CONTAINER" --user root --network "$MINIO_NETWORK" --network-alias minio \
  -p "127.0.0.1::9000" \
  -e "MINIO_ROOT_USER=$S3_ACCESS" -e "MINIO_ROOT_PASSWORD=$S3_SECRET" -e "MINIO_SITE_REGION=$S3_REGION" \
  -v "$MINIO_VOLUME:/data" "$MINIO_IMAGE" server /data --address :9000 --console-address :9001 >/dev/null
MINIO_PORT=$(published_port "$MINIO_CONTAINER" 9000)
wait_until "MinIO health" 40 minio_ready
create_s3_bucket >/dev/null
ok "MinIO is running and bucket $BUCKET exists"

log "installing the old installation with deploy/install.sh (project $PROJECT)"
if ! env COMPOSE_PROJECT_NAME="$PROJECT" ZEROSTACK_IMAGE="$IMAGE" \
  ZEROSTACK_HTTP_PORT=0 ZEROSTACK_HTTPS_PORT=0 \
  ZEROSTACK_CADDY_OPTION=local_certs \
  bash -s -- --source "$ROOT" --dir "$OLD_DIR" --ip 203.0.113.10 --domain "$PANEL_HOST" --preview-host off --yes \
  <"$ROOT/deploy/install.sh" >"$OLD_INSTALL_LOG" 2>&1; then
  cat "$OLD_INSTALL_LOG" >&2
  die "deploy/install.sh failed on the old installation"
fi
CUR_DIR="$OLD_DIR"
HTTPS_PORT=$(compose_port caddy 443)
wait_healthy control 180
wait_healthy origin 180
wait_healthy caddy 120
copy_caddy_ca "$CA_CERT"
wait_until "old panel HTTPS /api/health" 60 panel_healthy
ok "old installation is running and the panel answers over HTTPS"
OLD_SECRET=$(sed -n 's/^ZEROSTACK_SECRET_KEY=//p' "$OLD_DIR/.env" | head -n 1)
[ -n "$OLD_SECRET" ] || die "old .env has no ZEROSTACK_SECRET_KEY"
setup_admin

log "creating the sites and their settings through the panel"
SITE_A_ID=$(create_site "Kafe" "$SITE_A" "2025-01-01" "2030-12-31" "owner@example.com" 1 "$FIXTURES/kafe.zip" "$TMP/site-a.json")
[ -n "$SITE_A_ID" ] || die "site A has no id"
wait_until "site A served through the old proxy" 90 site_serves "$SITE_A" "/" "$SITE_MARKER"
SITE_B_ID=$(create_site "Bakım" "$SITE_B" "2024-06-01" "2029-05-31" "bakim@example.com" 1 "$FIXTURES/bakim.zip" "$TMP/site-b.json")
[ -n "$SITE_B_ID" ] || die "site B has no id"
wait_until "site B served through the old proxy" 90 site_serves "$SITE_B" "/" "bakim-recovery-marker"
ok "sites created; both served through the old proxy"

api_ok_versioned "site A second domain" PATCH "/api/sites/$SITE_A_ID" \
  "/api/sites/$SITE_A_ID" site.details_version details_version \
  "{\"domains\":[{\"name\":\"$SITE_A\",\"primary\":true,\"redirect\":false},{\"name\":\"$SITE_A2\",\"primary\":false,\"redirect\":false}]}" \
  "$TMP/site-a-patch.json" 200
wait_until "site A second domain served" 60 site_serves "$SITE_A2" "/" "$SITE_MARKER"
api_ok_versioned "site A redirects" PUT "/api/sites/$SITE_A_ID/redirects" \
  "/api/sites/$SITE_A_ID/redirects" version version \
  '{"redirects":[{"from":"/eski","to":"/yeni","code":301}]}' "$TMP/redirects.json" 200
redirect_ok() {
  local code
  code=$(site_http "$SITE_A" "/eski" "$TMP/redirect.hdr" "$TMP/redirect.body")
  [ "$code" = 301 ] && case "$(header_value "$TMP/redirect.hdr" "Location")" in *"/yeni"*) return 0 ;; *) return 1 ;; esac
}
wait_until "site A redirect through the old proxy" 60 redirect_ok
ok "second domain and redirect are served"

logo_code=$(panel -X POST -H "X-CSRF-Token: $CSRF" -F "file=@$FIXTURES/logo.png" \
  -o "$TMP/logo.json" -w '%{http_code}' "https://$PANEL_HOST/api/holding/logo" || true)
[ "$logo_code" = 200 ] || die "holding logo upload returned HTTP $logo_code: $(cat "$TMP/logo.json" 2>/dev/null || true)"
python3 - "$TMP/logo.json" "$TMP/settings-payload.json" "$TMP/holding-payload.json" <<'PY'
import json, sys
logo = json.load(open(sys.argv[1]))["logo"]
settings = {
    "public_pages_language": "tr",
    "holding_page": {"template": "logo", "title": "Kısa bir bakım", "text": "Sunucu bakımı sürüyor.\nTeşekkür ederiz.", "logo": logo},
    "contact_details": {"name": "Kafe Destek", "phone": "+90 555 000 00 00", "email": "destek@example.com", "website": "https://kafe.example.com"},
}
json.dump(settings, open(sys.argv[2], "w"), ensure_ascii=False)
page = {"use_default": False, "page": {"template": "logo", "title": "Bakımdayız", "text": "Kısa bir bakım başladı.\nTeşekkür ederiz.", "logo": logo}}
json.dump(page, open(sys.argv[3], "w"), ensure_ascii=False)
PY
api_ok_versioned "global holding settings" PUT /api/settings \
  /api/settings version version "$(cat "$TMP/settings-payload.json")" "$TMP/settings-put.json" 200
api_ok_versioned "site B holding page" PUT "/api/sites/$SITE_B_ID/holding" \
  "/api/sites/$SITE_B_ID/holding" holding.version version "$(cat "$TMP/holding-payload.json")" "$TMP/holding-put.json" 200
api_ok "site B maintenance" POST "/api/sites/$SITE_B_ID/state" \
  '{"state":"maintenance","maintenance_until":"2030-01-01T00:00:00Z"}' "$TMP/state-b.json" 200
maintenance_ok() {
  local code
  code=$(site_http "$SITE_B" "/" "$TMP/maint.hdr" "$TMP/maint.body")
  [ "$code" = 503 ] && grep -q 'data:image/png;base64,' "$TMP/maint.body"
}
wait_until "site B maintenance page with logo through the old proxy" 60 maintenance_ok
ok "maintenance page and logo are served"

api_ok_versioned "mail settings" PUT /api/mail/settings /api/mail/settings version version \
  "{\"primary\":\"smtp\",\"fallback_enabled\":false,\"digest_enabled\":false,\"recipients\":[\"admin@example.com\"],\"retention_days\":30,\"language\":\"en\",\"form_mails_per_hour\":60,\"form_mails_per_day\":500,\"smtp\":{\"host\":\"127.0.0.1\",\"port\":2525,\"username\":\"mailer\",\"tls\":\"starttls\",\"from\":\"no-reply@example.com\",\"password\":\"$MAIL_PASSWORD\"},\"resend\":{\"from\":\"\",\"api_key\":\"\"}}" \
  "$TMP/mail-put.json" 200
api_ok_versioned "site A forms settings and Turnstile key" PUT "/api/sites/$SITE_A_ID/forms" \
  "/api/sites/$SITE_A_ID/forms" version version \
  "{\"enabled\":true,\"settings\":{\"recipients\":[\"form@example.com\"],\"subject\":\"Kafe formu {site}\",\"thanks_path\":\"/tesekkurler\",\"retention_days\":90,\"mails_per_hour\":7,\"turnstile_site_key\":\"$TURNSTILE_SITE_KEY\"},\"turnstile_secret\":\"$TURNSTILE_SECRET\"}" \
  "$TMP/forms-put.json" 200
wait_until "site A forms token through the old proxy" 60 forms_token_ok
ok "forms route is live through the old proxy"
api_ok "form test message" POST "/api/sites/$SITE_A_ID/forms/test" '{}' "$TMP/forms-test.json" 200
api_ok "form messages after test message" GET "/api/sites/$SITE_A_ID/forms/messages" "" "$TMP/messages-before.json" 200
python3 - "$TMP/messages-before.json" <<'PY'
import json, sys
messages = json.load(open(sys.argv[1])).get("messages") or []
if len(messages) < 1:
    raise SystemExit("form test message was not stored")
print("ok  form message exists before the backup")
PY

api_ok "images plan" GET "/api/sites/$SITE_A_ID/images/plan" "" "$TMP/images-plan.json" 200
IMAGES_GEN=$(json_get "$TMP/images-plan.json" generation)
[ -n "$IMAGES_GEN" ] && [ "$IMAGES_GEN" != 0 ] || die "images plan has no generation: $(cat "$TMP/images-plan.json")"
python3 - "$TMP/images-plan.json" <<'PY'
import json, sys
plan = json.load(open(sys.argv[1]))
if not plan.get("images"):
    raise SystemExit("images plan has no image to convert")
PY
api_ok_versioned "convert images to WebP" POST "/api/sites/$SITE_A_ID/images" \
  "/api/sites/$SITE_A_ID/images/plan" version version \
  "{\"generation\":$IMAGES_GEN,\"keep_images\":[],\"keep_files\":[]}" "$TMP/images-start.json" 202
wait_perf_job "WebP conversion" images
wait_until "WebP image served" 60 origin_file_is "$SITE_A" "/img/hero.webp" 200 "image/webp"
ok "WebP conversion is on and served"

api_ok "minify plan" GET "/api/sites/$SITE_A_ID/minify/plan" "" "$TMP/minify-plan.json" 200
MINIFY_GEN=$(json_get "$TMP/minify-plan.json" generation)
[ -n "$MINIFY_GEN" ] && [ "$MINIFY_GEN" != 0 ] || die "minify plan has no generation: $(cat "$TMP/minify-plan.json")"
python3 - "$TMP/minify-plan.json" <<'PY'
import json, sys
plan = json.load(open(sys.argv[1]))
if not plan.get("files") or plan.get("before", 0) <= plan.get("after", 0):
    raise SystemExit(f"minify plan has no worthwhile files: {plan}")
PY
api_ok_versioned "enable minify" PUT "/api/sites/$SITE_A_ID/minify" \
  "/api/sites/$SITE_A_ID/minify/plan" version version \
  "{\"generation\":$MINIFY_GEN,\"enabled\":true,\"keep_files\":[]}" "$TMP/minify-start.json" 202
wait_perf_job "minify" minify
minified_ok() {
  local code
  code=$(site_http "$SITE_A" "/js/app.js" "$TMP/min.hdr" "$TMP/min.body")
  [ "$code" = 200 ] && ! grep -q 'generated script' "$TMP/min.body" && grep -q 'function' "$TMP/min.body"
}
wait_until "minified script served" 60 minified_ok
root_webp_ok() {
  local code
  code=$(site_http "$SITE_A" "/" "$TMP/min.hdr" "$TMP/min.body")
  [ "$code" = 200 ] && grep -q 'hero.webp' "$TMP/min.body"
}
wait_until "rewritten page served" 60 root_webp_ok
ok "minify is on and served (the windows-1254 page itself stays as it is)"

log "capturing the state of the old installation"
capture_state "$TMP/before"
python3 "$TMP/verify.py" old "$TMP/before" "$SITE_A_ID" "$SITE_B_ID"

log "connecting MinIO to the old project network and making a backup from the panel"
OLD_NETWORK=$(project_network)
[ -n "$OLD_NETWORK" ] || OLD_NETWORK="${PROJECT}_default"
docker network connect --alias minio "$OLD_NETWORK" "$MINIO_CONTAINER" >/dev/null
api_ok_versioned "backup storage from the panel" PUT /api/backups/storage \
  /api/backups storage_version version \
  "{\"endpoint\":\"http://minio:9000\",\"region\":\"$S3_REGION\",\"bucket\":\"$BUCKET\",\"prefix\":\"$S3_PREFIX\",\"access_key\":\"$S3_ACCESS\",\"secret_key\":\"$S3_SECRET\"}" \
  "$TMP/storage-put.json" 200
api_ok "run backup" POST /api/backups/run '{}' "$TMP/backup-run.json" 202
backup_done() {
  local code
  code=$(api_call GET /api/backups "" "$TMP/backups.json")
  [ "$code" = 200 ] || return 1
  python3 - "$TMP/backups.json" <<'PY'
import json, sys
data = json.load(open(sys.argv[1]))
snaps = data.get("snapshots") or []
runs = data.get("runs") or []
if not snaps or not runs or runs[0].get("state") != "done":
    raise SystemExit(1)
if runs[0].get("sites") != 2 or (runs[0].get("errors") or []):
    raise SystemExit(1)
print(snaps[0])
PY
}
wait_until "backup to MinIO done" 120 backup_done
python3 - "$TMP/backups.json" <<'PY' > "$TMP/snapshot-id"
import json, sys
print((json.load(open(sys.argv[1])).get("snapshots") or [""])[0])
PY
SNAPSHOT_ID=$(cat "$TMP/snapshot-id")
[ -n "$SNAPSHOT_ID" ] || die "backup produced no restore point"
ok "backup $SNAPSHOT_ID is in MinIO (2 sites)"

log "deleting the whole old installation (project $PROJECT, its volumes and directory)"
docker network disconnect "$OLD_NETWORK" "$MINIO_CONTAINER" >/dev/null 2>&1 || true
dc down --volumes --remove-orphans >/dev/null 2>&1 || die "could not delete the old installation"
ids=$(docker ps -aq --filter "label=com.docker.compose.project=$PROJECT" 2>/dev/null || true)
if [ -n "$ids" ]; then
  # shellcheck disable=SC2086
  docker rm -f $ids >/dev/null 2>&1 || true
fi
for v in control content releases caddy_data caddy_config; do
  if docker volume inspect "${PROJECT}_$v" >/dev/null 2>&1; then
    docker volume rm "${PROJECT}_$v" >/dev/null 2>&1 || die "could not delete old volume ${PROJECT}_$v"
  fi
done
rm -rf "$OLD_DIR"
ok "old installation and its volumes are gone; MinIO still holds $SNAPSHOT_ID"

# --- fresh installation: prepare files without starting, then follow the guide -----------------

log "preparing a fresh empty installation (compose.yml, Caddyfile, .env with the old key and storage)"
mkdir -p "$NEW_DIR"
cp "$ROOT/deploy/compose/standalone/compose.yml" "$NEW_DIR/compose.yml"
cp "$ROOT/deploy/compose/standalone/Caddyfile" "$NEW_DIR/Caddyfile"
chmod 644 "$NEW_DIR/compose.yml" "$NEW_DIR/Caddyfile"
cat > "$NEW_DIR/.env" <<ENVFILE
ZEROSTACK_PANEL_HOST=$PANEL_HOST
ZEROSTACK_PUBLIC_IPS=203.0.113.10
ZEROSTACK_SECRET_KEY=$OLD_SECRET
ZEROSTACK_IMAGE=$IMAGE
ZEROSTACK_PREVIEW_HOST=off
ZEROSTACK_HTTP_PORT=0
ZEROSTACK_HTTPS_PORT=0
ZEROSTACK_CADDY_OPTION=local_certs
ZEROSTACK_S3_ENDPOINT=http://minio:9000
ZEROSTACK_S3_BUCKET=$BUCKET
ZEROSTACK_S3_PREFIX=$S3_PREFIX
ZEROSTACK_S3_ACCESS_KEY=$S3_ACCESS
ZEROSTACK_S3_SECRET_KEY=$S3_SECRET
ENVFILE
chmod 600 "$NEW_DIR/.env"
CUR_DIR="$NEW_DIR"
cp "$NEW_DIR/.env" "$TMP/fresh-env"

# MinIO is the storage on another server; attach it to the fresh project's network without starting
# any ZeroStack service yet. This is test infrastructure, not a guide step.
(cd "$NEW_DIR" && docker compose create >/dev/null 2>&1) || die "docker compose create failed on the fresh installation"
NEW_NETWORK=$(project_network)
[ -n "$NEW_NETWORK" ] || NEW_NETWORK="${PROJECT}_default"
docker network connect --alias minio "$NEW_NETWORK" "$MINIO_CONTAINER" >/dev/null
ok "fresh installation prepared, no ZeroStack container started"

WRONG_SECRET=$(openssl rand -base64 32 | tr -d '\r\n')
python3 - "$NEW_DIR/.env" "$WRONG_SECRET" <<'PY'
import sys
p, key = sys.argv[1], sys.argv[2]
text = open(p, encoding="utf-8").read().splitlines()
out = [("ZEROSTACK_SECRET_KEY=" + key) if line.startswith("ZEROSTACK_SECRET_KEY=") else line for line in text]
open(p, "w", encoding="utf-8").write("\n".join(out) + "\n")
PY
chmod 600 "$NEW_DIR/.env"

log "wrong ZEROSTACK_SECRET_KEY: restore must fail clearly and leave the empty data directory alone"
run_guide() { # run_guide <logfile> <args...>; runs docker compose literally in the fresh folder
  local logfile=$1
  shift
  (cd "$NEW_DIR" && docker compose "$@") >"$logfile" 2>&1
}
if ! run_guide "$TMP/restore-list-wrong.log" run --rm --no-deps control restore --list; then
  cat "$TMP/restore-list-wrong.log" >&2
  die "restore --list failed with a wrong key"
fi
grep -q "$SNAPSHOT_ID" "$TMP/restore-list-wrong.log" || die "restore --list did not show $SNAPSHOT_ID: $(cat "$TMP/restore-list-wrong.log")"
if run_guide "$TMP/restore-wrong.log" run --rm --no-deps control restore --snapshot latest; then
  cat "$TMP/restore-wrong.log" >&2
  die "restore accepted a wrong ZEROSTACK_SECRET_KEY"
fi
grep -q "ZEROSTACK_SECRET_KEY" "$TMP/restore-wrong.log" && grep -q "wrong_key" "$TMP/restore-wrong.log" ||
  die "wrong-key error is not understandable: $(cat "$TMP/restore-wrong.log")"
if grep -qiE 'panic|goroutine |runtime error' "$TMP/restore-wrong.log"; then
  cat "$TMP/restore-wrong.log" >&2
  die "wrong-key restore crashed instead of an understandable error"
fi
wrong_error=$(grep -m1 'zerostack restore:' "$TMP/restore-wrong.log" || grep -m1 'ZEROSTACK_SECRET_KEY' "$TMP/restore-wrong.log")
ok "wrong key gives a clear error: $wrong_error"
cp "$TMP/fresh-env" "$NEW_DIR/.env"
chmod 600 "$NEW_DIR/.env"

log "following deploy/OPERATIONS.md 'After losing the server' literally"
run_guide "$TMP/restore-list.log" run --rm --no-deps control restore --list || { cat "$TMP/restore-list.log" >&2; die "restore --list failed"; }
grep -q "$SNAPSHOT_ID" "$TMP/restore-list.log" || die "restore --list did not list $SNAPSHOT_ID: $(cat "$TMP/restore-list.log")"
ok "restore --list shows $SNAPSHOT_ID"
run_guide "$TMP/restore.log" run --rm --no-deps control restore --snapshot latest || { cat "$TMP/restore.log" >&2; die "restore --snapshot latest failed"; }
grep -q "2 of 2 sites restored" "$TMP/restore.log" || die "restore did not report both sites: $(cat "$TMP/restore.log")"
ok "restore --snapshot latest restored both sites"
if ! run_guide "$TMP/up.log" up -d; then cat "$TMP/up.log" >&2; die "docker compose up -d failed"; fi
CUR_DIR="$NEW_DIR"
HTTPS_PORT=$(compose_port caddy 443)
wait_healthy control 180
wait_healthy origin 180
wait_healthy caddy 120
copy_caddy_ca "$CA_CERT"
wait_until "restored panel HTTPS /api/health" 90 panel_healthy
ok "restored control and origin are healthy behind Caddy"

# The restored routes are applied by the startup reconcile; wait until all of them are
# live through Caddy before any panel API request can overlap that config reload.
wait_until "restored site A through the new proxy" 120 site_serves "$SITE_A" "/" "$SITE_MARKER"
wait_until "restored site A second domain through the new proxy" 120 site_serves "$SITE_A2" "/" "$SITE_MARKER"
wait_until "restored site B maintenance page through the new proxy" 120 maintenance_ok
ok "the restored sites are served through the new proxy"

login_admin

log "capturing and comparing the restored installation"
capture_state "$TMP/after"
python3 "$TMP/verify.py" compare "$TMP/before" "$TMP/after"

log "recovery rehearsal passed in $(( $(date +%s) - START_EPOCH )) seconds"
