# siteexport

A small, separate tool that exports a public website as a ZIP of static files for ZeroStack.
It drives a real Chromium through the Chrome DevTools Protocol, follows the same-site links,
triggers lazy content and non-navigating controls, and keeps the original server HTML and its
character encoding (for example windows-1254) instead of the browser-mutated DOM.

It is its own Go module and is not imported by the ZeroStack server or embedded in its binary.
It needs a Chrome or Chromium executable on the machine (`-chrome /path/to/chrome` overrides the
automatic lookup).

```sh
cd tools/siteexport
go run . -url https://example.com -out example.zip
```

Options:

- `-url`, `-out` (required): start address and output ZIP.
- `-max-pages` (2000), `-max-depth` (4): crawl limits; the report starts with a warning when a
  limit stops the export.
- `-concurrency` (2), `-delay` (200ms): page workers and the polite wait between page loads.
  A 429 or 503 answer is retried with backoff (honouring `Retry-After`).
- `-timeout` (30s), `-max-file-size` (32 MiB), `-max-total-size` (1 GiB)
- `-chrome`, `-user-agent`
- `-ignore-robots`: export your own site even when `robots.txt` disallows crawling; the report
  states that it was used.
- `-keep-dynamic`: name dynamic pages after their query (`haber-id-7.html`) instead of giving them
  clean addresses.
- `-url-map FILE`: a CSV of `old,new` addresses that override the chosen ones. Its format is the
  report's `urls.csv`: edit that file and export again.

Addresses:

- A static-looking address stays exactly as it is, with no redirect: `/a.htm` is saved as `a.htm`,
  `/about/` as `about/index.html`, and `/about` as `about.html`. ZeroStack answers `/about` with
  `about.html`.
- A dynamic page (a `.asp`, `.aspx`, `.php`, `.jsp` or `.cfm` script, or a page with a query) gets a
  clean address, and its old address gets a 301 to it. The address is made of the script name and
  the page title: `/haber.asp?id=7` becomes `/haber/fair-days/`. The title is transliterated to
  ASCII and lower case (Turkish letters included), and a suffix every page shares (` | Company`) is
  left out. `default.asp` and `index.php` stand for the root, and `/iletisim.asp` becomes
  `/iletisim/`.
- List and pagination pages (`sayfa`, `page`, `kat`, `sort`, `q` … parameters), pages without a
  title and pages whose title another page also has are named after their parameters:
  `/urun/kat-5/sayfa-2/`. A name that is taken gets `-2`, `-3`.
- The same site always gets the same addresses. Tracking parameters (`utm_*`, `fbclid`, `gclid`)
  do not make another page.
- Links between pages, `<link rel="canonical">` and `og:url` are written with the new address.
  Page links are root-relative (`/haber/fair-days/`) and other files relative. A page whose
  address is not its file name (`/about`, `/haber/fair-days/`) gets a canonical link when it has
  none.

The site means the start address's host without `www`, both http and https; other subdomains are
external. The export only requests addresses inside the site scope; every request and redirect hop
is checked before it is sent, and private, loopback (except when the start address itself is
loopback, for local fixtures) and other reserved addresses are refused. URLs with userinfo are
rejected. `robots.txt` is fetched through the same address policy with a 512 KiB limit; a
`Crawl-delay` is capped at 30s and the effective delay is written to the report. Pages, CSS,
JavaScript, images, fonts and AJAX responses are saved once: first by canonical address (path
compared without case, as on IIS), then by SHA-256 of the content. Bodies are streamed to disk
and the per-file and total limits are enforced while downloading; only one file at a time is held
in memory for HTML/CSS rewriting. Only URL-bearing attributes, `og:url` and CSS `url()`/`@import` values are
rewritten (see Addresses), plus a canonical link where one is missing; all other bytes stay as
the server sent them. E-mail and
token-like query values (including fragments and camelCase parameter names such as
`accessToken`), and e-mail/token-like path segments are redacted from reports and redirects;
long or sensitive query values and path segments become a short digest in output file names.
Only safe methods (GET/HEAD) are downloaded again for saving: a captured POST/PUT/DELETE
response is reported in failures/dynamic endpoints instead of being replayed, so an export
cannot repeat a side effect.

Known boundaries: the CDP Fetch request gate is installed on each page target. Requests made
inside cross-origin out-of-process iframes or service-worker targets are not separately
intercepted, and Chrome resolves host names itself after the Go policy check, leaving a DNS
rebinding window. Run the tool with a fresh browser profile and on a network where only the
site being exported should be reachable.

Output:

- `OUT`: site files at the root of the ZIP (with `index.html` at the root).
- `BASE.report.md` and `BASE.report.json`: pages, files, failed downloads, external domains,
  forms (never submitted), skipped URLs (robots/limits), dynamic endpoints and links that could
  not be saved locally.
- `BASE.urls.csv`: every page's old address and its address now; edit it and pass it to `-url-map`.
  Values that are redacted in the report (e-mail addresses, tokens) are redacted here too.
- `BASE.redirects.json`: old path (with its query) to new path, for setting up redirects.
- `BASE.site.json`: what ZeroStack's site import reads next to the ZIP: a suggested name and
  domain (the start address's host without `www`) and the redirects as rules. A rule for an old
  address with a query (`/haber.asp?id=7`) matches that exact query, so old links keep working.

Export several sites into one folder and import them together on the server:

```sh
go run . -url https://example.com -out exports/example.com.zip
go run . -url https://example.org -out exports/example.org.zip
# on the server, with control stopped:
zerostack admin import-sites exports
```

Use the test site and tests with:

```sh
go test ./...
```

The integration test serves a local fixture site (lazy images, AJAX, tabs/gallery,
query-string pages, windows-1254, IIS-style case variants, duplicate content, a form, an external
link, robots.txt and a 404 image) and needs Chrome/Chromium; the unit tests do not.
