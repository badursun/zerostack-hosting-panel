# Project page

The public pages of ZeroStack, published with GitHub Pages: the first page and `architecture/`. Plain HTML, CSS and
JavaScript, no framework and no cookie. The architecture page draws its two pictures with three.js, which is
committed here like the fonts. Node 24 builds everything; there is nothing to install.

```sh
make site          # builds site/dist (English at /, Turkish at /tr/, each with architecture/)
make site-preview  # builds it and serves it on http://127.0.0.1:8790/
```

| Path | What it is |
| --- | --- |
| `locales/en.json`, `locales/tr.json` | Every text on the page. Both files need the same keys. |
| `shell.mjs` | Head, menu and footer of every page |
| `template.mjs`, `architecture.mjs` | The HTML of the two pages |
| `demand.mjs`, `assets/demand.js`, `assets/demand.css` | "Static by default. Intelligent on demand." on the first page: an example of the site agent, and MCP |
| `readme.mjs` | Reads the version from `CHANGELOG.md`, and the comparison and the tried/not tried lists from the READMEs, so the page cannot say something else |
| `facts.mjs` | Reads the container rights from `deploy/compose/*/compose.yml`; the build stops when one is gone |
| `answers.json`, `record.py` | The answers of the program on the architecture page, and the script that records them |
| `assets/common.js` | Motion on or off, scrolling, tabs, copying and the menu, for both pages |
| `assets/site.js`, `assets/stack.js` | The first page and its block picture: hand-written WebGL2, drawn only while something moves |
| `assets/architecture.js`, `machine.js`, `wall.js`, `blocks.js` | The architecture page, its two pictures and what they share |
| `vendor/three.js` | The parts of three.js 0.188.0 (MIT) that are used; `three.entry.mjs` lists them and says how the file is made |
| `assets/img/` | The pictures for browsers without WebGL2 or JavaScript |
| `assets/fonts/` | Geologica and JetBrains Mono, unmodified, under the SIL Open Font License (texts beside them) |

## Rules for changes

- Every movement stops with the system's "reduce motion" setting and with the button at the bottom of the page.
- Without JavaScript the page still shows all of its text.
- Describe only what the released panel does, in the panel's own words; the example of the agent and the part about MCP
  follow `agent.*` and `mcp.*` in `web/src/locales`. The page says with which provider the agent was really tried;
  change that together with the READMEs and the changelog, and only after a real run.
- No speed or capacity figures as long as there is no benchmark on an isolated server.
- The architecture page shows only recorded answers. Run `record.py` again when the program answers differently, and
  never write an answer by hand. What ZeroStack does not protect from stays on the page.
- The scripts in the page carry `data-cfasync="false"`: a CDN that delays scripts would first show the version without them.
- A CDN in front of the page can add its own scripts, such as visitor statistics, so the page makes no promise about
  requests to other servers.
- `SITE_URL` sets the public address used for canonical and preview links. The workflow takes it from the Pages
  settings of the repository.

## three.js

`vendor/three.js` is built from the npm package `three@0.188.0`, whose integrity is
`sha512-GaivmqgAanchd5Jcw3qV2BY6HwWjkJsYDIuG7MHFNAiVFqrJJjgUtZR+wfCNNIfoWb7pFGcI5nywzfeyvCamYg==`.
To use another part of it, add the name to `three.entry.mjs` and run the two commands in that file.

## Publishing

`.github/workflows/pages.yml` builds the page for every pull request that touches it and publishes it from `main` only.
The repository needs **Settings → Pages → Source: GitHub Actions** once.
