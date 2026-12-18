# ZeroStack with an existing Caddy

ZeroStack adds one route per site to your running Caddy through its Admin API. Routes carry
the ID `zerostack-site-<site id>`; ZeroStack never reads, replaces or reloads anything else.
Caddy obtains and renews certificates as usual.

## 1. Caddy prerequisites

- Caddy and ZeroStack share a Docker network (here: `proxy`, created with
  `docker network create proxy`).
- The Admin API listens on that network and accepts the host name ZeroStack uses. In a
  Caddyfile:

  ```caddyfile
  {
      admin 0.0.0.0:2019 {
          origins caddy:2019
      }
  }

  panel.example.com {
      reverse_proxy control:8080
  }
  ```

  Never publish port 2019 to the internet: anyone reaching the Admin API controls Caddy.
- Run Caddy with `--resume` (or keep autosave on) so routes survive a Caddy restart.
  ZeroStack also re-applies its routes every 10 minutes and at startup.
- The HTTP server that listens on `:443` is called `srv0` when Caddy is configured from a
  Caddyfile; set `ZEROSTACK_CADDY_SERVER` if yours differs (`curl caddy:2019/config/apps/http/servers`).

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

Sites can be checked before their DNS points here on the preview host `p.<panel host>`
(for example `p.panel.example.com`; change with `ZEROSTACK_PREVIEW_HOST`, or `off`). Point
that name to this server too; ZeroStack adds its proxy route and the proxy obtains the
certificate. The panel's "Preview" button opens a signed link valid for one hour; nothing is
served on the preview host without it.

## Git deploys

Push webhooks are delivered to `https://<panel host>/hooks/git/<site id>`, so the panel host
must be reachable from GitHub/GitLab for automatic deploys. Manual "Deploy now" only needs
outgoing HTTPS (or SSH, port 22, for private repositories).
