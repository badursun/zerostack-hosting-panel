#!/usr/bin/env bash
# Every release carries its "What's new" list: the panel shows it once after an update, and it
# tells what changed since the release before (owner's rule). This refuses a release whose list is
# missing, is not in English and Turkish, does not have 3–6 items, or repeats an item of the
# previous release's list.
#
# Usage:
#   scripts/check-whats-new.sh v0.2.0        a release tag (v0.2.0-rc.1 needs the 0.2.0 list)
#   scripts/check-whats-new.sh --changelog   the newest version heading of CHANGELOG.md (pull
#                                            requests to main)
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
lists=${WHATSNEW_DIR:-$root/web/src/whatsnew} # both overridable for scripts/check-whats-new-test.sh
changelog=${CHANGELOG_FILE:-$root/CHANGELOG.md}
arg=${1:?usage: $0 vX.Y.Z[-rc.N] | --changelog}

if [ "$arg" = --changelog ]; then
  version=$(sed -n 's/^## \[\([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\)\].*/\1/p' "$changelog" | head -n 1)
  if [ -z "$version" ]; then
    echo "check-whats-new: CHANGELOG.md has no version heading" >&2
    exit 1
  fi
else
  if [[ ! $arg =~ ^v?([0-9]+\.[0-9]+\.[0-9]+)(-rc\.[0-9]+)?$ ]]; then
    echo "check-whats-new: $arg is not a release version" >&2
    exit 1
  fi
  version=${BASH_REMATCH[1]}
fi

python3 - "$lists" "$version" <<'PY'
import json, os, sys

folder, version = sys.argv[1], sys.argv[2]

def key(v):
    return tuple(int(x) for x in v.split("."))

# The lists start with 0.2.0; older releases have none.
if key(version) < (0, 2, 0):
    sys.exit(0)

def fail(msg):
    print(f"check-whats-new: {msg} (see the release checklist)", file=sys.stderr)
    sys.exit(1)

def load(v):
    with open(os.path.join(folder, v + ".json"), encoding="utf-8") as f:
        return json.load(f)

path = os.path.join(folder, version + ".json")
if not os.path.isfile(path):
    fail(f"web/src/whatsnew/{version}.json is missing; every release adds its list")
try:
    entry = load(version)
except ValueError as e:
    fail(f"web/src/whatsnew/{version}.json is not valid JSON: {e}")
for lang in ("en", "tr"):
    items = entry.get(lang)
    if not isinstance(items, list) or not all(isinstance(i, str) and i.strip() for i in items):
        fail(f"{version}: the {lang} list is missing or has empty items")
    if not 3 <= len(items) <= 6:
        fail(f"{version}: the {lang} list has {len(items)} items, 3 to 6 are allowed")

older = sorted(
    (n[:-5] for n in os.listdir(folder) if n.endswith(".json") and n[:-5].count(".") == 2 and key(n[:-5]) < key(version)),
    key=key,
)
if older:
    previous = load(older[-1])
    for lang in ("en", "tr"):
        before = {" ".join(i.split()).lower() for i in previous.get(lang, [])}
        for item in entry[lang]:
            if " ".join(item.split()).lower() in before:
                fail(f"{version}: this {lang} item repeats the {older[-1]} list; say what changed since then: {item}")
PY
