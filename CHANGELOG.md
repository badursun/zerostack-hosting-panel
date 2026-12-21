# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Fixed
- The installer shows the Traefik dynamic directory's original owner, group and mode in its plan before changing only
  its owner to UID 65532, keeps the group so existing group writers stay able to write, warns when a non-root owner or
  POSIX ACL could lose access, saves the original values in `/opt/zerostack/traefik-dir-owner`, and the removal guide
  restores them after `docker compose down`.
- When the server disk is full, every write path (ZIP and file uploads, the file editor, publishing and replacing a
  site, WebP conversion, minification, Git/URL sources and SQLite writes) now answers HTTP 507 with the single
  `disk_full` code and an English/Turkish message saying to free space; failed writes remove their partial temporary
  files. Signing in, deleting a suspended site and the cleanup jobs keep working on a full disk via a reserved file
  sized from the current manifest (twice its size plus WAL room, at least 512 KB, capped at 32 MB); deleting a
  suspended site frees its files within a few minutes when garbage collection runs, and the message says so.
- A ZIP with `?` or `#` in a file name was accepted by archive validation and then failed with HTTP 500 when the
  content index refused the path. The archive check now uses the same URL-path rule and refuses such a name with 422
  naming the entry, before any site folder is created.
- Temporary files and directories left in `control/tmp` by an interrupted upload, Git/URL import, backup, image or
  minify run are removed when control starts, matching only the known temporary names and regular files/directories.
  Control and admin restore hold a shared lock on the directory while they use it; cleanup takes an exclusive lock
  and skips the directory while another process is alive, then removes the leftovers on the next start after it
  exits. Symbolic links are not followed.
- A control restart during a backup no longer leaves the job shown as running for ten minutes: each runner stores a
  start nonce with its claimed jobs and holds a lock file; startup immediately requeues jobs whose previous owner is
  gone, skips jobs whose owner is still alive during an update overlap, and a graceful shutdown requeues its own
  running jobs. An interrupted or orphaned job is queued again; the same job never runs in two live runners at once.
- Publishing an archive with thousands of files writes and fsyncs the files in a bounded worker pool and fsyncs the
  objects and derivatives directories once at the end instead of once per file, without lowering durability: the
  new generation is committed only after every file is durable, and an aborted ingest keeps the previous release.
  ZIP create/replace requests can send `X-Progress-Id` and poll `GET /api/progress/{id}` for the number of processed
  files (`{done,total,running}`).
- Analysis no longer reports the panel's own form paths (`/_zerostack/form`, its helper script and token path) as
  missing links on a site's pages. When forms are off, it says that the form cannot be sent and where to turn them on;
  invented panel paths and real missing files are still listed.
- A wrong current password on the password form is a field error and keeps the session open; other sessions are
  still signed out only after a successful change. Changing the password or signing out other sessions refreshes the
  active sessions list at once.
- Audit log rows show the action and its target apart, including for copying and screen readers. Site state changes
  say what happened (suspended, resumed, maintenance started or ended) instead of a generic state change.
- If Cloudflare created a Turnstile widget but its answer was lost or saving it failed, a retry made a second
  “ZeroStack” widget and left the first one orphaned. The intended widget name and a random marker for this
  installation are saved before creating; a retry adopts only one exact match, gets its secret with GET (rotating
  it if needed) and warns when an earlier attempt may have left a widget behind.
- The Turnstile sheet kept working silently on “Preview setup” and “Use this widget”: both buttons now show what
  they are doing, ignore a second click, keep the plan area, and show errors in place. Applying keeps the sheet open
  with the widget and domains, and the sheet says when forms are off with a shortcut to turn them on.
- Stored secrets in SMTP, Resend, backup storage, Turnstile, Git and Cloudflare forms show on the empty input itself
  as a masked placeholder instead of a saved note below it. Buttons that talk to Cloudflare or another outside
  service show a spinner and their action while running.
- Long site names and domains, form messages with long unbroken words or page paths, and hints in address forms stay
  inside their card, cell, sheet or dialog instead of sticking out; the settings card keeps its two columns only on
  wide screens. Select buttons shrink and cut their text with an ellipsis when the row is narrow, so long filter
  labels stay inside their card. Code snippets copied from the manual form sheet wrap on phones instead of pushing
  the copy button and the steps outside the sheet.
- `ZEROSTACK_TRUSTED_PROXIES` accepts the proxy container/service name (resolved periodically, so a restarted
  container with a new address stays trusted) and no longer needs to trust the whole shared network; an existing
  whole-network setting emits a warning, and another container on the shared network cannot spoof
  `X-Forwarded-For` to bypass the login or update rate limit.
- Push webhooks refuse unknown sites and sites without a Git source before reading the body; an existing source's
  body is streamed through HMAC and a JSON ref parser with a 1.5 MiB bound (covering GitHub's 2048-commit payloads)
  and at most four concurrent requests.
- Source URL and Git downloads reject the complete special-purpose address table, including `0.0.0.0/8`, NAT64,
  6to4 and IPv4-embedded addresses, instead of only a few ranges.
- When forms are unavailable, the API returns the stable error code and keeps the technical reason only in the
  server log.
- With Docker the panel could not read the counters of origin: the traffic on the start page and the measurements of
  the load test stayed empty.
- Creating, deleting or changing a site refreshes the start page and the health of all sites at once; until now the
  overview could show old counts for up to a minute after a new site.
- The first setup saves the language the panel is in as the language of public pages and e-mails. Existing
  installations keep their setting.
- The installer refuses a second ZeroStack on a server, whatever folder or project name it is given, and says where
  the first one is. Two on the same web server would remove each other's routes.
- The installer finds ports held by listeners that accept no connections too (for example Tailscale on 443, or a
  socket bound to one address only), before changing anything and in `--check`, and names the program when it can.
  When Docker cannot start the containers it shows the real error with secrets masked and keeps the folder and volumes
  so that running the same command again continues the installation instead of refusing it.
- The installer takes its compose files and image from the selected GitHub release: the release carries
  `compose-standalone.yml`, `compose-caddy.yml`, `compose-traefik.yml`, `Caddyfile` and `IMAGE_DIGEST` beside the
  binaries, every file is checked against the release's `SHA256SUMS`, the image is pulled by its digest, and the
  latest-release lookup never chooses a pre-release. `--source`, `ZEROSTACK_IMAGE` and continuing an unfinished
  installation keep their earlier behaviour.
- The guide to the Cloudflare token follows Cloudflare's new form with its Zone and Account policies. Turnstile is
  only found in an Account policy.
- Turnstile can be set up through Cloudflare for sites whose domain is not at Cloudflare.
- With Docker, big sorts, updates and new indexes failed with an I/O error once there was enough data, because the
  container has no place for temporary files.
- Queries over the growing tables (audit list and archive, mail log, traffic, forms and the start page) now keep their
  order from an index or walk a primary key instead of building a temporary sort over the whole range. Archiving a
  month of 1,000,000 audit rows in a container limited to 512 MB peaked at about 68 MB.
- The start page, side menu and other read-only panel pages no longer wait for the single writer connection while a
  backup copies the database, so they answer during a running backup.
- The hour-by-hour request heat map of the side menu dropped the first half hour of the first day on a business time
  zone that is half an hour away from UTC (for example Asia/Kolkata). That hour bucket is now included; columns can
  be shifted by up to 30 minutes.
- Connecting backup storage in the panel failed on a Docker Compose installation with "read-only file system",
  because the connection test wrote a temporary file into the container. The test object now stays in memory.
- Restoring from the command line with another `ZEROSTACK_SECRET_KEY` only printed `backup.wrong_key`; it now says
  that the restore points were made with another key and to put the old key in `.env`. Nothing is written.
- Pages, styles and scripts in windows-1254, ISO-8859-x, Shift_JIS, GBK, EUC-KR, KOI8-R, UTF-16 and other encodings
  showed wrong letters, because everything was sent as UTF-8. The encoding is now found (byte order mark, UTF-8, the
  file's own statement) and named to the browser; the files stay as they are, published sites are corrected once. The
  editor opens and saves such files in their encoding, and the analysis lists them.
- Addresses that differ from a file, folder or redirect rule only in upper and lower case, as Windows servers accept
  them, lead to the right one instead of "not found". The analysis lists such links.
- A first start with Docker Compose could fail with "file exists", because both containers filled the same new
  volumes. Existing installations are not affected.
- Images to WebP opened with the result of an earlier run after the site had changed. It now shows the plan for
  the site as it is, and lists the JPEG and PNG files that no page uses with the reason they are left out.
- Domains and SSL was a blank page when the Cloudflare token lacked no permission. A part of the panel
  that fails now shows a message and leaves the rest working.
- Restore points for a site without redirects stored null instead of empty lists for its domains and
  redirects; the panel now receives empty arrays, and older snapshots are read the same way. A Go test
  walks every panel GET answer in empty and populated states and fails on unexpected nulls.

### Security
- The code editor uses DOMPurify 3.5.1 (GHSA-hrxw-jjj6-2g2j, GHSA-qm7q-q8h9-jg8q) instead of the older copy
  inside Monaco. The build checks that, and `pnpm audit --prod` runs in CI.

### Added
- `zerostack admin remove-routes` lists and removes only ZeroStack's own routes and certificates from an existing
  Traefik or Caddy, and the removal guide covers standalone, Traefik and Caddy installations, including how
  restarting control restores site routes but not the installer-written panel route.
- The side menu shows what should always be in view: the requests of the last 7 days hour by hour, the busiest sites
  with their week as a line, and whether Cloudflare, the backup storage and e-mail work.
- The e-mail address of a site's owner, entered with a new site or under Subscription. If switched on, the owner is told
  30, 7 and 1 day before the end date and once after it, in English or Turkish, from the name of the site.
- An overview as the first page: sites and subscriptions, traffic of 24 hours, 7 and 30 days, the load of the server, what
  ends next and what needs a look. Requests and bytes are counted for each site, never addresses or pages.
- The health of all sites at a glance: how many are fine and how many need a look, with a sign and one short reason for
  each site. It uses what is already known and asks no site; "Check now" looks at the domains one after another. If
  switched on, an e-mail tells you once a day which sites got worse.
- Forms and e-mail, for every site: switch forms on, choose who gets the messages, connect the forms of a site to the
  panel, read, send or delete messages, and send a test message. When the pages have no form to connect, "Add manually"
  comes forward with the short code to copy and three steps.
- Messages from contact forms arrive as e-mails in the same layout as renewal reminders: first the fields and the
  message, then the page and time, in English or Turkish. Field names are shown as labels, visitor text stays plain and
  links in it are not clickable. When you have not written a subject of your own, the default subject follows the
  language of the e-mail; a subject you wrote stays as it is.
- A helper for contact forms, served at `/_zerostack/form-helper.js`: one script line and `data-zerostack-form` send a form
  without reloading the page, keep what was typed when it fails, and need no other service. Short guides in
  `deploy/guides`, English and Turkish.
- Messages from contact forms are received by the panel itself, kept encrypted in a database of their own and sent through
  your e-mail service, with new attempts when it is down. Limits for each visitor and site, one-time tokens and a trap
  field keep bots away; what looks suspicious is held back for you to look at, not thrown away. Reminders keep a share
  of the sending limits.
- Cloudflare Turnstile as an extra check for forms, set up with a connected Cloudflare account after showing what changes,
  or with two keys by hand. Sites share widgets, because the free plan has few; widgets that this installation did not
  make are never changed. A problem is shown in the panel and messages are held back meanwhile. The token guide names the
  extra permission. Not yet tried with a real Cloudflare account.
- Caddy and Traefik send only `/_zerostack/*` of a site with forms to the panel's forms listener. Existing installations get
  this with the update; `ZEROSTACK_FORMS_UPSTREAM` is for other set-ups, `off` removes the route.
- Suspended sites show a page of your own: plain, with a logo or with contact details; one for all sites or another for
  one site, with a preview. A site can be put into maintenance, which can end by itself at a chosen time, also while the
  panel is down. The contact details are also used in the notices to site owners.
- Smaller HTML, CSS and JavaScript for a site, off by default. The plan shows every file with its size before and after,
  and files can be left out. The files themselves never change: the editor, downloads, Git and backups keep the originals.
  Files with syntax errors, with an integrity checksum, over 5 MB or that would not get smaller are left alone.
- First steps after an installation: the one-time code and a password, whether the server has what it needs, then
  e-mail, Cloudflare and backups, each of which can wait. They can be opened again from the settings.
- The ZeroStack logo in the panel, on the sign-in page and in the README.
- The sign-in and the first setup page have a picture beside the form, on a phone above it.
- The installer also sets ZeroStack up beside a Traefik or Caddy that runs in Docker: it finds their settings, shows
  the plan, never changes or restarts them, and stops with the exact lines when something is missing. Other web
  servers are only reported. `--check` changes nothing.
- Installation with one command on a server whose ports 80 and 443 are free: `deploy/install.sh` brings ZeroStack
  with its own Caddy, shows what it will do and asks first, and ends with the one-time code for the first sign-in.
- Update screen in Settings: current version, last check, check now and pre-release setting, the new signed
  version with its notes rendered from a safe Markdown subset (raw HTML stays text), image mode with only the
  pull command, and the reason when updates are off or unsupported. Installing opens its own sheet: first
  what will happen (database backup, the panel closes briefly, sites stay online, rollback on failure), then
  the password, then progress with a live log and the restart, reconnecting by itself to the result or
  rollback. A changed release shows the new version for confirmation again, and a quiet new-version sign
  sits in the header.
- In-app updates (P9 backend): daily and on-demand check of a signed `release.json` (plain GET, no
  identifiers; `ZEROSTACK_UPDATE_MODE=in-app|image|off`, `ZEROSTACK_UPDATE_URL`, pre-release
  setting), cached result in the database, exclusive update job with password re-entry, disk
  check, download into `releases/` with host allow-list on every redirect and SHA-256 check,
  pre-flight `zerostack selfcheck` on a database copy plus `origin --selftest`, pre-update
  snapshot, trial state in `releases/state.json`, graceful restart with exit code 75, a 120 s
  health gate that marks a trial release healthy and delays write jobs until then, and
  `zerostack admin rollback [--restore-database]` for a manual rollback without the panel.
- The analysis has a map of the site's files: what it is made of, its heaviest pages and files no page names. It
  is made anew by itself after a publication.
- Images to WebP: smaller copies of the JPEG and PNG pictures a site uses, with the new names written into its
  HTML, CSS and JavaScript, as a new release. What would change is shown first, and pictures and files can
  be left out. The progress runs line by line, and the result shows before and
  after, per page too. The originals stay.
- Cloudflare's under attack mode for the addresses of one site, with a badge and its duration while it is on, and bot
  protection, which first shows every site of the domain it affects and each setting that changes. A missing permission
  leads to the token check.
- What is replaced is shown the same way everywhere, line by line: now → after, old in red, new in green. DNS
  corrections, the record a domain needs and a changed main address use it.
- The addresses of a site are a list with signs for DNS and SSL. Changing the main address starts from the one
  there is and is confirmed with what happens to it.
- GitHub, GitLab and Cloudflare are shown with their own icons.
- A site shows one compact Cloudflare row: DNS, proxy, SSL and cache as small signs, Fix DNS and Clear
  cache beside them, the rest one click away. Its place is held while Cloudflare is asked.
- Results of an action appear as a message at the top right and go by themselves.
- A new site can update DNS at Cloudflare on the way: the records that change are shown for approval,
  and they change once the site exists.
- Creating a site ends with a second step: whether the domain reaches this server, the DNS record it
  needs (or its correction at Cloudflare) and its certificate.
- A domain can be chosen from the connected Cloudflare accounts, from those no site uses yet. Wrong
  spelling and a domain another site has are shown before anything is sent.
- Connecting Cloudflare has a guide to the token, line by line as in Cloudflare's form. Once pasted, its
  permissions are tried without changing anything, and what is missing is shown with what it is for.
  A connected account can be checked again at any time.
- Performance & optimization: three tools, each in its own sheet that leads through it. Analyze sorts what
  it finds by how much it matters and goes to where it is put right; Optimize and the load test go from what
  will happen to the result.
- Adding an address, changing the domain and Cloudflare have their own sheets: first the address, then
  the DNS record it needs, and what changes is shown before it happens.
- Cloudflare origin certificates (API): made for the site's proxied domains, served by Caddy or
  Traefik, renewed 60 days before they expire. The private key never leaves the server. When the
  proxy does not serve a new certificate, the one before stays in use.
- The ZeroStack icon in the panel, on the sign-in page and in the browser tab.
- Performance & optimization backend (P8): per-site measured analysis (transfer size with
  brotli/gzip, compressible files without derivatives, cache classes, unfingerprinted
  assets, large/oversized images incl. WebP header dims, missing references, missing charset,
  mixed content, absolute links, .asp links without redirect), Optimize (brotli 11/gzip 9
  re-derivation with identical source fingerprint, no release when nothing changed), bounded
  local load test against the origin upstream only (presets/caps, one at a time, 1/minute per
  site, cold/warm/conditional rows, mixed encodings and ETag 304s, origin CPU/RSS from
  `/metrics` after `/cache/drop`), and a `make bench` harness that appends measured numbers
  to `docs/benchmarks.md`.
- Cloudflare DNS record management (P11.3 backend, ADR-0017): read-only preview per site
  domain with old/new values and a confirmation token, explicit-confirmation apply that
  creates/fixes the exact-name A/AAAA records from `ZEROSTACK_PUBLIC_IPS` (content-only
  updates, CNAME replacement with restore on failed create, proxy inheritance/optional
  `proxied` parameter, stale address records removed, other records untouched), rejects
  stale previews, queues proxy reconcile after success, and audits `cloudflare.dns_apply`
  with old/new values.
- Cloudflare DNS fix: when a domain belongs to a connected account, the DNS hint in the
  address card and in the add-address second step offers "Fix in Cloudflare". Its own sheet
  compares the current and desired A/AAAA/CNAME records, lists the changes, applies only the
  confirmed preview and shows the result; a changed preview (409) is refreshed with a notice,
  and a failed CNAME restore shows the old records to enter manually.
- Cloudflare protection (P11 extension, ADR-0017): site-host-only Under Attack mode via
  Configuration Rules (single-rule add/update/delete, ruleset creation when absent, sync on
  domain/site changes, saved old security level and enabled time, manually deleted rule
  reported off) and zone-wide bot protection (Bot Fight Mode on Free, Super Bot Fight Mode on
  Pro/Business) with impact (zone sites, panel affected), fingerprint confirmation, snapshot
  restore of only untouched fields, skipped-field reporting, optional `config_edit`/`bot_edit`
  permissions kept out of required permissions, and audit old/new values.
- Optional Cloudflare integration (P11.1-2 backend, ADR-0017): connect one or more scoped API
  tokens (stored encrypted, sent only to api.cloudflare.com with redirects refused), per-site
  status (longest-suffix zone match, proxied flag, SSL mode with a Flexible warning, missing
  permission probing), hostname-only cache purge per site (never purge_everything) with manual
  button and optional automatic purge after each publication (delayed for origin reload,
  covers domain changes, suspend and delete through remembered hosts; failures never block
  publishing and retry as a job).
- Cloudflare screens: Settings → Cloudflare lists connected accounts (a filter appears above
  five accounts, expired and soon-expiring tokens carry a badge), adds a token in a sheet
  (with inline validation before sending) and removes one after typed confirmation; a site's
  Domains sheet shows each matched zone's account, proxy and SSL mode, warnings, missing
  permissions, account problems, auto-purge toggle, "Purge cache now" with per-zone, unmatched
  and partial-failure results, and the last purge status. Purge controls are hidden when no
  zone matches, except to switch automatic purge off.
- Cloudflare server certificate: a site's Cloudflare sheet shows the covered domains, expiry
  and renewal errors, with Create/Renew/Remove actions in their own stepped sheets (what will
  happen, progress, result). The sheets state plainly that the certificate is valid only
  between Cloudflare and this server, that removal makes the proxy obtain its own certificate,
  and that SSL mode is set to Full (strict) in the Cloudflare dashboard.
- Lists that grow have limits, filters and pages: the e-mail log has its own page, the backup
  history opens in a sheet, the audit log shows one page at a time. Old backup runs (one year) and
  publication records (the last 100 per site) are cleaned up.
- E-mail recipients are tags that are checked while adding; storage and Git accounts are connected
  in a sheet, so the settings pages only show what is there.
- The header stays in place while a page scrolls; the settings menu fills the height and stays too.
- E-mail services are one ordered list: add, move, switch off, test or remove each of them.
- Shared pickers replace every native `<select>` and `type="date"` field in the panel: one Radix
  Select (grouped options, selectable empty "all" value, 44px touch targets) and one DayPicker
  date/range picker (single date and range with presets, en/tr locale and week start, two months on
  wide screens, keyboard support, Escape inside a sheet closes only the picker). The audit and
  e-mail log date filters use one range button; a lint check rejects new native fields.
- Audit log backend: server-side filters (date range, action group or exact code, result, site,
  user/IP search), keyset id pagination without totals, composite indexes (migration 0010),
  panel retention 30/90/180/365 days with env override, impact preview, chunked deletion and
  monthly encrypted JSONL.gz archives in the backup storage verified by download+SHA-256
  before any row is deleted (archives listed and downloadable, not part of the 3 restore
  points). Without storage the admin chooses keep (default) or delete; archive downloads are
  audited.
- Audit log screen: URL-backed filter bar (date range, action or whole group, result, site,
  user/IP search; folded under a Filters button on phones), cursor "Load older entries",
  readable action names, expandable details with translated keys and errors; Settings → Security
  holds retention controls (read-only when set by the environment), the shorten confirmation
  showing the affected count and whether entries are archived/deleted or kept, and the archive
  list with downloads.
- E-mail and renewal reminders (P6 backend): SMTP (STARTTLS required/implicit/localhost relay)
  and Resend providers with primary/fallback, idempotent 30/7/1-day and expired notices
  (catch-up skips stale thresholds, optional daily digest), safe retry/fallback rules that
  never blindly resend an uncertain message, crash recovery without duplicate sends, encrypted
  settings with masked secrets, test e-mail (rate limited), mail log with filters and retention,
  per-site reminder status, localized e-mail templates (en/tr) and `ZEROSTACK_MAIL_TIME`.
- Daily backups to private S3-compatible storage: three restore points, only changed sites are
  uploaded, the control database is encrypted. Restore sites from the panel API (also deleted
  ones) or a whole installation with `zerostack restore --snapshot latest`.
- Domains and SSL in one sheet: change the main domain (the old one can keep forwarding), add
  subdomains or other domains, DNS records to create, certificate expiry and issuer, check now,
  and request a certificate again when it is stuck (rate limited).
- Subscription sheet: days left, dates, extend, suspend and delete in one place.
- Connected GitHub and GitLab accounts (access token, stored encrypted): choose private
  repositories and branches from a list, also when creating a site.
- Live, sandboxed picture of the home page on the site card.
- Square corners throughout the panel; only the stacked sheets keep their rounded edge.
- Mobile pass: 44px touch targets on touch devices, 16px inputs and editor (no focus zoom on
  iOS), contained overscroll and a smaller toast stack; file upload is reachable from the
  keyboard; settings sections are borderless with a divided side menu and a two-column
  heading/content layout on wide screens.
- Editor toolbar on touch screens: Undo and Find buttons, since hardware shortcuts are absent.
- Themes with miniature previews (replacing the accent colour); settings have their own side
  menu; line wrapping in the code editor, on by default.
- Site content from a URL (new site or replace): https only, private and loopback addresses
  refused at connect time (also after redirects and DNS changes), size and time limits.
- Deploy from Git: repository, branch and optional folder per site; public repositories over
  HTTPS, private ones over SSH with a generated read-only deploy key (host key pinned on first
  use); "Deploy now", and automatic deploys from GitHub/GitLab push webhooks
  (`/hooks/git/<site>`, HMAC signature or token, per-site secret shown once). Only static files
  are published, nothing is built; each deploy is a release (`main@abc1234`).
- Preview host `p.<panel host>`: the panel's "Preview" button opens a signed, one-hour link;
  origin turns it into a host-only cookie and serves that site (also when suspended) without
  caching or indexing, so a site can be checked before its DNS points here. The proxy route for
  the preview host is managed automatically.
- Release catalog: every publication (ZIP, edit, upload, rename, delete, redirects,
  rollback) is a release with time, reason, source, file count and size; the newest 10 per
  site are kept and can be made live again in one click (typed confirmation). A rollback is
  itself a release and restores files, folders and redirects.
- Confirmation dialogs for every destructive or disruptive action, with the domain or file
  name typed to confirm (suspend, delete, replace content, delete file, overwrite in editor).
- Appearance settings: system/light/dark, six accent colours, high contrast and colour-blind
  safe status colours (Okabe-Ito); also in the account menu.
- Pointer cursor on every clickable element.
- Admin panel: collapsible sidebar with an account menu (account and security, language,
  sign out), site list with search, filters and sort (table on desktop, cards on phones),
  Plesk-style site page with grouped tool tiles, new-site flow with upload progress and a
  report of skipped files, file manager, code editor (Monaco, loaded on demand, conflict
  handling, Ctrl/Cmd+S), redirects, domains, extend, suspend/resume, delete, settings
  (public page language, password, sessions) and audit log; English and Turkish.
- Stacked side sheets ported from the author's earlier implementation, addressed by the URL
  (Back closes the top sheet).
- Panel page CSP with a per-response nonce for runtime `<style>` elements.
- Browser tests (Playwright) on desktop, tablet and two phone sizes plus WebKit, in CI.
- Reverse proxy integration (`ZEROSTACK_PROXY=caddy|traefik|none`): Caddy through its Admin
  API (routes tagged `zerostack-site-<id>`), Traefik through atomically written file-provider
  files (`zerostack-<id>.yml`); other applications' routes are never touched. Routes are
  reconciled on every change, at startup and every 10 minutes; proxy failures never block
  publishing and are shown per domain.
- Observed domain state: DNS (ok, mismatch, missing, Cloudflare-proxied), TLS (ready, pending,
  error with reason, not checked) and routing (origin confirms the site through the proxy via
  a private probe token).
- Docker Compose examples for Caddy and Traefik with read-only, non-root containers and
  separate control/content volumes; `make itest` runs real Caddy and Traefik in CI.
- Site lifecycle API: create a site from a ZIP (validated for traversal, absolute paths,
  symlinks, special files, zip bombs and lying headers, duplicates, case conflicts, size,
  depth and file-count limits; single wrapper folder stripped; `index.html` required),
  replace content, name/dates/domains (IDN, `www` aliases), "extend 1 year" with leap-day
  handling and dry run, suspend/resume, typed-confirmation delete of suspended sites.
- Server-side source, secrets, executables and system files are never published; the ZIP
  report lists what was skipped.
- File manager API: list, read/write text with ETag conflict detection, sandboxed download,
  upload, folders, rename, delete.
- Per-site 301/308 redirect rules with loop detection; external targets off by default.
- Every change publishes an atomic generation; startup recovery; hourly garbage collection
  with a grace period.
- `scripts/smoke-api.sh` / `make smoke`: end-to-end test of the real binary in CI.
- Control plane core: SQLite (WAL, embedded forward-only migrations with checksums), durable
  job queue with leases, retries, per-kind concurrency and schedules.
- Single administrator: Argon2id passwords, `__Host-` session cookie (HttpOnly, Secure,
  SameSite=Strict) with idle and absolute timeouts, CSRF tokens bound to the session, strict
  Origin checks, per-address and global login throttling, one-time setup code, password change
  ending every session, session list and revocation.
- Panel host lock with trusted-proxy aware `X-Forwarded-*` handling; no CORS; CSP and security
  headers; size-limited strict JSON bodies; API errors as translatable codes.
- Secrets encrypted at rest with XChaCha20-Poly1305 under `ZEROSTACK_SECRET_KEY`.
- Audit log with retention; `zerostack admin create|reset-password|gen-key|key-id`.
- Sign-in and first-run setup screens (English, Turkish).
- Static origin (`zerostack origin`): serves every site from the publication manifest and
  the per-site content-addressed store; GET/HEAD only, host-based routing (unknown hosts
  fail closed), `www` alias redirects, suspended sites answer `503` with a small no-store
  page, site redirects (301/308), `index.html` and trailing-slash handling, custom
  `/404.html`, precompressed Brotli/Gzip with q-value negotiation, per-representation
  ETags, `304` answered without touching the disk, Range on identity, explicit MIME table,
  immutable caching only for fingerprinted asset names.
- Public pages (400/404/405/503) in English and Turkish, fixed or `Accept-Language` based.
- Manifest reload by polling and SIGHUP; invalid manifests and missing index generations
  never replace the last good state; origin health and metrics on a private listener.
- Path confinement through `os.Root`, traversal/encoding rejection, fuzz test.
- `tools/samplesite` and `make bench`, `make fuzz`, `make sample`.
- `zerostack` binary skeleton: `version`, `help`, `control` (health endpoint, embedded panel
  shell, security headers, graceful shutdown); `origin`, `admin`, `restore` reserved.
- Configuration from `ZEROSTACK_*` variables or an env file, `*_FILE` secrets, `--print-config`
  with redaction; structured JSON/text logging with sensitive-key redaction.
- Panel shell (React, TypeScript, Tailwind CSS, shadcn/ui) with English and Turkish, plus
  i18n consistency and literal-string checks.
- Server-side message catalogs for public pages.
- Launcher decision point for future in-app updates.
- `make check`, distroless non-root multi-arch image (built on `main` only).
- Project governance: license (AGPL-3.0), contributing guide, code of conduct, security policy,
  issue forms, pull request template, branch model and CI skeleton.
