# ZeroStack with an existing Caddy

ZeroStack adds one route per site to your running Caddy through its Admin API. Routes carry
the ID `zerostack-site-<site id>`; ZeroStack never reads, replaces or reloads anything else.
Caddy obtains and renews certificates as usual.

To remove ZeroStack, stop `control`, run
`docker compose run --rm --no-deps control admin remove-routes` (it lists and asks first; add
`--yes` for scripts), then `docker compose down`. It removes only routes `zero-panel` and
`zerostack-site-*` and certificates `zerostack-cert-*` through the Admin API; remove the panel
block from your Caddyfile if you added one. See
[Removing ZeroStack](../../OPERATIONS.md#removing-zerostack).

## Automatic setup with Docker

When Caddy runs in Docker and holds ports 80/443, `deploy/install.sh` can do this setup for
you. Caddy's Admin API must be reachable only on a dedicated internal Docker network that
Caddy and ZeroStack's control container share, never on the shared `proxy` network. The
installer checks both, finds the HTTP server name (`srv0`), the shared network and the Caddy
container name for `ZEROSTACK_TRUSTED_PROXIES` (the name is resolved periodically, so a
restarted proxy with a new address stays trusted; the rest of the network is not trusted),
and shows what it found and what it will do before changing anything. On approval it adds the
panel route (`@id: zero-panel`, pointing at `zerostack-control:8080`) through the Admin API
without changing the Caddyfile or restarting Caddy, then creates `/opt/zerostack` and starts
ZeroStack. If the Admin API is reachable on the shared network or not yet reachable on the
internal network, it prints the exact network commands and `admin` block for the Caddyfile
and says Caddy must be restarted; nothing is installed in that case.

```sh
sudo bash deploy/install.sh --domain panel.example.com --check   # findings and plan only
sudo bash deploy/install.sh --domain panel.example.com
```

Pass `--proxy caddy`, `--network NAME`, `--preview-host NAME` (or `off`) when detection needs
a choice; `--yes` never asks and fails clearly if a value is missing.

**Afterwards add the panel to your Caddyfile.** Caddy forgets what its Admin API was told when the
Caddyfile is loaded again. The installer ends with the lines:

```
panel.example.com {
	reverse_proxy zerostack-control:8080
}
```

The sites' routes come back by themselves.

## 1. Caddy prerequisites

- Caddy and ZeroStack share a Docker network for site traffic (here: `proxy`, created with
  `docker network create proxy`). ZeroStack's containers (`zerostack-control-1` and
  `zerostack-origin-1` with the default project) are reachable on the shared network as
  `zerostack-control` and `zerostack-origin`, so they do not clash with another project's
  `control` or `origin` container.
- Caddy's Admin API listens only on a separate **internal** network that only Caddy and
  ZeroStack's control container join. Create the network once and add it **permanently to
  Caddy's own Compose file** (keeping Caddy's existing networks); `docker network connect`
  alone is temporary and is lost when Caddy is recreated by an image update or compose up.

  ```sh
  docker network create --internal zerostack-caddy-admin
  ```

  ```yaml
  services:
    caddy:
      networks:
        zerostack-caddy-admin:
          aliases: [caddy-admin]
  networks:
    zerostack-caddy-admin:
      external: true
  ```

  For a Caddy started with `docker run`, keep its existing network and add the internal one
  with its own alias every time it starts (or in its service definition):
  `--network proxy --network name=zerostack-caddy-admin,alias=caddy-admin`. `--network-alias`
  alone applies to the first network and can expose the admin API on `proxy`.

  In the Caddyfile point the admin address at that network alias, never `0.0.0.0`:

  ```caddyfile
  {
      admin caddy-admin:2019 {
          origins caddy-admin:2019
      }
  }

  panel.example.com {
      reverse_proxy zerostack-control:8080
  }
  ```

  Never publish port 2019 or expose the Admin API on the shared network: anyone reaching it
  controls Caddy. Set `ZEROSTACK_CADDY_ADMIN_NETWORK` if the internal network has another name
  (default `zerostack-caddy-admin`) and `ZEROSTACK_CADDY_ADMIN` if the alias differs (default
  `http://caddy-admin:2019`).
- Run Caddy with `--resume` (or keep autosave on) so routes survive a Caddy restart.
  ZeroStack also re-applies its routes every 10 minutes and at startup.
- The HTTP server that listens on `:443` is called `srv0` when Caddy is configured from a
  Caddyfile; set `ZEROSTACK_CADDY_SERVER` if yours differs. Inspect it from the internal
  network, e.g. `docker run --rm --network zerostack-caddy-admin --entrypoint /usr/bin/curl
  caddy:2.10 -s http://caddy-admin:2019/config/apps/http/servers`.

## 2. Start ZeroStack

```sh
cp .env.example .env      # fill in the values
docker compose up -d
docker compose logs control | grep setup_code   # one-time code for the first sign-in
```

Open `https://panel.example.com`, create the administrator with the setup code, and publish
the first site. Point the site's DNS A/AAAA records to this server; the panel shows
"Waiting for DNS", "Waiting for certificate" and "Live" from what it actually observes.

## Previews

The preview host defaults to a name one level below the panel host's DNS zone, found from
DNS NS/SOA records: `panel.example.com` (zone `example.com`) becomes
`panel-preview.example.com`; a panel at the zone apex `example.com` becomes `p.example.com`;
`panel.example.com.tr` (zone `example.com.tr`) becomes `panel-preview.example.com.tr`.
Change it with `ZEROSTACK_PREVIEW_HOST`, or `off`; an explicit value is used as given. Point
that name to this server too; ZeroStack adds its proxy route and the proxy obtains the
certificate. The panel's "Preview" button opens a signed link valid for one hour; nothing is
served on the preview host without it.

When the DNS zone cannot be found, the default stays `p.<panel host>` and the installer warns:
that name may be below the zone by more than one level, which Cloudflare's free universal
certificate (one level) does not cover. Pass a name one level below the zone with
`--preview-host NAME` (or `ZEROSTACK_PREVIEW_HOST`), or turn previews off (`--preview-host off`).

## Git deploys

Push webhooks are delivered to `https://<panel host>/hooks/git/<site id>`, so the panel host
must be reachable from GitHub/GitLab for automatic deploys. Manual "Deploy now" only needs
outgoing HTTPS (or SSH, port 22, for private repositories).

ZeroStack also routes `/_zerostack/*` on each site domain to the forms listener in the control container
(`ZEROSTACK_FORMS_UPSTREAM`, set in `compose.yml` to `http://zerostack-control:8082`) and leaves the panel and preview hosts
without that path.
