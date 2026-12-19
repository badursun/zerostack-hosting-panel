# Guides

Step-by-step guides for ZeroStack features that need a small snippet added to a site.

| Helper | What it does | Guide |
| --- | --- | --- |
| `form-helper.js` | Sends a contact form to ZeroStack without reloading the page. No dependencies, under 6 KB minified, works under a strict CSP, no inline styles or `eval`. | [English](contact-form.md) · [Türkçe](contact-form.tr.md) |

More helpers will follow.

## Helper files

- `web/helpers/form-helper.js` — the built, minified helper (5,823 bytes), served at `/_zerostack/form-helper.js`. Serve this file as-is; it needs no dependency and no inline `data:` or `blob:` URL.
- `web/helpers/form-helper.src.js` — readable source and comments.

Rebuild the minified file from the repository root with the Go toolchain:

```sh
go run github.com/evanw/esbuild/cmd/esbuild \
  web/helpers/form-helper.src.js --minify --target=es2017 --outfile=web/helpers/form-helper.js
```

Run the helper tests with:

```sh
make build
cd web && pnpm exec playwright test e2e/form-helper.spec.ts
```

The test starts its own small fake forms server and does not modify the ZeroStack server started by the Playwright configuration.
