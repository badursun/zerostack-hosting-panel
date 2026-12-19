#!/usr/bin/env bash
# Helpers for scripts that call the panel API directly.
#
# Every whole-state write carries the version returned by its GET endpoint. Servers made
# before version checks do not return the field; in that case the body is sent unchanged so
# the same scripts also work against older binaries (which reject unknown JSON fields).
# Source this file, do not run it.

api_version() { # api_version <json> [dotted path] -> prints the string field, or nothing
  printf '%s' "$1" | python3 -c '
import json, sys
try:
    data = json.load(sys.stdin)
except Exception:
    data = None
for part in (sys.argv[1].split(".") if sys.argv[1] else []):
    if isinstance(data, dict):
        data = data.get(part)
    elif isinstance(data, list):
        try:
            data = data[int(part)]
        except (ValueError, IndexError):
            data = None
    else:
        data = None
if isinstance(data, str):
    sys.stdout.write(data)
' "${2:-}"
}

api_with_version() { # api_with_version <json object> <version> [field=version] -> prints body
  python3 - "$1" "$2" "${3:-version}" <<'PY'
import json, sys
body, version, field = sys.argv[1], sys.argv[2], sys.argv[3]
if not version.strip():
    sys.stdout.write(body)
    raise SystemExit(0)
data = json.loads(body) if body.strip() else {}
if not isinstance(data, dict):
    raise SystemExit("api_with_version: body is not a JSON object")
data[field] = version
json.dump(data, sys.stdout, ensure_ascii=False, separators=(",", ":"))
PY
}
