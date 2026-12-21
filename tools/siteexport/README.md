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
- `-timeout` (30s), `-max-file-size` (32 MiB)
- `-chrome`, `-user-agent`
- `-ignore-robots`: export your own site even when `robots.txt` disallows crawling; the report
  states that it was used.

The site means the start address's host without `www`, both http and https; other subdomains are
external. `robots.txt` is respected by default. Pages, CSS, JavaScript, images, fonts and AJAX
responses are saved once: first by canonical address (path compared without case, as on IIS),
then by SHA-256 of the content. Only URL-bearing attributes and CSS `url()`/`@import` values are
rewritten, to relative ASCII paths; all other bytes stay as the server sent them.

Output:

- `OUT`: site files at the root of the ZIP (with `index.html` at the root).
- `BASE.report.md` and `BASE.report.json`: pages, files, failed downloads, external domains,
  forms (never submitted), skipped URLs (robots/limits), dynamic endpoints and links that could
  not be saved locally.
- `BASE.redirects.json`: old path (with its query) to new path, for setting up redirects.

Use the test site and tests with:

```sh
go test ./...
```

The integration test serves a local fixture site (lazy images, AJAX, tabs/gallery,
query-string pages, windows-1254, IIS-style case variants, duplicate content, a form, an external
link, robots.txt and a 404 image) and needs Chrome/Chromium; the unit tests do not.
