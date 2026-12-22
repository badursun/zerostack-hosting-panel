#!/usr/bin/env bash
# Verify the systemd units on a Linux host with systemd-analyze (CI runs this on Linux).
# The units are checked in a temporary root with stub targets and a placeholder binary, so the
# host's /usr/local/bin and /etc are not touched and no service is started.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
command -v systemd-analyze >/dev/null 2>&1 || {
  echo "systemd-check: systemd-analyze is not available (this check runs on Linux)" >&2
  exit 1
}

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/usr/local/bin" "$TMP/etc/systemd/system" "$TMP/etc/zerostack" "$TMP/usr/lib/systemd/system"
for target in sysinit basic multi-user network network-online; do
  printf '[Unit]\nDescription=stub\n' >"$TMP/usr/lib/systemd/system/$target.target"
done
cp "$ROOT/deploy/systemd/"*.service "$TMP/etc/systemd/system/"
printf '#!/bin/sh\nexit 0\n' >"$TMP/usr/local/bin/zerostack"
chmod 755 "$TMP/usr/local/bin/zerostack"
: >"$TMP/etc/zerostack/zerostack.env"

systemd-analyze verify --root="$TMP" \
  /etc/systemd/system/zerostack-control.service \
  /etc/systemd/system/zerostack-origin.service

# The properties P9/P10 rely on must stay in the units.
unit="$ROOT/deploy/systemd"
for svc in zerostack-control.service zerostack-origin.service; do
  grep -qx 'RestartForceExitStatus=75' "$unit/$svc" || { echo "$svc: RestartForceExitStatus=75 missing" >&2; exit 1; }
  grep -qx 'Restart=on-failure' "$unit/$svc" || { echo "$svc: Restart=on-failure missing" >&2; exit 1; }
  grep -qx 'ProtectSystem=strict' "$unit/$svc" || { echo "$svc: ProtectSystem=strict missing" >&2; exit 1; }
  ! grep -q '^DynamicUser=' "$unit/$svc" || { echo "$svc: DynamicUser must not be used (see deploy/systemd/README.md)" >&2; exit 1; }
done
grep -qx 'ReadOnlyPaths=/var/lib/zerostack' "$unit/zerostack-origin.service" || { echo "origin must mount the data directory read-only (ReadOnlyPaths)" >&2; exit 1; }
grep -qx 'ReadWritePaths=/var/lib/zerostack' "$unit/zerostack-control.service" || { echo "control needs read-write access to the data directory" >&2; exit 1; }
echo "systemd units verified"
