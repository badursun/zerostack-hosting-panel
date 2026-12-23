# ZeroStack on a machine of its own

For a server where nothing else listens on ports 80 and 443. ZeroStack brings its own Caddy, which
obtains and renews the certificates. If a web server runs there already, use
[Caddy](../caddy/README.md) or [Traefik](../traefik/README.md) instead.

## Install

You need a Linux server (amd64 or arm64) with [Docker](https://docs.docker.com/engine/install/),
Compose and `python3` (used by the installer), and a domain for the panel whose DNS points to the
server.

```sh
curl -fsSL https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh \
  | sudo bash
```

The script first shows everything it needs (Docker, Compose, Python 3, room on the disk, the image, a web
server) and what of it is missing, before it asks anything. Then it asks for the addresses of the panel and of
the previews and looks at their DNS, says where the certificate will come from, shows the plan and asks once
more before it does anything. To answer in the command: `sudo bash -s -- --domain panel.example.com`, with `--yes` for no
questions at all. It creates `/opt/zerostack` and the
containers, and ends with the address of the panel and a one-time code for the first sign-in. If ports
80/443 are already held by a Docker-based Traefik or Caddy, the same command detects it and offers to
set ZeroStack up beside it without touching or restarting that proxy; other web servers (nginx, Apache,
host Caddy/Traefik) are recognised and reported with a clear message. To read it first, download it,
look, and run it:

```sh
curl -fsSLO https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh
less install.sh
sudo bash install.sh --domain panel.example.com
```

A server has one ZeroStack; one panel manages all sites. The installer stops when it finds another one, running or
stopped, and says where it is.

`--version 0.1.0` installs a certain version, `--dir` another folder, `--yes` does not ask, and
`--check` only prints the findings and plan without changing anything. For an existing Docker proxy
use `--proxy traefik|caddy`, `--network NAME`, `--dynamic-dir PATH`, `--entrypoint NAME`,
`--cert-resolver NAME` and `--preview-host NAME` (or `off`) to supply values yourself. With `--yes` the
installer never asks and stops with the missing flag instead.

The preview host defaults to a name one level below the panel address's DNS zone (found from DNS
NS/SOA records): `panel-preview.example.com` for `panel.example.com`, `p.example.com` at the zone apex
`example.com`, or `panel-preview.example.com.tr` for `panel.example.com.tr`. Change it with
`--preview-host` or turn previews off. If the zone cannot be found, the installer keeps
`p.<panel address>` and warns; pass `--preview-host NAME` one level below the zone.

**Keep a copy of `/opt/zerostack/.env` in a safe place.** Without the secret key in it, stored
secrets and the database backup cannot be read.

## By hand

```sh
mkdir -p /opt/zerostack && cd /opt/zerostack
# put compose.yml and Caddyfile from this folder here
cat > .env <<ENV
ZEROSTACK_PANEL_HOST=panel.example.com
ZEROSTACK_PUBLIC_IPS=203.0.113.10
ZEROSTACK_SECRET_KEY=$(docker run --rm ghcr.io/badursun/zerostack:latest admin gen-key)
ENV
chmod 600 .env
docker compose up -d
docker compose logs control | grep setup_code
```

## Later

Updates, backups and recovery: [Running ZeroStack](../../OPERATIONS.md).

- **Settings:** `.env`, then `docker compose up -d`. All of them: [CONFIGURATION.md](../../CONFIGURATION.md).
- **Another panel address:** Caddy keeps its running configuration, so remove that once:
  `docker compose run --rm caddy rm -f /config/caddy/autosave.json && docker compose up -d --force-recreate`.
  ZeroStack puts the sites' routes back when it starts.
- **Stop:** `docker compose down` keeps all data. The data is in the Docker volumes `zerostack_*`.

ZeroStack routes `/_zerostack/*` on each site domain to the forms listener in the `control` container through its own Caddy
(`ZEROSTACK_FORMS_UPSTREAM`, set in `compose.yml` to `http://control:8082`); the panel host has no forms path.
