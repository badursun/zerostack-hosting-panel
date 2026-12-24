#!/usr/bin/env bash
# Tests scripts/check-whats-new.sh on made-up lists.
set -euo pipefail
check="$(dirname "$0")/check-whats-new.sh"
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
export WHATSNEW_DIR="$dir/lists" CHANGELOG_FILE="$dir/CHANGELOG.md"
mkdir "$dir/lists"
list() { # version, then en items joined by |, then tr items joined by |
  python3 -c 'import json,sys; print(json.dumps({"en": sys.argv[2].split("|"), "tr": sys.argv[3].split("|")}))' "$@" >"$dir/lists/$1.json"
}
pass() { "$check" "$@" 2>/dev/null || { echo "FAIL: expected $* to pass"; exit 1; }; }
refuse() { if "$check" "$@" 2>/dev/null; then echo "FAIL: expected $* to be refused"; exit 1; fi; }

list 0.2.0 "a|b|c" "x|y|z"
printf '## [Unreleased]\n\n## [0.2.0] - 2026-12-30\n' >"$CHANGELOG_FILE"
pass --changelog
pass v0.2.0
pass v0.2.0-rc.1
refuse v0.3.0 # no list
printf '## [0.1.0] - 2026-12-23\n' >"$CHANGELOG_FILE"
pass --changelog # releases before the lists began
printf '## [Unreleased]\n' >"$CHANGELOG_FILE"
refuse --changelog

list 0.3.0 "d|e|f" "u|v|w"
pass v0.3.0
list 0.3.0 "d|e" "u|v|w"
refuse v0.3.0 # two items
list 0.3.0 "d|e|f|g|h|i|j" "u|v|w"
refuse v0.3.0 # seven items
python3 -c 'import json; print(json.dumps({"en": ["d","e","f"]}))' >"$dir/lists/0.3.0.json"
refuse v0.3.0 # no Turkish
list 0.3.0 "d|e|  B " "u|v|w"
refuse v0.3.0 # repeats an item of 0.2.0
echo '{' >"$dir/lists/0.3.0.json"
refuse v0.3.0 # not JSON
echo "check-whats-new-test: ok"
