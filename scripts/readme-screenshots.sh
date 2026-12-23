#!/usr/bin/env bash
# Takes the README screenshots again (assets/screenshots/*.webp, English and Turkish) from the
# panel in this checkout: `make screenshots`. Needs `make deps` and Playwright's Chromium.
set -euo pipefail
exec "$(dirname "$0")/sample-panel.sh" node scripts/readme-screenshots.mjs
