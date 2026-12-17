# ZeroStack with an existing Traefik

ZeroStack writes one file per site, `zerostack-<site id>.yml`, plus `zerostack-origin.yml`,
into a directory that Traefik's file provider watches. Files are written atomically; files
without the `zerostack-` prefix are never touched. Traefik keeps handling TLS and ACME.

## 1. Traefik prerequisites

- File provider watching a directory tree, for example in the static configuration:

  ```yaml
  providers:
    file:
      directory: /etc/traefik/dynamic
      watch: true
  ```

  ZeroStack's subdirectory `zerostack/` inside it must be writable by UID 65532:
  `mkdir -p /opt/traefik/dynamic/zerostack && chown 65532:65532 /opt/traefik/dynamic/zerostack`.
- Traefik and ZeroStack share a Docker network (here: `proxy`).
- The panel route is yours to define once (ZeroStack does not manage it), e.g. in
  `/opt/traefik/dynamic/panel.yml`:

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
