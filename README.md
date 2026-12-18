<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/logo-dark.svg">
    <img src="assets/brand/logo-light.svg" alt="ZeroStack" width="420">
  </picture>
</p>

<h1 align="center">ZeroStack Hosting Panel</h1>

<p align="center">
  <strong>A lightweight, self-hosted control panel for static websites.</strong><br>
  One Go binary · one SQLite file · your existing Caddy or Traefik · no PHP, no Node, no database server.
</p>

<p align="center">
  <a href="https://github.com/badursun/zerostack-hosting-panel/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/badursun/zerostack-hosting-panel/actions/workflows/ci.yml/badge.svg?branch=develop"></a>
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-blue.svg"></a>
  <img alt="Status: pre-alpha" src="https://img.shields.io/badge/status-pre--alpha-orange.svg">
</p>

**New site → name → domain → expiry date → ZIP → live.** ZeroStack Hosting Panel publishes plain
HTML/CSS/JavaScript websites in seconds and then serves them for years with minimum maintenance.
It was born from moving legacy Classic ASP / IIS websites, exported to static HTML, off Windows
servers — and it fits any agency, freelancer or team that hosts many small static sites.

> [!IMPORTANT]
> ZeroStack is **under active development and not usable yet**. Star or watch the repository to
> follow progress; the first release will be `v0.1.0`.

## Why ZeroStack?

Classic hosting panels (cPanel, Plesk, DirectAdmin…) are built for dynamic sites and carry PHP,
MySQL, mail and FTP servers you don't need for static websites. Static hosting platforms are
great but put your sites on someone else's infrastructure. ZeroStack sits in between: a small,
secure, self-hosted **static site hosting panel** for your own Linux server.

## Features (planned for v0.1)

- **Publish from a ZIP** — validated (Zip Slip, zip bombs, unsafe files), staged and published
  atomically. Replace a whole site or edit single files in the browser with a code editor.
- **Publish from Git** — GitHub, GitLab or any Git address, by hand or on every push; earlier releases
  can be brought back.
- **Previews** — look at a site through a signed link before its DNS points to the server.
- **Fast static origin** — one Go server for all sites: precompressed Brotli and Gzip, strong
  ETags, `304 Not Modified`, Range requests, safe cache headers, fingerprinted assets cached
  immutably. Keeps serving when the panel is down.
- **Caddy and Traefik integration** — routes your domains through the reverse proxy you already
  run (Caddy Admin API or Traefik file provider), never touching other applications' routes.
  Automatic HTTPS stays with your proxy; ZeroStack reports the real DNS/TLS state.
- **Cloudflare (optional)** — DNS records with a before/after view, origin certificates, cache and protection.
- **Faster pages** — finds broken links and heavy files, converts images to WebP after showing the plan,
  and has a load test.
- **Legacy URL redirects** — per-site 301 rules such as `/about.asp` → `/about.html`.
- **Suspend and resume** — a real `503 Service Unavailable` page, no files deleted.
- **Hosting renewal tracking** — expiry dates, one-click "extend 1 year", 30/7/1-day e-mail
  reminders via SMTP and/or Resend with fallback. Sites are never suspended automatically.
- **Backups to S3-compatible storage** — Cloudflare R2, MinIO, AWS S3: daily incremental,
  one independent ZIP per site, three restore points, per-site restore, disaster recovery command.
- **In-app updates** — signed releases, changelog in the panel, automatic rollback.
- **Multi-language** — panel, e-mails and public pages; English and Turkish first.
- **Secure by default** — single admin, Argon2id, CSRF and host checks, panel isolated from
  hosted sites, read-only non-root origin, encrypted secrets.

## How it works

```text
Internet ── Caddy / Traefik ──┬── panel.example.com ── zerostack control ── SQLite, backups, mail
                              └── any-site.example ─── zerostack origin  ── read-only site files
```

The **control** process runs the admin panel and writes a publication manifest. The **origin**
process only reads that manifest and the site files and answers `GET`/`HEAD`. Public traffic
never touches the database or the panel.

## Install

> Available with the first release, `v0.1.0`. There is nothing to download yet.

On a Linux server with Docker:

```sh
curl -fsSL https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh \
  | sudo bash -s -- --domain panel.example.com
```

It shows what it will do and asks first. On a server whose ports 80 and 443 are free it brings
its own Caddy. If they are already held by a Docker-based Traefik or Caddy, the installer detects
it, shows a plan and sets ZeroStack up beside it without touching or restarting the running proxy
(add `--check` to print the findings and plan only; `--proxy`, `--network`, `--dynamic-dir`,
`--entrypoint`, `--cert-resolver` and `--preview-host` supply values by hand). Other web servers
(nginx, Apache, host Caddy/Traefik) are recognised and reported with a message; they are not
configured automatically in this release. Details and the steps by hand:
[a server of its own](deploy/compose/standalone/README.md) · behind an existing
[Caddy](deploy/compose/caddy/README.md) or [Traefik](deploy/compose/traefik/README.md) ·
[without Docker](deploy/systemd/README.md).

Updates, backups, a lost server, a forgotten password: [Running ZeroStack](deploy/OPERATIONS.md). All settings:
[CONFIGURATION.md](deploy/CONFIGURATION.md).

## Roadmap

| Phase | Scope |
|---|---|
| P0 | Foundation: binary, web app skeleton, CI |
| P1 | Static origin server |
| P2 | Control plane core and security |
| P3 | Site lifecycle (ZIP publish, files, redirects, suspend, expiry) |
| P4 | Caddy and Traefik providers |
| P5 | Admin panel UI |
| P6 | E-mail and renewal reminders |
| P7 | Backup and restore |
| P8 | Performance analysis and optimization |
| P9 | Build pipeline and in-app updates |
| P10 | Hardening, documentation, `v0.1.0` |

## Not in scope

No CMS or page builder, no server-side code (PHP, ASP, Node, CGI), no site databases, no
FTP/SFTP, no mail server, no customer accounts, billing or multi-tenancy, no build step for Git
deploys. ZeroStack stays small on purpose.

## Contributing

Issues and pull requests are welcome — please read [CONTRIBUTING.md](CONTRIBUTING.md) first.
Translations are especially appreciated once the panel lands.

## Security

Please report vulnerabilities privately, see [SECURITY.md](SECURITY.md).

## License

[GNU Affero General Public License v3.0](LICENSE). You may use, modify and self-host ZeroStack
freely; if you offer a modified version as a network service, you must publish your changes.
