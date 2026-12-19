#!/usr/bin/env bash
# Runs TestDiskFullDeleteSiteThenGcFreesSpace on a small Linux tmpfs where writes really
# fail with ENOSPC. The ordinary unit run skips this test; the CI integration job runs it
# through `make disk-full-test` so a regression of the reserve or cleanup cannot slip by.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
SIZE_MB=${ZEROSTACK_DISK_FULL_TMPFS_MB:-32}

if [ "$(uname -s)" != "Linux" ]; then
	echo "disk-full-test needs Linux: it mounts a small tmpfs (run it in the CI integration job)" >&2
	exit 1
fi
if [ "$(id -u)" -eq 0 ]; then
	SUDO=()
else
	SUDO=(sudo)
fi
if ! command -v mount >/dev/null 2>&1; then
	echo "disk-full-test needs mount and a Linux tmpfs" >&2
	exit 1
fi

WORK=$(mktemp -d)
MOUNT="$WORK/disk"
mkdir -p "$MOUNT"
cleanup() {
	"${SUDO[@]}" umount "$MOUNT" >/dev/null 2>&1 || "${SUDO[@]}" umount -l "$MOUNT" >/dev/null 2>&1 || true
	rm -rf "$WORK"
}
trap cleanup EXIT

"${SUDO[@]}" mount -t tmpfs -o "size=${SIZE_MB}m" tmpfs "$MOUNT"
"${SUDO[@]}" chown "$(id -u):$(id -g)" "$MOUNT"
if ! mountpoint -q "$MOUNT"; then
	echo "disk-full-test: $MOUNT is not a mount point" >&2
	exit 1
fi

cd "$ROOT"
ZEROSTACK_DISK_FULL_TEST_DIR="$MOUNT/data" \
	go test -tags nodynamic -count=1 -v -run '^TestDiskFullDeleteSiteThenGcFreesSpace$' ./internal/control
