<p align="center">
  <img src="assets/brand/cover.webp" alt="ZeroStack: static hosting, simplified. Self-hosted, open source. Beside three stacked blocks the panel with its overview and the list of sites" width="100%">
</p>

<h1 align="center">ZeroStack Hosting Panel</h1>

<p align="center">
  <strong>Lightweight, self-hosted static website hosting panel, built for web agencies</strong><br>
  Deploy, manage and maintain many static websites on your own server, without a traditional hosting stack.<br>
  <em>Static by default. Intelligent on demand.</em>
</p>

<p align="center"><sub>self-hosted · open source · static-first · agency-focused</sub></p>

<p align="center">
  <a href="https://github.com/badursun/zerostack-hosting-panel/actions/workflows/ci.yml"><img alt="CI status on develop" src="https://github.com/badursun/zerostack-hosting-panel/actions/workflows/ci.yml/badge.svg?branch=develop"></a>
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-blue.svg"></a>
  <img alt="Project status: stable" src="https://img.shields.io/badge/status-stable-brightgreen.svg">
</p>

<p align="center"><a href="https://badursun.github.io/zerostack-hosting-panel/"><strong>See the project page</strong></a></p>

<p align="center"><strong>English</strong> · <a href="README.tr.md">Türkçe</a></p>

<p align="center">
  <img src="assets/screenshots/overview-en.webp" alt="ZeroStack admin panel showing the Overview page with site counts, a traffic chart, server load and a side menu with the week's traffic, busiest sites and connected services" width="100%">
</p>
<p align="center"><sub>The ZeroStack panel — Overview with the side menu (sample data).</sub></p>

> [!IMPORTANT]
> `v0.2.2` is the current stable release of ZeroStack. This list says what has been tried outside our own tests and what
> has not, so you can judge it for your own sites.
>
> Tried on a real server or with a real account: installation behind Traefik; signed updates from the panel between
> the release candidates (rc.1 to rc.4), and from `v0.1.0`, and going back to the version before by hand; publishing from Git; writing a
> proxied A record in Cloudflare DNS and checking the Cloudflare edge certificate; contact-form delivery over SMTP and
> the Turnstile check of a visitor; WebP conversion, redirects of the old addresses of a dynamic site and pages in old
> Turkish encodings; a backup to Cloudflare R2 with a single-site restore; and the site agent with Anthropic and OpenAI
> accounts, from the request to the published release.
>
> Not tried yet: a benchmark on an isolated server, so there are no speed or capacity figures; bringing everything back
> from R2 on a clean server; the site agent with OpenCode Go; Resend delivery; creating and installing a Cloudflare origin certificate, purging the
> Cloudflare cache and switching on Under attack mode or bot protection; and installation on a server of its own or
> behind Caddy outside our automated container tests.

## What is ZeroStack?

ZeroStack is a **self-hosted static website hosting panel** for Linux. It publishes, manages and maintains static sites on your own server through the Caddy or Traefik proxy you already run. It is deliberately small: one Go control binary, one read-only static origin and a SQLite file — no PHP, no Node runtime and no database server.

It is not a replacement for every hosting product. It brings together the work that hosting panels, cloud platforms and self-hosted application platforms have in common for static sites — publish files, connect domains, keep sites serving, handle forms and keep backups — and leaves the rest out on purpose.

Agencies are the first audience; freelancers, people generating sites with AI, static-site-generator users and teams moving off legacy Windows hosting are at home too.

## How ZeroStack compares

The table describes the common role of each product and what ZeroStack does for static websites instead. Statements are general: what a product offers depends on its version, plan and setup.

| Product | What it commonly does for static sites | What ZeroStack does | What ZeroStack deliberately leaves out |
|---|---|---|---|
| **cPanel** | Usually the control panel of a traditional hosting stack: web server, PHP, databases, e-mail, FTP and DNS beside the site files. | Publishes static releases behind the Caddy or Traefik you already run and keeps domains, renewals, forms and backups in one small panel. | PHP, databases, mail server, FTP, DNS hosting, resellers and billing. |
| **Plesk** | A general server control panel with a broad hosting toolkit: web server, PHP, databases, mail, DNS, extensions and app installers. | A narrow static-site workflow: ZIP, URL or Git publishing; domains and certificates through the proxy; forms, renewals and backups. | PHP and application runtimes, databases, mail server, DNS hosting, extensions and reseller tools. |
| **Netlify** | A managed cloud platform that builds sites from Git and serves them on its network, with previews, functions and related services. | Self-hosted on your own server; publishes ZIP, URL or Git releases with a signed preview before DNS and rollbacks from the release list. | Managed hosting and global CDN, serverless functions, edge runtimes and cloud build services. |
| **Cloudflare Pages** | Managed static hosting on Cloudflare's network with Git builds, direct uploads and Pages Functions. | A self-hosted static origin behind your Caddy or Traefik; Cloudflare remains optional for DNS, cache and Turnstile. | Managed edge hosting and functions; Cloudflare accounts are not managed beyond an optional API token. |
| **Vercel** | A managed frontend cloud with Git deployments, preview URLs, framework builds and serverless or edge functions. | Plain static files on a server you control, published as atomic releases from a ZIP, URL or Git, with a signed preview link. | Managed cloud hosting and CDN, server-side rendering, serverless and edge runtimes, and framework-specific tooling. |
| **Coolify** | An open-source, self-hosted platform that deploys applications, databases and containers with Docker, usually behind Traefik. | A focused panel and read-only static origin for static sites, using the reverse proxy you already run. | Application runtimes, databases, container orchestration, one-click services and team accounts. |
| **Dokploy** | An open-source, self-hosted platform for deploying applications, databases and services in Docker, with Traefik integration. | A small static-hosting panel for publishing, redirects, old-site encodings, forms, renewals and backups. | Application runtimes, databases, service templates, team accounts and resellers. |

## What people use it for

- **An agency with 40 corporate sites** — Every site sits in one list with its domain, state, health and renewal date. A new site is a ZIP, a URL or a Git repository; changes go out as releases, and the panel keeps routes in your existing proxy.
- **A freelancer who gets a ZIP from a designer** — Create a site, attach the archive, name its domain and publish; there is no PHP or control-panel stack to set up. Redirects, forms and renewal reminders live in the same place, so the site is handed over ready to run.
- **A site generated with AI** — Save the generated HTML, CSS and JavaScript as a ZIP or push them to Git and publish them as a release. Open the signed preview before pointing DNS at the server, edit a file in the browser if needed, and roll back if the result is wrong.
- **An old ASP or IIS site moved to static** — Export the pages to static HTML and upload them as a ZIP. Per-site redirects keep old `.asp` URLs working, legacy character sets (windows-125x, ISO-8859-x, Shift_JIS, GBK and others) show the right letters, and links that differ only in upper and lower case are found and handled as on Windows.
- **An Astro or Hugo site deployed from Git** — Build the site in CI or locally and keep the generated output in a Git repository, branch or folder. Connect GitHub or GitLab and choose that folder; every push publishes its static files as a new release, with earlier releases kept for rollback.
- **A contact form without PHP** — Add one script line and `data-zerostack-form`, or let the panel find broken forms in the pages. Messages are checked, rate-limited and delivered over SMTP or Resend with optional Cloudflare Turnstile; no third-party form service is involved.
- **Expiry reminders for client sites** — Enter each site's opening and expiry dates. You get reminders 30, 7 and 1 day before the date, and a notice once it has passed; the site owner also gets a notice if owner notices are on, within 7 days of the end date. Extending a site by a year is one click.
- **Restoring one site from a backup** — Connect R2 or another S3-compatible bucket, and the daily backup uploads only what changed. Pick a restore point to bring back one site or the whole installation; a wrong secret key stops the restore and explains why before anything is written.

## A look at the panel

The site is [`examples/test-site`](examples/test-site/); the Cloudflare account, certificates and traffic are sample data.

<table>
  <tr>
    <td align="center" width="50%"><img src="assets/screenshots/login-en.webp" alt="ZeroStack sign-in screen with the ZeroStack logo, username and password fields, and a language switch" width="440"><br><sub>Sign in</sub></td>
    <td align="center" width="50%"><img src="assets/screenshots/site-summary-en.webp" alt="Site summary for test-site.example.com showing the site preview, live domain and SSL, Cloudflare, subscription, forms and e-mail, holding page, files, redirects, releases and performance" width="440"><br><sub>Site summary</sub></td>
  </tr>
  <tr>
    <td align="center" width="50%"><img src="assets/screenshots/file-manager-en.webp" alt="File manager listing the folders and files of test-site.example.com, such as assets, img and index.html" width="440"><br><sub>File manager</sub></td>
    <td align="center" width="50%"><img src="assets/screenshots/forms-turnstile-en.webp" alt="Turnstile protection sheet for test-site.example.com previewing a new Cloudflare widget and its domain before and after" width="440"><br><sub>Forms and Turnstile</sub></td>
  </tr>
</table>

## Create and publish a site

Name a site, enter its domain, attach a ZIP archive and publish. ZeroStack validates the archive, publishes it as a new release and serves it from the static origin.

## Try it

Upload [`test-site.zip`](https://github.com/badursun/zerostack-hosting-panel/releases) from release `v0.1.0` or later (source: [`examples/test-site`](examples/test-site/)) to try every feature in one go.

## How it works

```text
Internet ── Caddy / Traefik ──┬── panel.example.com ── zerostack control ── SQLite, backups, mail
                              └── any-site.example ─── zerostack origin  ── read-only site files
```

The **control** process runs the admin panel and writes a publication manifest. The **origin** process only reads that manifest and the site files and answers `GET`/`HEAD`. Public traffic never touches the database or the panel.

## Site agent

Open the agent from any screen of the panel, pick a site, say what should change ("put the new opening hours on the
contact page") and add the files or photos it needs: several at once, dragged in, or from the camera on a phone.

<p align="center">
  <img src="assets/screenshots/agent-en.webp" alt="Site agent sheet beside the panel: a request, the files the agent read and changed, its answer, and the draft with three changed files and the Preview and Publish buttons" width="70%">
  <img src="assets/screenshots/agent-phone-en.webp" alt="The same agent conversation on a phone, with the list of changed files and the Publish button" width="25%">
  <br><sub>The site agent on a desktop and a phone, with a sample conversation</sub>
</p>

- **Only in a draft** — the agent reads and changes the site's files in its own draft, never the live site. It cannot
  reach other sites, settings, passwords or form messages, and it has no shell.
- **You publish** — under the chat you see the changed files, open one read-only and preview the draft on the preview
  host. Nothing goes live until you press **Publish**; if the live site changed meanwhile, publishing refuses instead of
  overwriting it. Every published draft is a normal release you can roll back.
- **Your own provider** — Anthropic (Claude), OpenAI or OpenCode Go with your own API key under Settings → AI; you pick the
  model. Token counts come from the provider; money is shown only when the provider reports it, or as an estimate with
  the date of its prices.
- **Keeps working** — a conversation runs on the server: close the browser and it goes on, open it on another device and
  it is there.

The agent is new in this release. It has been tried with real Anthropic and OpenAI accounts; OpenCode Go is not
confirmed yet.

## AI access, two-factor sign-in, many sites at once

- **AI access (MCP)** — Connect Claude Code, Claude Desktop, Cursor or another MCP client in one click under
  Settings → AI, and paste the line it shows. The client can read your sites and files, change them, publish,
  roll back and suspend or resume sites, as far as the token allows: each token has its rights (read, content, publish,
  suspend and resume), its sites and an expiry, and can be revoked at once. Every change is a normal release you can roll back,
  every call is in the audit log, and with *Confirm before publishing* what the client would publish waits for you in the panel.
  Deleting sites, settings, passwords and form messages are out of its reach. Clients that only start a local program
  use the small `zerostack-mcp` program from the release.
- **Two-factor sign-in** — Codes from an authenticator app, with ten one-time recovery codes; off until you turn it on.
- **Many sites at once** — Drop several ZIPs on **New site** in the panel, or let `zerostack admin import-sites` create a
  site from every ZIP of a folder. The separate site
  export tool (`tools/siteexport`) turns an old site into such a ZIP, with the redirects from its old addresses,
  `page.asp?id=7` style included.
- **Keep your key safe** — The panel asks you to keep a copy of the secret key, `zerostack admin rotate-key` changes it,
  and `zerostack restore --sites-only` brings the sites back from a backup even when the key is lost.

## What is in the v0.1 scope

The first stable release, `v0.1.0`, includes:

- **Publish from a ZIP, URL or Git** — by hand or on every push; validated archives (Zip Slip, zip bombs, unsafe files), staged atomic releases, a browser file manager and code editor.
- **Fast static HTML hosting** — precompressed Brotli and Gzip, strong ETags, `304` responses, Range support, safe cache headers and immutable fingerprinted assets; the origin keeps serving if the panel is down.
- **Caddy and Traefik hosting integration** — routes domains through the Caddy Admin API or Traefik file provider without touching other applications' routes; DNS/TLS state is shown in the panel.
- **Contact forms that send e-mail** — add one script line and one attribute, or let the panel find the broken forms of a site and connect them. Messages go to the owner of the site through your SMTP or Resend account; what cannot be delivered is kept and sent again. Signed one-time tokens, a trap field, limits per visitor and site, quarantine instead of silent loss, and optional Cloudflare Turnstile.
- **Made for old sites** — per-site 301/308 rules such as `/about.asp` → `/about.html` or `/news.asp?id=7` → `/news-7.html`, links that differ only in upper and lower case as Windows servers accept them, and pages in windows-125x, ISO-8859-x, Shift_JIS, GBK and other encodings with the right letters.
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
| P6 | E-mail and renewal reminders | ✅ Done (v0.1.0) |
| P7 | Backup and restore | ✅ Done (v0.1.0) |
| P8 | Performance analysis and optimization | ✅ Done (v0.1.0) |
| P9 | Build pipeline and in-app updates | ✅ Done (v0.1.0) |
| P10 | Hardening, documentation and `v0.1.0` release | ✅ Done (v0.1.0) |
| P11 | Cloudflare integration | ✅ Done (v0.1.0) |
| P12 | Contact forms by e-mail, notices to site owners | ✅ Done (v0.1.0) |
| P13 | Help for moving old sites, health of all sites, dashboard | ✅ Done (v0.1.0) |
| P14 | Simpler panel, AI access (MCP), site agent, two-factor sign-in, key safety, bulk import, security hardening | ✅ Done, in the next release |
| Next | Benchmark on an isolated server, recovery from R2 on a clean server | ⬜ Planned |

## Install

On a Linux server with Docker, this installs the latest stable release:

```sh
curl -fsSL https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh \
  | sudo bash
```

The installer never chooses a pre-release by itself. To try one, name its version:

```sh
curl -fsSL https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh \
  | sudo bash -s -- --version X.Y.Z-rc.N
```

The installer downloads the compose files and image from the chosen GitHub release, checks every file against that release's `SHA256SUMS` and pulls the image by the digest in `IMAGE_DIGEST`. Optional independent check: `gh attestation verify zerostack_linux_amd64 --repo badursun/zerostack-hosting-panel` for the binary and `docker buildx imagetools inspect ghcr.io/badursun/zerostack@sha256:<digest> --format '{{ json .Provenance.SLSA }}'` for the image.

When Traefik or Caddy already runs there in Docker, the installer recognises it and sets ZeroStack up beside it without changing its configuration or restarting it; other web servers it only reports. `--check` shows what it found and would do, and changes nothing. Otherwise it shows that first and asks. Details and the steps by hand: [a server of its own](deploy/compose/standalone/README.md) · behind an existing [Caddy](deploy/compose/caddy/README.md) or [Traefik](deploy/compose/traefik/README.md) · [without Docker](deploy/systemd/README.md).

Updates, backups, a lost server, a forgotten password: [Running ZeroStack](deploy/OPERATIONS.md). Something looks wrong: [Troubleshooting](deploy/TROUBLESHOOTING.md). All settings: [CONFIGURATION.md](deploy/CONFIGURATION.md).

## FAQ

### Is ZeroStack ready for production?

`v0.2.2` is the current stable release: you can use it for your own static websites, with its limits in mind. It has one administrator account and no customer accounts. It is a young project that has run on few real servers; the list at the top of this page says what has not been tried yet. Until `v1.0.0`, only the latest release receives security fixes, so keep it up to date, and connect a backup before you rely on it. In this release, publish only site content and Git repositories prepared by people you trust; additional limits for untrusted content will arrive in later releases. More: [Running ZeroStack](deploy/OPERATIONS.md) and [SECURITY.md](SECURITY.md).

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
