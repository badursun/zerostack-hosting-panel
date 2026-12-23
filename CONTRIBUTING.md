# Contributing to ZeroStack Hosting Panel

Thank you for helping! ZeroStack's guiding principle is **simple is best**: we optimize the
reliability, performance and ease of operation of a small feature set, not the number of features.

## Before you start

- **Bugs:** open an issue with the *Bug report* form.
- **Features:** open a *Feature request* first and wait for `status: accepted` before writing
  code. Proposals that fall under the out-of-scope list (see README) will be closed.
- **Security issues:** never in public issues — see [SECURITY.md](SECURITY.md).
- **Translations:** use the *Translation* form or send a PR touching only locale files. The Turkish texts of the panel, the
  mails, the README, the guides and the project page share one word list: `internal/i18n/wording_tr_test.go`.

## Branches

| Branch | Purpose | Builds |
|---|---|---|
| `main` | Released code only. Every merge triggers the build; tags `vX.Y.Z` on `main` publish releases. | ✅ images |
| `develop` | Integration branch; all work targets it. | tests only |
| `feat/<short-name>` | New features, from `develop` | tests only (PR) |
| `fix/<short-name>` | Bug fixes, from `develop` | tests only (PR) |
| `docs/…`, `chore/…`, `i18n/…` | Docs, maintenance, translations, from `develop` | tests only (PR) |
| `hotfix/<short-name>` | Urgent fix from `main`, merged into `main` **and** back into `develop` | tests only (PR) |

Rules:

- Open pull requests against **`develop`**. Pull requests to `main` are accepted only from
  `develop` (release) or `hotfix/*`; a workflow enforces this.
- `main` and `develop` are protected: no direct pushes, no force pushes, CI must pass.
- Merge strategy: merge commits (no squash, no rebase-merge) so history stays traceable.
- Keep branches short-lived and focused on one change.

## Commits

[Conventional Commits](https://www.conventionalcommits.org/):

```text
feat(origin): serve precompressed brotli variants
fix(archive): reject case-conflicting paths
docs: explain Traefik file provider setup
```

Types: `feat`, `fix`, `perf`, `refactor`, `test`, `docs`, `i18n`, `build`, `ci`, `chore`,
`revert`. Scopes follow the code areas: `origin`, `control`, `ui`, `proxy`, `mail`, `backup`,
`update`, `i18n`, `cli`, `deploy`. Breaking changes: `feat!:` plus a `BREAKING CHANGE:` footer.
Sign off your commits (`git commit -s`, Developer Certificate of Origin).

## Development rules

- **Go:** standard library first; every new dependency needs a justification in the PR.
  `gofmt`, `go vet`, `staticcheck`, `go test -race` must pass. No ORM, no web framework.
- **Web:** React + TypeScript (strict) + Tailwind + shadcn/ui. No new runtime dependency without
  discussion. Monaco stays lazy-loaded.
- **No user-facing strings in code.** Panel text belongs in `web/src/locales/en.json`, e-mail and
  public page text in `internal/i18n/`. The API returns error codes, not sentences.
- **Security first:** validate all input, never log secrets or file contents, keep the panel and
  hosted sites isolated. Security-relevant changes need tests that prove the protection.
- **Tests are part of the change.** Bug fixes come with a regression test. Never mark a feature
  done with placeholders or skipped tests.
- **No personal data** (real names, e-mails, IPs, hostnames, customer data) in code, tests,
  fixtures or screenshots. Use `example.com` and documentation IP ranges.
- **Production builds happen only in GitHub Actions** on `main`. Never publish locally built
  images or binaries.

## Pull request checklist

- [ ] Targets `develop` (or `main` only for release/hotfix)
- [ ] Linked issue, focused scope, conventional title
- [ ] Tests added/updated; `make check` passes locally
- [ ] New strings added to locales (English at least)
- [ ] `CHANGELOG.md` updated under *Unreleased* for user-visible changes
- [ ] No secrets, personal data or generated artifacts committed

## Releases (maintainers)

1. Merge `develop` → `main` via a release PR that moves *Unreleased* to the new version in
   `CHANGELOG.md` (release candidates get their own version heading too, such as `[0.1.0-rc.3]`).
2. Tag the merge commit `vX.Y.Z` on `main`; the release workflow builds, signs and publishes.
3. Hotfixes: `hotfix/*` → `main`, tag, then merge `main` back into `develop`.

## Code of conduct

This project follows our [Code of Conduct](CODE_OF_CONDUCT.md).
