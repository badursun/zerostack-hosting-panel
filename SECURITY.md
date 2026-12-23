# Security Policy

## Supported versions

ZeroStack is pre-release. Until `v1.0.0`, only the latest release receives security fixes.

## Reporting a vulnerability

**Do not open public issues for security problems.**

Use GitHub's private vulnerability reporting: **Security → Report a vulnerability** in this
repository. Please include the affected version, configuration (Caddy/Traefik, Docker/systemd),
reproduction steps and impact. You will receive an acknowledgement within 7 days and a
coordinated disclosure timeline; credit is given unless you prefer otherwise.

## Scope

In scope: the control panel, the static origin, archive handling, proxy integration, backup and
update mechanisms, and anything that lets one hosted site, an anonymous visitor or a network
peer affect the panel, other sites or the host.

Out of scope: vulnerabilities in the static websites you host, in your reverse proxy or in
third-party services (S3/R2, SMTP, Resend) themselves.

In this release, publish only site content and Git repositories prepared by people you trust; additional limits
for untrusted content will arrive in later releases.

## Release integrity

Release binaries and their update manifest are signed by the project's release key; container
images carry provenance attestations and signatures. The in-app updater refuses unsigned or
mismatching artifacts.
