# ZeroStack on a machine of its own

For a server where nothing else listens on ports 80 and 443. ZeroStack brings its own Caddy, which
obtains and renews the certificates. If a web server runs there already, use
[Caddy](../caddy/README.md) or [Traefik](../traefik/README.md) instead.

## Install

You need a Linux server (amd64 or arm64) with [Docker](https://docs.docker.com/engine/install/) and
Compose, and a domain for the panel whose DNS points to the server.

```sh
curl -fsSL https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh \
  | sudo bash -s -- --domain panel.example.com
```

The script shows what it will do and asks before it does anything. It creates `/opt/zerostack` and the
containers, and ends with the address of the panel and a one-time code for the first sign-in. To read it
first, download it, look, and run it:

```sh
curl -fsSLO https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh
less install.sh
sudo bash install.sh --domain panel.example.com
```

`--version 0.1.0` installs a certain version, `--dir` another folder, `--yes` does not ask.

**Keep a copy of `/opt/zerostack/.env` in a safe place.** Without the secret key in it, backups and
stored passwords cannot be read.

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
