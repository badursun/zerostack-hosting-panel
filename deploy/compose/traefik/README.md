# ZeroStack with an existing Traefik

ZeroStack writes one file per site, `zerostack-<site id>.yml`, plus `zerostack-origin.yml`,
into a directory that Traefik's file provider watches. Files are written atomically; files
without the `zerostack-` prefix are never touched. Traefik keeps handling TLS and ACME.

To remove ZeroStack, stop `control`, run
`docker compose run --rm --no-deps control admin remove-routes` (it lists and asks first; add
`--yes` for scripts), then `docker compose down`. It removes only `zero-panel.yml` and ZeroStack's
`zerostack-*.yml` files after checking their contents; see
[Removing ZeroStack](../../OPERATIONS.md#removing-zerostack).

## Automatic setup with Docker

When Traefik runs in Docker and holds ports 80/443, `deploy/install.sh` can do this setup for
you. It reads Traefik's static configuration (arguments, environment and the mounted config
file found in Traefik's own search order: `/etc/traefik`, `$XDG_CONFIG_HOME`,
`$HOME/.config` and the container working directory, as `traefik.toml`, `traefik.yaml` or
`traefik.yml`) without changing or restarting it: the file provider directory and `watch`, the HTTPS entry
point, the certificate resolver (empty when certificates come from files), the shared network
and the Traefik container name for `ZEROSTACK_TRUSTED_PROXIES` (the name is resolved
periodically, so a restarted proxy with a new address stays trusted; the rest of the network is
not trusted). Then it shows what it found and what it will
do, creates `/opt/zerostack`, writes its own panel route file `zero-panel.yml` (a name that
does not start with `zerostack-`) and starts ZeroStack beside Traefik.

```sh
sudo bash deploy/install.sh --domain panel.example.com --check   # findings and plan only
sudo bash deploy/install.sh --domain panel.example.com
```

If detection is ambiguous, the installer asks; pass `--proxy traefik`, `--network NAME`,
`--dynamic-dir /host/path`, `--entrypoint NAME`, `--cert-resolver NAME` (empty for none) or
`--preview-host NAME` to give a value yourself (`--yes` never asks and fails with the missing
flag instead). If no static configuration file is found in the container, it does not ask you
to change or restart Traefik: it names the flags to pass (`--dynamic-dir`, `--entrypoint`) and
suggests host candidates from Traefik's bind mounts. When Traefik's file provider uses a single `filename:` instead of a `directory:`,
or `watch: false`, the installer explains the exact static-configuration lines to change and
stops before changing anything. The dynamic directory must be writable by UID 65532; if it is
not, the plan shows its current owner, group and mode and the owner-only `chown 65532` of the
directory (never of the files inside it; the group stays and its members keep access, and the
installer warns if a non-root owner or a POSIX ACL could lose access). The original owner, group
and mode are saved in `/opt/zerostack/traefik-dir-owner` and the removal guide restores them; with
`--yes` the installer stops and prints the needed command instead. A host rule for the panel's
address that exists already, in a file or in the labels of a container, also stops it.

## 1. Traefik prerequisites

- File provider watching the directory ZeroStack writes into, for example in the static
  configuration:

  ```yaml
  providers:
    file:
      directory: /etc/traefik/dynamic
      watch: true
  ```

  That directory must be writable by UID 65532 (the control container user), for example
  `mkdir -p /opt/traefik/dynamic && chown 65532 /opt/traefik/dynamic` (owner only keeps the
  group). ZeroStack
  writes only `zerostack-*.yml` files directly into it and never touches files without
  that prefix. Point `directory` at this exact folder: Traefik's file provider watches new
  files created directly in the configured directory, not in subdirectories below it.
- Traefik and ZeroStack share a Docker network (here: `proxy`). ZeroStack's containers
  (`zerostack-control-1` and `zerostack-origin-1` with the default project) are reachable on the shared
  network as `zerostack-control` and `zerostack-origin`, so they do not clash with another project's
  `control` or `origin` container.
- The panel route is yours to define once (ZeroStack does not manage it), e.g. in
  `/opt/traefik/dynamic/zero-panel.yml` in the same watched directory (files without the
  `zerostack-` prefix are left alone):

  ```yaml
  http:
    routers:
      zero-panel:
        rule: Host(`panel.example.com`)
        entryPoints: [websecure]
        service: zero-panel
        tls: {certResolver: le}
    services:
      zero-panel:
        loadBalancer:
          servers: [{url: "http://zerostack-control:8080"}]
  ```

  The panel route file must not start with `zerostack-`: ZeroStack manages that prefix
  (`zerostack-site-<site id>.yml`, `zerostack-origin.yml`, and certificates) and removes
  files there that it does not own.

## 2. Start ZeroStack

```sh
cp .env.example .env      # fill in the values
docker compose up -d
docker compose logs control | grep setup_code
```

Point each site's DNS to this server. With an ACME resolver Traefik requests the certificate
on the first request; the panel reports the state it actually observes.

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

ZeroStack also writes a `zerostack-forms-<site id>` router and `zerostack-forms` service for `/_zerostack/*` on each site
domain, pointing at the forms listener in the control container (`ZEROSTACK_FORMS_UPSTREAM`, set in `compose.yml` to
`http://zerostack-control:8082`). The panel and preview hosts have no forms path.
