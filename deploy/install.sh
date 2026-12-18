#!/usr/bin/env bash
# Installs ZeroStack with a web server of its own on a machine whose ports 80 and 443 are free:
#
#   curl -fsSL https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh \
#     | sudo bash -s -- --domain panel.example.com
#
# It says what it will do and asks first (--yes skips the question). It needs Docker with Compose, never
# installs or changes anything else on the machine, and never touches an installation that exists.
#
#   --domain NAME    address of the panel; its DNS must point to this machine
#   --dir PATH       where the configuration goes (default /opt/zerostack)
#   --version X.Y.Z  version to install (default: the latest release)
#   --ip ADDRESS     public address of this machine (default: found out locally)
#   --source PATH    take the files from a checkout instead of downloading them
#   --yes            do not ask
set -euo pipefail

REPO=badursun/zerostack-hosting-panel
IMAGE_NAME=ghcr.io/badursun/zerostack

say() { printf '%s\n' "$*"; }
die() {
  printf '\nNot installed: %s\n' "$*" >&2
  exit 1
}

port_taken() { # port_taken <port>
  if command -v ss >/dev/null 2>&1; then
    [ -n "$(ss -Hltn "sport = :$1" 2>/dev/null)" ]
  else
    (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null
  fi
}

public_ip() { # the source address of the default route (nothing is sent), unless it is a private one
  local ip
  ip=$(ip -4 route get 203.0.113.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -n 1 || true)
  case "$ip" in
    '' | 10.* | 192.168.* | 127.* | 169.254.* | 172.1[6-9].* | 172.2[0-9].* | 172.3[01].* | 100.6[4-9].* | 100.[7-9][0-9].* | 100.1[01][0-9].* | 100.12[0-7].*) ;;
    *) printf '%s' "$ip" ;;
  esac
}

ask() { # ask <question>; the script itself may be standard input
  local answer=""
  { exec 3<>/dev/tty; } 2>/dev/null || die "there is no terminal to ask on; pass --domain and --yes"
  printf '%s ' "$1" >&3
  read -r answer <&3 || true
  exec 3>&-
  printf '%s' "$answer"
}

main() {
  local domain="" dir=/opt/zerostack version="" ip="" source="" yes="" image tag ref key code
  while [ $# -gt 0 ]; do
    case "$1" in
      --domain | --dir | --version | --ip | --source)
        [ $# -ge 2 ] || die "$1 needs a value"
        case "$1" in
          --domain) domain=$2 ;;
          --dir) dir=$2 ;;
          --version) version=${2#v} ;;
          --ip) ip=$2 ;;
          --source) source=$2 ;;
        esac
        shift 2
        ;;
      --yes) yes=1; shift ;;
      *) die "unknown option $1" ;;
    esac
  done

  command -v docker >/dev/null 2>&1 || die "Docker is missing. See https://docs.docker.com/engine/install/ and start again."
  docker compose version >/dev/null 2>&1 || die "Docker Compose is missing. See https://docs.docker.com/compose/install/ and start again."
  docker info >/dev/null 2>&1 || die "Docker does not answer. Is it running, and may you use it (sudo)?"
  case "$dir" in /*) ;; *) die "--dir must be an absolute path" ;; esac
  [ ! -e "$dir" ] || die "$dir exists already. Nothing was changed there."
  local project=${COMPOSE_PROJECT_NAME:-zerostack}
  if docker volume inspect "${project}_control" >/dev/null 2>&1; then
    die "the data of an earlier installation is still there (Docker volume ${project}_control). It was not touched."
  fi
  local http=${ZEROSTACK_HTTP_PORT:-80} https=${ZEROSTACK_HTTPS_PORT:-443} port
  for port in "$http" "$https"; do
    if port_taken "$port"; then
      die "port $port is in use, so another web server runs here. ZeroStack works behind Caddy and Traefik:
https://github.com/$REPO/tree/main/deploy/compose"
    fi
  done

  [ -n "$domain" ] || domain=$(ask "Address of the panel (for example panel.example.com):")
  domain=$(printf '%s' "$domain" | tr '[:upper:]' '[:lower:]')
  [[ "$domain" =~ ^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$ ]] || die "\"$domain\" is not a domain name"
  [ -z "$version" ] || [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$ ]] || die "\"$version\" is not a version"
  [ -n "$ip" ] || ip=$(public_ip)
  [[ "$ip" =~ ^[0-9a-fA-F.:,]*$ ]] || die "\"$ip\" is not an address"

  tag=${version:-latest}
  ref=main
  [ -z "$version" ] || ref="v$version"
  image=${ZEROSTACK_IMAGE:-$IMAGE_NAME:$tag}

  say ""
  say "ZeroStack will be installed like this:"
  say "  Panel          https://$domain"
  say "  Public address ${ip:-unknown (can be set later in $dir/.env)}"
  say "  Configuration  $dir"
  say "  Containers     $image (panel and sites), caddy:2.10 (web server, ports $http and $https)"
  say "  Data           Docker volumes ${project}_*"
  if command -v getent >/dev/null 2>&1 && ! getent ahosts "$domain" >/dev/null 2>&1; then
    say ""
    say "  Note: $domain has no DNS record yet. The panel opens once it points to this machine."
  fi
  say ""
  if [ -z "$yes" ]; then
    case "$(ask "Install? [y/N]")" in y | Y | yes | YES) ;; *) die "you did not confirm" ;; esac
  fi

  umask 077
  mkdir -p "$dir"
  trap 'rm -rf "$dir"' EXIT # only until the containers start; nothing else was made before
  local file
  for file in compose.yml Caddyfile; do
    if [ -n "$source" ]; then
      cp "$source/deploy/compose/standalone/$file" "$dir/$file"
    else
      curl -fsSL --proto '=https' "https://raw.githubusercontent.com/$REPO/$ref/deploy/compose/standalone/$file" -o "$dir/$file" ||
        die "could not download $file ($ref)"
    fi
  done
  chmod 644 "$dir/Caddyfile" # read by Caddy in its container
  [ -n "${ZEROSTACK_IMAGE:-}" ] || docker pull -q "$image" >/dev/null || die "could not get $image"
  key=$(docker run --rm --network none "$image" admin gen-key) || die "could not create the secret key"
  [ "${#key}" -ge 40 ] || die "could not create the secret key"
  cat >"$dir/.env" <<ENV
# Keep an offline copy of this file: without the secret key, stored passwords and backups cannot be read.
ZEROSTACK_SECRET_KEY=$key
ZEROSTACK_PANEL_HOST=$domain
# Public addresses of this machine, separated by commas; used to tell whether a site's DNS points here.
ZEROSTACK_PUBLIC_IPS=$ip
ZEROSTACK_IMAGE=$image
ZEROSTACK_HTTP_PORT=$http
ZEROSTACK_HTTPS_PORT=$https
ZEROSTACK_CADDY_OPTION=${ZEROSTACK_CADDY_OPTION:-}
# Every other setting: https://github.com/$REPO/blob/main/deploy/CONFIGURATION.md
ENV
  trap - EXIT

  say "Starting…"
  if ! (cd "$dir" && docker compose up -d --wait --wait-timeout 180); then
    say ""
    say "The containers did not become healthy. See what they say with:"
    say "  cd $dir && docker compose logs"
    exit 1
  fi
  code=$(cd "$dir" && docker compose logs --no-log-prefix control 2>/dev/null | sed -n 's/.*"setup_code":"\([^"]*\)".*/\1/p' | tail -n 1)

  say ""
  say "ZeroStack is running."
  say "  1. Point $domain to ${ip:-this machine} (DNS A record), if it does not yet."
  say "  2. Open https://$domain"
  say "  3. Create the administrator with this one-time code: ${code:-see: cd $dir && docker compose logs control}"
  say ""
  say "Keep a copy of $dir/.env in a safe place: backups cannot be read without its secret key."
}

# The whole file must have arrived before anything runs.
main "$@"
