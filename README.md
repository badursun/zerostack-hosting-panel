<p align="center">
  <img src="assets/brand/cover.webp" alt="ZeroStack: static hosting, simplified. Self-hosted, open source. Beside three stacked blocks the panel with its overview and the list of sites" width="100%">
</p>

<h1 align="center">ZeroStack Hosting Panel</h1>

<p align="center">
  <strong>Self-hosted static website hosting with a lightweight, open-source hosting control panel.</strong><br>
  One Go binary · one SQLite file · your existing Caddy or Traefik · no PHP, no Node, no database server.
</p>

<p align="center">
  <a href="https://github.com/badursun/zerostack-hosting-panel/actions/workflows/ci.yml"><img alt="CI status on develop" src="https://github.com/badursun/zerostack-hosting-panel/actions/workflows/ci.yml/badge.svg?branch=develop"></a>
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-blue.svg"></a>
  <img alt="Project status: release candidate" src="https://img.shields.io/badge/status-release--candidate-orange.svg">
</p>

<p align="center"><strong>English</strong> · <a href="README.tr.md">Türkçe</a></p>

<p align="center">
  <img src="assets/screenshots/overview-en.webp" alt="ZeroStack admin panel showing the Overview page with site counts, a traffic chart, server load and a side menu with the week's traffic, busiest sites and connected services" width="100%">
</p>
<p align="center"><sub>The ZeroStack panel — Overview with the side menu (sample data).</sub></p>

> [!IMPORTANT]
> ZeroStack is a release candidate ahead of `v0.1.0`: the `v0.1.0` release candidate is published and being tried on a
> real server. It is not ready for production use yet; the first stable release will be `v0.1.0`, and the screenshots
> here show the current build.
>
> Tried against real services so far: contact-form delivery over SMTP, a Cloudflare API token and Turnstile widget
> set-up, and a backup to Cloudflare R2 with a single-site restore. Delivery through Resend, Cloudflare DNS and
> certificate changes, and Turnstile visitor checks and switch-off have not been tried yet. Real-server installation and
> the published release pipeline are being tried with this release candidate.

## What is ZeroStack?

ZeroStack is a **self-hosted static website hosting** platform and **static site hosting panel** for Linux. It is an **open-source hosting control panel** that stays a **lightweight hosting panel**: publish a ZIP of HTML, CSS and JavaScript, connect a domain, and serve it through the Caddy or Traefik server you already run. It is a focused **cPanel alternative for static websites** — no PHP, no Node runtime, no database server, just a small Go control service, a read-only static origin and a SQLite file.

It solves four everyday problems for people who host static sites on their own server:

- **Contact forms on static sites** — a static page cannot send e-mail, so the form is the first thing that breaks when a site moves. ZeroStack delivers the messages itself: no PHP script, no third-party form service.
- **Moving legacy sites off Windows/IIS** — export Classic ASP pages to static HTML, keep old `.asp` URLs working with per-site redirects, and retire the old server.
- **Hosting many small sites without a full hosting stack** — agencies, freelancers and teams get one place for publishing, file edits, renewals, suspend/resume and backups without maintaining PHP, MySQL, mail and FTP services.
- **Keeping static hosting simple and self-hosted** — **Caddy and Traefik hosting** stays with your existing proxy; ZeroStack routes only the domains you give it, never other routes, and reports the real DNS/TLS state in the panel.

**Who it is for:** agencies, freelancers, small teams and self-hosters running a Linux server with Caddy or Traefik who manage static HTML sites. It is **not** for dynamic applications, server-side code, databases, e-mail hosting, customer accounts or resellers.

## A look at the panel

<table>
  <tr>
    <td align="center" width="50%"><img src="assets/screenshots/login-en.webp" alt="ZeroStack sign-in screen with the ZeroStack logo, username and password fields, and a language switch" width="440"><br><sub>Sign in</sub></td>
    <td align="center" width="50%"><img src="assets/screenshots/site-summary-en.webp" alt="Site summary for acme.example.com showing the site preview, live domain and SSL, Cloudflare, subscription, forms and e-mail, holding page, files, redirects, releases and performance" width="440"><br><sub>Site summary</sub></td>
  </tr>
  <tr>
    <td align="center" width="50%"><img src="assets/screenshots/file-manager-en.webp" alt="File manager listing the css, images and js folders plus about.html and index.html for acme.example.com" width="440"><br><sub>File manager</sub></td>
    <td align="center" width="50%"><img src="assets/screenshots/forms-turnstile-en.webp" alt="Turnstile protection sheet for acme.example.com previewing a new Cloudflare widget and its domain before and after" width="440"><br><sub>Forms and Turnstile</sub></td>
  </tr>
</table>

## Create and publish a site

Name a site, enter its domain, attach a ZIP archive and publish. ZeroStack validates the archive, publishes it as a new release and serves it from the static origin.

## How it works

```text
Internet ── Caddy / Traefik ──┬── panel.example.com ── zerostack control ── SQLite, backups, mail
                              └── any-site.example ─── zerostack origin  ── read-only site files
```

The **control** process runs the admin panel and writes a publication manifest. The **origin** process only reads that manifest and the site files and answers `GET`/`HEAD`. Public traffic never touches the database or the panel.

## How it compares

ZeroStack is deliberately narrow. cPanel and Plesk are mature general-purpose hosting panels with broad feature sets and ecosystems; traditional shared hosting bundles a provider-managed stack. The table compares the typical model of each option — exact features depend on versions, plans and configuration.

| | ZeroStack | cPanel | Plesk | Traditional shared hosting |
|---|---|---|---|---|
| Best fit | Many static HTML/CSS/JS sites on your own Linux server | Dynamic sites needing PHP, databases, mail and DNS | Dynamic sites and WordPress with a broad hosting toolkit | Hands-off hosting on a provider-managed account |
| Where it runs | Your server; separate control and read-only static origin processes | Your server or a hosting provider | Your server, VPS or provider | Provider infrastructure |
| Runtime footprint | One Go control binary, one Go origin, SQLite; no PHP/Node runtime or database server | Web server, PHP, MySQL/MariaDB, mail, FTP and related services | Web server, PHP, databases, mail, DNS and extensions | Provider-managed stack, often PHP/MySQL |
| Static HTML hosting | Built-in static origin with Brotli/Gzip, ETag/304, Range and cache headers | Depends on web server setup, extensions or a CDN | Depends on web server setup, extensions or a CDN | Varies by plan and provider |
| Caddy and Traefik hosting | Uses the Caddy Admin API or Traefik file provider you already run | Usually manages its own web server instead | Usually manages its own web server instead | Managed by the provider |
| Admin model | Single administrator; no customers, billing or resellers | Multi-user, resellers and billing integrations | Multi-user, resellers and billing integrations | One customer account per plan; provider portal |
| Source and license | Open source under AGPL-3.0 | Commercial/proprietary, varies by edition | Commercial/proprietary, varies by edition | Proprietary provider service |

## What is in the v0.1 scope

The first stable release will be `v0.1.0`; its scope includes:

- **Publish from a ZIP, URL or Git** — by hand or on every push; validated archives (Zip Slip, zip bombs, unsafe files), staged atomic releases, a browser file manager and code editor.
- **Fast static HTML hosting** — precompressed Brotli and Gzip, strong ETags, `304` responses, Range support, safe cache headers and immutable fingerprinted assets; the origin keeps serving if the panel is down.
- **Caddy and Traefik hosting integration** — routes domains through the Caddy Admin API or Traefik file provider without touching other applications' routes; DNS/TLS state is shown in the panel.
- **Contact forms that send e-mail** — add one script line and one attribute, or let the panel find the broken forms of a site and connect them. Messages go to the owner of the site through your SMTP or Resend account; what cannot be delivered is kept and sent again. Signed one-time tokens, a trap field, limits per visitor and site, quarantine instead of silent loss, and optional Cloudflare Turnstile.
- **Made for old sites** — per-site 301/308 rules such as `/about.asp` → `/about.html`, links that differ only in upper and lower case as Windows servers accept them, and pages in windows-125x, ISO-8859-x, Shift_JIS, GBK and other encodings with the right letters.
- **An overview first** — sites and subscriptions, requests and data of 24 hours, 7 and 30 days, the load of the server, what ends next and what needs a look. Only sums are counted, never a visitor's address or the pages they open.
- **Suspend, resume and maintenance** — a real `503 Service Unavailable` with a page of your own: plain, with your logo or with your contact details. Maintenance can end by itself at a time you choose, even while the panel is down; files are kept.
- **Hosting renewal tracking** — expiry dates, one-click "extend 1 year", and 30/7/1-day reminders through SMTP and/or Resend with fallback, for you and, if you want, for the owner of the site; sites are never suspended automatically.
- **Backups to S3-compatible storage** — Cloudflare R2, MinIO or AWS S3; incremental per-site archives, restore points, per-site restore and a disaster-recovery command.
- **Two tabs, no lost edits** — Multi-field saves are versioned: when another tab or window changed the same settings or list,
  the panel shows what changed and keeps what you typed, with *Load the newer version* or *Keep my changes*. An editor draft
  survives a session that ends elsewhere.
- **Previews** — look at a site through a signed link before its DNS points to the server; the default preview host sits one level below the panel's DNS zone so wildcard certificates cover it.
- **Faster pages** — finds broken links and heavy files, converts images to WebP and serves smaller HTML, CSS and JavaScript after showing the plan, and has a load test.
- **Cloudflare (optional)** — DNS records with a before/after view, origin certificates, cache and protection.
- **In-app updates** — signed releases with their changes in the panel; a version that does not work is taken back by itself.
- **When the disk fills** — Uploads, edits and publications stop with one clear message that says to free space instead of a
  generic error, and partial temporary files are removed. Signing in, deleting a suspended site and background cleanup
  keep working through a small reserved space so you can free room.
- **Clean removal** — `zerostack admin remove-routes` lists and removes only ZeroStack's own routes and certificates from an
  existing Traefik or Caddy (stop control first); the removal guide covers standalone, Traefik and Caddy installations and
  restoring a changed Traefik directory's ownership.
- **Multi-language** — English and Turkish first for the panel, e-mails and public pages.
- **Small security surface** — single admin, Argon2id password hashing, CSRF and host checks, the panel isolated from hosted sites, a read-only non-root origin and encrypted secrets.
- **Keyboard and screen readers** — Every page and sheet works with the keyboard alone: visible focus, focus returns to the
  opener when a sheet closes, labelled controls and landmarks, screen-reader summaries for the side-menu traffic and server
  charts, WCAG AA contrast in every theme, light/dark, high-contrast and colour-blind-safe mode, the system's reduced-motion
  preference, 200% zoom and 44px touch targets on touch devices.

## Roadmap

| Phase | Scope | Status |
|---|---|---|
| P0 | Foundation: binary, web app skeleton, CI | ✅ Done |
| P1 | Static origin server | ✅ Done |
| P2 | Control plane core and security | ✅ Done |
| P3 | Site lifecycle (ZIP publish, files, redirects, suspend, expiry) | ✅ Done |
| P4 | Caddy and Traefik providers | ✅ Done |
| P5 | Admin panel UI | ✅ Done |
| P6 | E-mail and renewal reminders | 🚧 In progress |
| P7 | Backup and restore | 🚧 In progress |
| P8 | Performance analysis and optimization | 🚧 In progress |
| P9 | Build pipeline and in-app updates | 🚧 In progress |
| P10 | Hardening, documentation and `v0.1.0` release | ⬜ Planned |
| P11 | Cloudflare integration | 🚧 In progress |
| P12 | Contact forms by e-mail, notices to site owners | 🚧 In progress |
| P13 | Help for moving old sites, health of all sites, dashboard | 🚧 In progress |

## Install

The installer takes only the latest stable release by default; the first stable release will be `v0.1.0`. Until then, install the current release candidate by naming its version:

On a Linux server with Docker:

```sh
curl -fsSL https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh \
  | sudo bash -s -- --version 0.1.0-rc.3
```

The installer downloads the compose files and image from the chosen GitHub release, checks every file against that release's `SHA256SUMS` and pulls the image by the digest in `IMAGE_DIGEST`. Optional independent check: `gh attestation verify zerostack_linux_amd64 --repo badursun/zerostack-hosting-panel` for the binary and `docker buildx imagetools inspect ghcr.io/badursun/zerostack@sha256:<digest> --format '{{ json .Provenance.SLSA }}'` for the image.

When Traefik or Caddy already runs there in Docker, the installer recognises it and sets ZeroStack up beside it without changing its configuration or restarting it; other web servers it only reports. `--check` shows what it found and would do, and changes nothing. Otherwise it shows that first and asks. Details and the steps by hand: [a server of its own](deploy/compose/standalone/README.md) · behind an existing [Caddy](deploy/compose/caddy/README.md) or [Traefik](deploy/compose/traefik/README.md) · [without Docker](deploy/systemd/README.md).

Updates, backups, a lost server, a forgotten password: [Running ZeroStack](deploy/OPERATIONS.md). All settings: [CONFIGURATION.md](deploy/CONFIGURATION.md).

## FAQ

### Is ZeroStack ready for production?

No — ZeroStack is not ready for production use yet. It is a release candidate ahead of `v0.1.0`: the release candidate is published and being tried on a real server, but the stable `v0.1.0` release has not been published yet. The screenshots and feature list describe the current build and v0.1 scope. Star or watch the repository to follow progress. In this release, publish only site content and Git repositories prepared by people you trust; additional limits for untrusted content will arrive in later releases.

### Do contact forms work on a static site?

That is what ZeroStack's form delivery is for. The page stays plain HTML; the form posts to your own server, which checks the message and e-mails it to the owner of the site. Nothing runs inside the site and no outside form service sees the messages.

### Is ZeroStack a cPanel alternative?

For static websites, yes — it is a focused **cPanel alternative for static websites**. If you need PHP, MySQL, mailboxes, DNS hosting, resellers or billing, use cPanel, Plesk or a traditional hosting panel; those features are intentionally out of scope.

### Does ZeroStack support PHP, databases or Node.js?

No. It is built for static HTML hosting: plain HTML, CSS and JavaScript files. There is no PHP/ASP/CGI execution, no site database server, no Node runtime in production and no FTP/SFTP.

### How does Caddy and Traefik hosting work?

ZeroStack uses the reverse proxy you already run — the Caddy Admin API or the Traefik file provider — to route your domains. It does not replace your proxy or modify unrelated routes. Automatic HTTPS stays with Caddy or Traefik; ZeroStack reads the real DNS/TLS state and shows it in the panel.

### Is ZeroStack open source and self-hosted?

Yes. ZeroStack is open source under AGPL-3.0 and runs on your own Linux server with Docker or a binary. The control service and the static origin are separate Go processes; state lives in a SQLite file and a content directory, with no vendor-hosted dependency.

### Who is ZeroStack for?

Agencies, freelancers, small teams and self-hosters managing many small static sites on a Linux server with Caddy or Traefik. It is especially useful when moving legacy Classic ASP/IIS sites exported to static HTML.

### How is ZeroStack different from static hosting platforms?

Managed static hosting platforms run your sites on their infrastructure. ZeroStack is self-hosted: you keep the server, domains, TLS proxy and data, while getting a small admin panel and a static origin built for that job. It is the middle ground between a general-purpose hosting panel and a managed static platform.

### Which languages are supported?

English and Turkish are the first supported languages for the panel, e-mails and public pages. The locale files are part of the public repository.

## Not in scope

No CMS or page builder, no server-side code (PHP, ASP, Node, CGI), no site databases, no FTP/SFTP, no mail server, no customer accounts, billing or multi-tenancy. ZeroStack stays small on purpose.

## Contributing

Issues and pull requests are welcome — please read [CONTRIBUTING.md](CONTRIBUTING.md) first. Translations are welcome too; the project uses locale files for the panel and server messages.

## Security

Please report vulnerabilities privately, see [SECURITY.md](SECURITY.md).

## License

[GNU Affero General Public License v3.0](LICENSE). You may use, modify and self-host ZeroStack freely; if you offer a modified version as a network service, you must publish your changes.
