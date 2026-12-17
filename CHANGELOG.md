# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added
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
