# Project page

The public page of ZeroStack, published with GitHub Pages. Plain HTML, CSS and JavaScript: no framework, no runtime
dependency, no cookie and no request to another server. Node 24 builds it; there is nothing to install.

```sh
make site          # builds site/dist (English at /, Turkish at /tr/)
make site-preview  # builds it and serves it on http://127.0.0.1:8790/
```

| Path | What it is |
| --- | --- |
| `locales/en.json`, `locales/tr.json` | Every text on the page. Both files need the same keys. |
| `template.mjs` | The HTML of the page |
| `readme.mjs` | Reads the version from `CHANGELOG.md`, and the comparison and the tried/not tried lists from the READMEs, so the page cannot say something else |
| `assets/stack.js` | The block picture: hand-written WebGL2, drawn only while something moves |
| `assets/site.js`, `assets/site.css` | Everything else that moves |
| `assets/img/stack.webp` | The picture for browsers without WebGL2 or JavaScript |
| `assets/fonts/` | Geologica and JetBrains Mono, unmodified, under the SIL Open Font License (texts beside them) |

## Rules for changes

- Every movement stops with the system's "reduce motion" setting and with the button at the bottom of the page.
- Without JavaScript the page still shows all of its text.
- No speed or capacity figures as long as there is no benchmark on a rented server.
- The two scripts carry `data-cfasync="false"`: a CDN that delays scripts would first show the version without them.
- A CDN in front of the page can add its own scripts, such as visitor statistics, so the page makes no promise about
  requests to other servers.
- `SITE_URL` sets the public address used for canonical and preview links. The workflow takes it from the Pages
  settings of the repository.

## Publishing

`.github/workflows/pages.yml` builds the page for every pull request that touches it and publishes it from `main` only.
The repository needs **Settings → Pages → Source: GitHub Actions** once.
