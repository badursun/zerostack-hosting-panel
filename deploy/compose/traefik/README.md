# ZeroStack with an existing Traefik

ZeroStack writes one file per site, `zerostack-<site id>.yml`, plus `zerostack-origin.yml`,
into a directory that Traefik's file provider watches. Files are written atomically; files
without the `zerostack-` prefix are never touched. Traefik keeps handling TLS and ACME.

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
  `mkdir -p /opt/traefik/dynamic && chown 65532:65532 /opt/traefik/dynamic`. ZeroStack
  writes only `zerostack-*.yml` files directly into it and never touches files without
  that prefix. Point `directory` at this exact folder: Traefik's file provider watches new
  files created directly in the configured directory, not in subdirectories below it.
- Traefik and ZeroStack share a Docker network (here: `proxy`).
- The panel route is yours to define once (ZeroStack does not manage it), e.g. in
  `/opt/traefik/dynamic/panel.yml` in the same watched directory (files without the
  `zerostack-` prefix are left alone):

  ```yaml
  http:
    routers:
      zerostack-panel:
        rule: Host(`panel.example.com`)
        entryPoints: [websecure]
        service: zerostack-panel
        tls: {certResolver: le}
    services:
      zerostack-panel:
        loadBalancer:
          servers: [{url: "http://control:8080"}]
  ```

## 2. Start ZeroStack

```sh
cp .env.example .env      # fill in the values
docker compose up -d
docker compose logs control | grep setup_code
```

Point each site's DNS to this server. With an ACME resolver Traefik requests the certificate
on the first request; the panel reports the state it actually observes.

## Previews

Sites can be checked before their DNS points here on the preview host `p.<panel host>`
(for example `p.panel.example.com`; change with `ZEROSTACK_PREVIEW_HOST`, or `off`). Point
that name to this server too; ZeroStack adds its proxy route and the proxy obtains the
certificate. The panel's "Preview" button opens a signed link valid for one hour; nothing is
served on the preview host without it.

## Git deploys

Push webhooks are delivered to `https://<panel host>/hooks/git/<site id>`, so the panel host
must be reachable from GitHub/GitLab for automatic deploys. Manual "Deploy now" only needs
outgoing HTTPS (or SSH, port 22, for private repositories).
