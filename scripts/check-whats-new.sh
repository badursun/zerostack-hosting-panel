#!/usr/bin/env bash
# Refuses a release without its "What's new" list: the panel shows that list once after an update.
# Usage: scripts/check-whats-new.sh v0.2.0   (a release candidate v0.2.0-rc.1 needs the 0.2.0 list)
set -euo pipefail
version=${1:?usage: $0 vX.Y.Z[-rc.N]}
if [[ ! $version =~ ^v?([0-9]+\.[0-9]+\.[0-9]+)(-rc\.[0-9]+)?$ ]]; then
  echo "check-whats-new: $version is not a release version" >&2
  exit 1
fi
file="$(dirname "$0")/../web/src/whatsnew/${BASH_REMATCH[1]}.json"
if [ ! -f "$file" ]; then
  echo "check-whats-new: web/src/whatsnew/${BASH_REMATCH[1]}.json is missing; every release adds its list (see the release checklist)" >&2
  exit 1
fi
