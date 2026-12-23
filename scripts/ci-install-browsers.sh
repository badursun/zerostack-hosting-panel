#!/usr/bin/env bash
# CI only: installs the given Playwright browsers and their system packages. apt keeps the
# packages it downloads in ~/.cache/apt-archives (cached by the workflow), so a warm cache
# installs them without the Ubuntu mirror.
set -euo pipefail
cd "$(dirname "$0")/.."
archives="$HOME/.cache/apt-archives"
mkdir -p "$archives/partial"
echo "Dir::Cache::Archives \"$archives\";" | sudo tee /etc/apt/apt.conf.d/99-zerostack-ci-archives >/dev/null
pnpm --dir web exec playwright install-deps "$@"
# apt ran as root; the cache step saves as the runner user.
sudo chown -R "$(id -u):$(id -g)" "$archives"
rm -rf "$archives/partial" "$archives/lock"
pnpm --dir web exec playwright install "$@"
