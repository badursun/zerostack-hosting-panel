# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Changed

- **Addresses without `.html`** — a site answers `/about` with `about.html` (200, no redirect) when there is no file `/about`; `/about/` still shows `about/index.html`. Exported sites keep their friendly addresses. Site analysis no longer reports such links as missing, and warns when an address has both `about.html` and `about/index.html`.
- **siteexport keeps addresses** — static-looking addresses are saved under their own names (`/a.htm`, `/about`, `/about/`) with no redirect. Dynamic pages (`.asp`, `.php` … or a query) get clean addresses from their titles (`/haber.asp?id=7` → `/haber/fair-days/`, list pages `/urun/kat-5/sayfa-2/`), and the old address gets a 301. Links, canonical and `og:url` use the new address. New `-url-map` to choose addresses, `-keep-dynamic` for the old names, and a `urls.csv` address table next to the report.

### Fixed

- **Shared links to old addresses** — a redirect rule for an address with a query (`/haber.asp?id=7`) also answers when the link carries tracking parameters (`utm_*`, `fbclid`, `gclid`). It was a 404 before.

## [0.2.2] - 2026-12-25

Small fixes after v0.2.1, and a troubleshooting guide.

### Added

- **www with one switch** — a new site on an apex domain such as `example.com` also answers `www.example.com`, as a domain that forwards visitors to the main address (301); the switch is on by default and can be turned off. A `www` name typed next to its apex defaults to forwarding, a subdomain gets no switch, a site that has no `www` yet shows an "Also answer www" button, and the Cloudflare DNS fix lists both names.
- **Troubleshooting guide** — [deploy/TROUBLESHOOTING.md](deploy/TROUBLESHOOTING.md) ([Türkçe](deploy/TROUBLESHOOTING.tr.md)): what you see, why it happens and what to do, symptom by symptom.

### Changed

- **No image warning after an in-app update** — Settings > Update no longer shows the image version or asks for an image update. Admin and recovery commands hand over to the installed release from v0.1.0-rc.4 on, so an older image needs no action; `/api/update` still reports `image_version`.

### Fixed

- Site analysis reported `url(%23id)` inside a CSS data: URI (an embedded SVG filter, for example) as a link to a missing file. A quoted `url(…)` is now read up to its own closing quote, and an encoded fragment (`%23…`) is ignored like `#…`.
- The DNS step of a new site lists the `www` record too, when the www switch is on.
- The www switch is honoured even when Create is pressed early, before the form has settled.

### Development

- The full browser test suite in CI runs in parallel shards (8m25s → 5m06s).

## [0.2.1] - 2026-12-25

A small release of fixes from the first days of v0.2.0 on a live panel.

### Changed

- **Site agent without a provider** — when no AI provider is set up, the agent sheet says so up front, with a "Go to AI settings" button, instead of offering a session that cannot run. Earlier sessions stay readable and their drafts can still be published; a provider added meanwhile shows when the sheet opens again.
- **One account per AI provider** — the add picker shows a provider that is already added as added, and the server refuses a second one of the same kind (`agent.provider_exists`); another key goes into the provider's own entry. With every provider added, Add provider is off and a line says why. Installations that already have two of one kind keep both.
- **Release notes** — the update page shows a short summary of the notes, and "What changes" opens them in full in a sheet. "What's new" is a sheet as well, and after an update it opens by itself, because closing the update sheet loads the new version's panel. Headings lose their brackets and indented items show as a nested list.
- **The reminder to copy the secret key** can be closed for good; it stays closed on every device. Settings → Security keeps the key's information and the confirmation.
- **Notifications** now appear at the top of the screen, right below the top bar or a sheet's header, clear of its close button. They let clicks and taps through to what is underneath; only their close button takes the pointer.
- **Dashboard server card** shows when its last values were taken.
- **Saved keys** — the placeholder of a saved key is shorter ("••••123 · saved") so it fits on phones; a line under the empty field says that typing a new value replaces it.

### Fixed

- The overview showed a full processor right after the panel restarted: the first load sample now covers a real interval.
- Picking a provider in a new agent session right after opening Settings → AI left a blank page.
- A second MCP connection on the same day failed because the default name already existed; the dated name now gets a number ("Claude, 25 Dec (2)").
- AI providers: a vendor added meanwhile in another window is refreshed and marked as added after the refusal, and choosing another vendor clears the error.
- The MCP client tabs stay on one line on phones and scroll sideways.
- Select fields start their text at the left; the model price line wraps instead of being cut off; an empty agent session list no longer draws a double line; audit details of an agent turn show readable labels.

### Development

- CI runs only the browser tests a pull request to develop needs, runs integration and install in parallel parts (skipped for screen-only changes), and `make clean-local` removes local build and test leftovers.

## [0.2.0] - 2026-12-24

v0.2.0 brings AI to the panel in two ways that share one set of rules: a site agent you talk to in the panel, and access for AI clients such as Claude Code over MCP. It also makes the panel calmer, adds two-factor sign-in, safer handling of the secret key and many sites at once, and hardens previews, forms, sign-in, Git and backups.

### Added

- **Site agent** — change a site in plain words from any screen. The agent button opens a sheet: pick a site, a provider and a model, say what should change, and add files or photos (several at once, dragged in, or from the camera and gallery on a phone).
  - The agent works only in its own **draft** of that one site, never on the live site, other sites, settings or secrets. It reads, searches and changes files (a small change in a large page replaces just that text), places the files you gave it and makes photos smaller to a longest side, with their width and height for the page.
  - Under the chat you see the changed files, open one read-only, **preview** the draft on the preview host and **publish** it yourself; the agent never publishes. If the live site changed meanwhile, publishing refuses and offers to update the draft from the live site: the draft's changes carry over, and files both changed are named. Every publish is a normal release that can be rolled back.
  - A conversation runs on the server: it goes on when the browser closes, another device follows it live, Stop keeps what already came, and a server restart marks it interrupted instead of running it again. A turn stops after 50 model calls, 30 minutes or a repeated step.
  - Tokens are shown as the provider reports them; money only when the provider reports it, or as an estimate marked as such. Tried with real Anthropic and OpenAI accounts; OpenCode Go is not confirmed yet.
- **AI providers** — Settings → AI lists the providers like the mail services: Anthropic (Claude), OpenAI and OpenCode Go, each with its own API key (stored encrypted and covered by `rotate-key`), a connection test, the models the provider lists with their prices (from the provider, estimated with a date, your own, or none), and optional daily limits in tokens or money that stop further model calls for the day. The sheet shows today's use against the limits. No model is chosen for you; the panel remembers your last choice.
- **AI access (MCP)** — AI clients such as Claude Code, Claude Desktop or Cursor can work with the panel over the Model Context Protocol (`POST /mcp` on the panel host). Settings → AI connects a client in one click and shows the line to paste for each client.
  - Tokens have rights (read, content, publish, suspend and resume), an optional site list and an expiry, and can be revoked at once.
  - Clients can read sites, files, releases, jobs and reports; write and publish files; replace a site from a ZIP, a URL or Git; set redirects and the holding page; roll back; purge the Cloudflare cache; start analysis and optimization; and suspend or resume a site. Deleting sites, settings, credentials and form messages are not reachable, and an MCP token never reaches an agent's draft.
  - Every change is a normal release that names the token and can be rolled back; every call is in the audit log. With "Confirm before publishing", what a client would publish waits until you publish it in the panel.
- **MCP for clients that start a local program** — `zerostack mcp --url … --token-file …` and the small `zerostack-mcp` program (macOS, Windows and Linux, in every release) connect such a client to the panel with the same token and rights.
- **What's new after an update** — after every update the panel shows once, after sign-in, a short list of what the new version brings, with a link to the full change log. Versions skipped in between are shown together; "Got it" is stored on the server. A new installation shows nothing.
- **Many sites at once** — several ZIPs dropped on **New site** become one site each, with name and domain filled in from the export's site.json or the file name, taken and repeated domains marked, and the redirects published with the site. `zerostack admin import-sites <folder>` does the same from a folder on the server (control stopped). The separate site export tool (`tools/siteexport`) turns an old site into a ZIP with a manifest of its name, domain and redirects from the old addresses.
- **Redirects for old addresses with a query** — a rule's old address can carry a query (`/news.asp?id=7`); it matches that query, with its parameters in any order.
- **Two-factor sign-in** — the administrator can turn on codes from an authenticator app (TOTP) in Settings → Security, with ten one-time recovery codes; `zerostack admin disable-2fa` turns it off from the server if the phone is lost.
- **Changing the secret key** — `zerostack admin rotate-key` re-encrypts every stored secret and the form messages under a new `ZEROSTACK_SECRET_KEY` (control stopped; `--dry-run` first; an interrupted run is finished by running it again).
- **A copy of the key** — the first steps after setup and Settings → Security ask you to keep a copy of the secret key and show its ID; the overview reminds you until you confirm it. Secrets saved under a key that is no longer in use are listed and can be entered again.
- **Sites back without the key** — `zerostack restore --sites-only` brings the sites of a restore point (files, names, domains, dates, redirects) into a new installation when the old key is lost.
- **Security recommendations** — the installer ends with a short "To keep this server safe" list that only names what applies (firewall and open ports, SSH password sign-in, two-factor sign-in, backups, the update check); it reads and changes nothing. The panel's first steps add a skippable two-factor step and list updates and the firewall.

### Changed

- **Simpler panel** — one neutral palette and one accent colour for the main action of a screen; status as a small dot and a word; tools of a site in a plain two-column list with one live value each; fewer boxes. Every function stays.
- **Audit log** — a compact table with readable action names, showing the site agent (with its site) or the MCP client (with its token's name) that acted; the details of an entry open in a sheet.
- **Turkish texts** — the panel, the e-mails, the README, the guides and the project page use the same word for the same thing, and words that were translated too literally are gone. A test keeps the shared word list, and another fails on Turkish texts left in English.
- **Project page** — `site/` holds the public page of ZeroStack in English and Turkish, with an architecture page and the planned stages marked as planned.

### Security

- **Previews** — previewed sites cannot install service workers on the preview host; a new preview starts without what the previous site left in the browser's storage; preview links open once and are valid for two minutes; preview, thumbnail, draft and cookie tokens are signed for their own purpose. The default preview host is never derived from a public suffix.
- **Contact forms** — limits per IPv6 network, a deadline for message bodies and body places per site; a used form token stays used in every spelling; posts the browser marks as coming from another site are refused. Deleting a site removes its form messages and Turnstile secret at once; the last part of the day's form mails is kept for quiet sites.
- **Sign-in** — failed sign-ins are also counted per address range, while an address that signed in recently is not locked out by its neighbours.
- **Git** — deploys clone in a separate process with memory, disk and transfer limits, for HTTPS and SSH; webhooks have places per site and a deadline.
- **Backups** — the database copy and the audit archives use a key for each purpose bound to the file's name, and an older-format file is refused where the bound one was written; storage listings have size, time and count limits; a restore point named far in the future no longer decides the next one; reused site archives are checked against their checksum every week.
- **Uploads and mail** — every entry of an uploaded ZIP, folders included, is counted before it is opened; an SMTP server's reply is limited in length.

### Fixed

- **Previews** — opening a preview no longer clears the browser's cache (which made it wait several seconds), and two preview links asked for in the same second both open.
- **Cloudflare zones** — listing an account's zones no longer stops at a short check's time limit, asks for the pages together and no longer remembers a timeout as a failure.
- **Turkish screens** — the repository list said "Private" and "Public" in English.

## [0.1.0] - 2026-12-23

The first stable release; it includes everything from the release candidates since `v0.1.0-rc.1`, and the changes listed here.

### Added

- **Example test site** — `examples/test-site/` is a small fictional static site with nested pages, a custom 404 page, fingerprinted and plain assets, a working contact form and a broken one, legacy redirect traces, non-UTF-8 Turkish pages, SEO files and credited photos; every release adds `test-site.zip` to its assets and checksums so the panel can be tried end to end in one upload.

### Fixed

- **Turkish panel** — a working domain is shown as "Hazır"; the site summary no longer shows "Yayında" twice, once for the site and once for its domain.

## [0.1.0-rc.4] - 2026-12-23

### Security

- **Sign-in and contact form limits** — contact forms refuse a message visibly when they cannot store it and show a clear localized message saying it was not sent; when quarantine storage is full it keeps a sender's only waiting message and only makes room from senders with more than one queued message. Sign-in attempts reserve their limit before checking a password, distributed failures slow unknown networks instead of locking the administrator out, a password reset clears throttling, and repeated denied sign-ins and webhooks are recorded as summarized counts per target, result and address.
- **Panel links and mail batches** — a combined form e-mail rejected by the mail service is retried one message at a time so one refused message does not hold back the others; panel links encode the site identifier and reject a site answer for a different site; authenticated panel API requests refuse cross-site or same-site browser fetch metadata.

### Fixed

- **Hardening** — tighter retry bounds, resource limits and input validation across background jobs, Git sources, database restore, the installer and Caddy setup.
- **Git sources** — repositories that name an excessive number of tree entries are refused before checkout, a single folder's entries are bounded, and tree validation stops when the job is cancelled.
- **Site analysis** — analysis runs in an isolated worker process and lists files it could not read as skipped in the report while the rest of the site is still measured.
- **Content processing** — minification and image conversion run in isolated child processes with memory, stack and time limits. A page, code file or image that hits a limit is skipped with its own reason instead of affecting the panel or other sites; minify worker failures no longer report a syntax error. JPEG colour range is preserved across conversion; PNG images above the lossless budget are left untouched and reported as too large. Update previews no longer wait for an image conversion, and a site with many image folders keeps all referenced images.
- **Control memory limit** — the supplied Compose files and the systemd control unit now cap control (including its content workers) at 1 GiB. Existing Docker installations should copy the updated Compose file or apply the 1 GiB limit to their control service before updating; origin is unchanged.
- **Existing Docker Caddy installations** must add a dedicated internal network (external in Caddy's own Compose file, alias `caddy-admin`) and move the Caddy admin address to `caddy-admin:2019` before updating; `docker network connect` alone does not survive Caddy being recreated. See `deploy/compose/caddy/README.md`.

## [0.1.0-rc.3] - 2026-12-22

### Fixed

- **Backup health before the first backup** — a newly connected backup storage no longer reports *Backup is older than 2 days* before any backup has run. The storage gets 48 hours for its first backup; after that the reason is *No backup yet*, with the daily backup time and *Back up now* under *Settings > Backups*.
- **Update notes since the installed version** — *Changes* shows only the changelog sections for versions newer than the running one. `release.json` carries the sections after the oldest direct-update version, so skipped releases are not lost.
- **Fixed update channels and manual rollback** — signed release descriptions are published to fixed `channel-stable` and `channel-prerelease` locations; the panel tells a channel with no release yet apart from an unreachable server, reports a channel being replaced as transient, and retries on the next check. Installations running rc.2 or older still read `releases/latest/download`; to update one to a pre-release directly, set `ZEROSTACK_UPDATE_URL=https://github.com/badursun/zerostack-hosting-panel/releases/download/channel-prerelease` for that update. After updating, delete that line from `.env` and recreate control (`docker compose up -d --force-recreate control`); the new version recognizes a URL that already ends with a channel, does not append the channel twice and logs a warning instead (or reinstall the new release). `zerostack admin rollback` refuses while control runs, records the rollback in the audit log, and offers the rolled-back release again; stop control and origin, run the rollback, then start them again with `docker compose up -d`.
- **Admin commands use the installed release** — `admin` subcommands and `restore` from an older image hand over to the newest healthy installed release (verified against its signed install record) before touching state. Rollback and restore also refuse a fresh database activity lease as well as the data-directory lock. In-app updated installations show the older image version in Settings > Update; the image-mode update command in the panel and `deploy/OPERATIONS.md` now give the digest-pinned image update steps. Images older than this release do not know the guard, so update the image before running their admin commands.

## [0.1.0-rc.2] - 2026-12-22

### Added

- **Installation and removal** — `deploy/install.sh` sets ZeroStack up with its own Caddy on a free server or beside an
  existing Docker Traefik or Caddy without changing its configuration or restarting it; other web servers are
  only reported. It shows
  what it found and will do (`--check` changes nothing), asks before changing anything, refuses a second ZeroStack and
  says where the first one is, detects ports held by silent listeners, takes its compose files and image from the
  selected GitHub release, verifies the release's `SHA256SUMS`, pulls the image by digest (`IMAGE_DIGEST`) and
  continues an unfinished installation when run again. When it changes a Traefik dynamic
  directory's owner it saves the original values for the removal guide. `zerostack admin remove-routes` lists and
  removes only ZeroStack's own routes and certificates from an existing Traefik or Caddy; the removal guide covers
  standalone, Traefik and Caddy installations.
- **In-app updates** — daily and on-demand check of signed releases (pre-release setting,
  `ZEROSTACK_UPDATE_MODE=in-app|image|off`, `ZEROSTACK_UPDATE_URL`), release notes in a safe Markdown subset,
  password re-entry, pre-update snapshot, trial version with a health gate and automatic rollback, the Update screen
  with live progress and the image-mode pull command, and `zerostack admin rollback [--restore-database]` for a manual
  rollback without the panel.
- **Sites and publishing** — create and replace sites from a ZIP, a URL or Git; archive validation (traversal, absolute
  paths, symlinks, special files, zip bombs, lying headers, duplicates, case conflicts, sizes, unusable names with `?`
  or `#`, `index.html` requirement) and a report of skipped files; GitHub/GitLab accounts, deploy keys and push
  webhooks for deployments; a release catalog with one-click rollback; atomic generations, startup recovery and
  garbage collection; parallel durable publishing with progress through `X-Progress-Id` and `GET /api/progress/{id}`,
  shown in the panel while publishing. Closing the new-site sheet during a publish asks first; cancelling aborts before
  commit, removes partial content and leaves no site, while a commit already started is still reported once its progress
  stops (if the server has not answered after ten seconds, the panel says the result is not clear yet and checks again
  until it can report the outcome); retrying creates one site. An upload over the limit names the file size and the
  limit, and the new-site, replace and file-upload forms refuse it before sending.
- **Files, domains and old sites** — browser file manager and Monaco code editor with conflict handling; per-site
  301/308 redirects with loop detection; domains and SSL in one sheet (main domain, aliases, certificates, checks);
  subscription sheet with extend, suspend and delete; pages in windows-125x, ISO-8859-x, Shift_JIS, GBK and other
  encodings served with the right letters and editable in their own encoding; links and rules that differ only in
  upper and lower case resolved as Windows servers do and listed in the analysis; domain checks keep their result on
  screen, retry a temporary DNS lookup failure by themselves and say so, and `ZEROSTACK_DNS_SERVER` lets them use a
  specific DNS server.
- **Fast static hosting** — the read-only non-root origin keeps serving if the panel is down: precompressed Brotli and
  Gzip, per-representation ETags, `304` without touching the disk, Range on identity, safe cache headers, immutable
  fingerprinted assets, custom `/404.html`, trailing-slash handling and localized public error pages. The preview host
  defaults one level below the panel's DNS zone (from NS/SOA records) and previews use signed one-hour links that work
  before DNS points at the server.
- **Caddy and Traefik integration** — routes managed through the Caddy Admin API or Traefik file provider without
  touching other applications' routes, reconciled on changes, startup and every ten minutes; observed DNS/TLS state
  and a private probe confirming each site through the proxy; Compose examples for Caddy, Traefik and standalone
  installations with real Caddy and Traefik integration tests in CI.
- **Overview and health** — an overview as the first page: sites and subscriptions, traffic for 24 hours, 7 and 30 days,
  server load, what ends next and what needs a look, with only sums counted and never visitor addresses or pages. The
  side menu shows the week hour by hour (aligned to local time, including half-hour time zones), the busiest sites and
  whether Cloudflare, backup storage and e-mail work. A health strip shows how many sites are fine and how many need a
  look with a sign and one short reason each; "Check now" checks domains and an optional daily e-mail lists sites that
  got worse. Site changes refresh the overview and health counts at once.
- **Contact forms** — forms receive messages in the panel's own encrypted database, one script line and
  `data-zerostack-form` or the panel finding broken forms of a site; one-time tokens, a trap field, per-visitor and
  per-site limits and quarantine instead of silent loss; reading, sending, deleting and test messages; plain-text
  visitor content in the e-mail; helper scripts, connection guides in `deploy/guides` (English and Turkish) and
  Caddy/Traefik routing of only `/_zerostack/*` with `ZEROSTACK_FORMS_UPSTREAM` override.
- **Mail, reminders and notices** — SMTP and Resend providers in one ordered list with fallback, test e-mail and log
  (a failed test says in plain language what went wrong and what to check, with sanitized technical details folded
  away);
  renewal reminders 30, 7 and 1 day before a site's end date and once after it, optional daily digest, catch-up and
  safe retry/fallback rules that never blindly resend an uncertain message; notices to a site's owner from the site's
  name with the customer's contact details; a shared responsive light/dark e-mail layout with an embedded inline
  ZeroStack logo (no remote images), owner notices keeping unbranded copy; quarantine report and daily health e-mail
  on the same layout; mail log with filters and retention.
- **Cloudflare (optional)** — one or more scoped API tokens, stored encrypted and sent only to `api.cloudflare.com`
  (Turnstile secret and visitor checks go to `challenges.cloudflare.com`); per-site status (zone match, proxy, SSL mode with a Flexible warning), hostname-only cache purge with optional
  automatic purge after publications; DNS records previewed before/after and applied only after confirmation, with a
  "Fix in Cloudflare" flow; origin certificates created for proxied domains and served by Caddy/Traefik; Under attack
  mode for a site's hosts and bot protection with impact preview; Cloudflare Turnstile setup for contact forms, also
  for domains not at Cloudflare, with retry-safe widget creation, preview/apply progress and an Account policy for
  Turnstile; the token guide follows Cloudflare's form with Zone and Account policies and names what each permission
  is for. A domain behind Cloudflare's proxy is checked at Cloudflare's edge as a visitor sees it: a valid edge
  certificate shows it as ready through Cloudflare, a missing or mismatched origin certificate is an informational
  note (SSL mode Full works; Full strict needs an origin certificate; Flexible should not be used), and a rejected
  edge handshake or uncovered certificate is a clear error; names more than one level below their zone also say
  that the free certificate covers one level only, with the preview suggestion (for example
  `name-preview.example.com`) or turning preview off. The installer, panel defaults and panel checks share the same
  preview-host rule, taking the zone from connected Cloudflare accounts or DNS.
- **Backups and restore** — daily backups to private Cloudflare R2, MinIO or other S3-compatible storage with three
  restore points, only changed sites uploaded, per-site and whole-installation restore from the panel or
  `zerostack restore --snapshot latest`; storage can be connected in the panel (the connection test writes no local
  file) or by the environment; restores with a wrong `ZEROSTACK_SECRET_KEY` explain what to do and write nothing.
- **Audit log and mail log** — audit log with URL-backed filters, keyset paging, readable action names and targets, an
  entry for every change, retention of 30/90/180/365 days (or environment override) with an impact preview and
  optional encrypted JSONL.gz archives verified before deletion; its own page for the e-mail log with filters and
  retention.
- **Performance tools** — per-site analysis with a map of files, heavy pages, missing references and unused files;
  Optimize and WebP conversions planned before anything changes with before/after results and unchanged originals;
  HTML/CSS/JS minification that leaves syntax errors, integrity-checked, over-5-MB or non-shrinking files alone
  (turning it off shows an error and allows retry if the fresh plan cannot be read); a
  bounded local load test; and a `make bench` harness that appends measured results to `docs/benchmarks.md`.
- **Panel experience** — collapsible side menu with account menu, language, theme and sign out; stacked URL-addressed
  sheets whose back strip and browser Back close one level at a time; searchable, filterable, paged lists; shared
  Radix Select and DayPicker pickers (no native select or date fields); themes with miniature previews, six accent
  colours, high contrast and colour-blind-safe status colours; 44px touch targets on touch screens, 16px inputs, a
  phone-safe editor toolbar and contained overscroll; confirmation dialogs with typed names; toasts; a logo and icons
  across the panel and sign-in page, and screenshots in the README; first-steps onboarding for e-mail, Cloudflare and
  backups
  that can be reopened later, saving the panel language as the public-page and e-mail language on first setup.
- **Two tabs, no lost edits** — multi-field saves are versioned: when another tab or window changed the same settings
  or list, the panel shows what changed and keeps what was typed, with *Load the newer version* or *Keep my changes*.
  An editor draft survives a session that ends elsewhere.
- **Keyboard, screen readers and contrast** — every page and sheet works with the keyboard alone: visible focus,
  focus returns to the opener when a sheet closes (with a fallback when it is gone), Escape closes one level at a
  time, labelled controls and landmarks, `aria-current` on the active navigation item, screen-reader descriptions
  for the side-menu traffic and server charts and the Sites attention badge, and 44px touch targets on touch screens
  only. Text and primary-button states meet WCAG AA in every theme, light/dark, high contrast and colour-blind-safe
  mode, kept by a token-level contrast test; reduced-motion requests from the operating system stop animation cleanly; and long names,
  domains, messages, hints, select labels and copied code stay inside their cards and sheets, including at 200% zoom.
- **Connection and service guidance** — English and Turkish guides in `deploy/guides` for contact forms, Resend, SMTP,
  Cloudflare API tokens and R2 backups, with the panel linking to the relevant guide from the related forms.
- **Operations on a full disk and during restarts** — when the server disk is full, uploads, edits, publications, WebP
  and minify jobs, Git/URL imports and database writes answer with one clear `disk_full` message that says to free
  space, and partial temporary files are removed. Signing in, deleting a suspended site and cleanup jobs keep working
  through a reserved space sized from the current manifest; interrupted jobs are requeued without double runs,
  temporary files are cleaned under a lock, and read-only pages keep answering while a backup copies the database.
  Large growing tables are read in index order instead of sorting the whole range, and big sorts and updates fit a
  container with a temporary directory.
- **Localization, testing and project setup** — English and Turkish for the panel, e-mails and public pages with i18n
  and literal-string checks; Playwright browser tests on desktop, tablet, two phone sizes and WebKit in CI; smoke,
  Compose, full-disk, recovery and update rehearsals in CI; `make check`, benchmark and fuzz targets, sample site
  tool; AGPL-3.0 license, contributing guide, code of conduct, security policy and issue/PR templates.

### Security

- Single administrator with Argon2id password hashing, `__Host-` HttpOnly/Secure/SameSite=Strict sessions with idle and
  absolute timeouts, CSRF tokens bound to the session, strict Origin checks, login throttling and a one-time setup
  code; changing the password ends other sessions only after a successful change and refreshes the session list.
- Panel host lock with trusted-proxy-aware `X-Forwarded-*` handling, no CORS, CSP with a per-response nonce for runtime
  `<style>` elements and strict security headers; size-limited JSON bodies and errors returned as translatable codes.
- Secrets encrypted at rest with XChaCha20-Poly1305 under `ZEROSTACK_SECRET_KEY`; stored secrets appear only as masked
  placeholders in the panel and are never returned to the browser.
- Path confinement, traversal and encoding rejection with fuzz tests; server-side source, secrets, executables and
  system files are never published. The code editor uses DOMPurify 3.5.1 (GHSA-hrxw-jjj6-2g2j, GHSA-qm7q-q8h9-jg8q),
  checked by the build, and CI runs `pnpm audit --prod`.
- `ZEROSTACK_TRUSTED_PROXIES` accepts the proxy container/service name and follows its addresses when it restarts;
  a failed lookup keeps the last good address, retries and logs one warning. Only the web server is trusted rather than
  the whole shared network, a whole-network CIDR warns, and another container on the shared network cannot spoof
  `X-Forwarded-For` to bypass login or update throttling.
- Push webhooks refuse unknown sites and sites without a Git source before reading the body; an existing source's
  body is streamed through HMAC and a JSON `ref` parser with a 1.5 MiB bound covering GitHub's 2048-commit payloads,
  and at most four requests process at once.
- Source URL and Git downloads reject the complete special-purpose address table, including `0.0.0.0/8`, NAT64, 6to4
  and IPv4-embedded addresses; when forms are unavailable the API returns only the stable error code and keeps the
  detailed reason in the server log.
- The release installer verifies every compose/Caddyfile asset and the image digest against the GitHub release's
  `SHA256SUMS`, and the latest-release lookup never chooses a pre-release; the GitHub release is the documented trust
  anchor for Docker installs. The origin health/metrics listener stays on the private network or localhost.
