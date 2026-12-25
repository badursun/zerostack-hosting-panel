#!/usr/bin/env bash
# Runs scripts/clean-local.sh against a throwaway copy: a fake checkout with build output and
# files that must stay, temporary roots, and sibling worktrees in each state. Docker is skipped.
set -euo pipefail
SCRIPT="$(cd "$(dirname "$0")" && pwd)/clean-local.sh"
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
T=$(cd "$T" && pwd -P)
fail() { echo "clean-local-test: $*" >&2; exit 1; }

g() { git -c user.name=test -c user.email=test@example.com -c init.defaultBranch=develop "$@"; }

R="$T/ZeroStack"
mkdir -p "$R/scripts"
cp "$SCRIPT" "$R/scripts/clean-local.sh"
echo "module github.com/badursun/zerostack-hosting-panel" >"$R/go.mod"
printf '.project/\n/bin/\n/dist/\nweb/\ninternal/webui/dist/\ndocs/\nCLAUDE.md\n' >"$R/.gitignore"
g -C "$R" init -q
g -C "$R" add -A
g -C "$R" commit -qm init
g -C "$R" update-ref refs/remotes/origin/develop HEAD

# Must go.
for d in bin dist internal/webui/dist web/dist web/test-results web/playwright-report web/blob-report; do
  mkdir -p "$R/$d" && echo x >"$R/$d/f"
done
# Must stay.
for d in web/node_modules .project .secret docs web/src; do
  mkdir -p "$R/$d" && echo keep >"$R/$d/f"
done
echo keep >"$R/CLAUDE.md"

T1="$T/tmp1" T2="$T/tmp2"
mkdir -p "$T1/zerostack-final-check.abc/data" "$T2/zerostack-user-test-1" "$T1/other-project" "$T2/zerostack-fresh.x"
echo x >"$T1/zerostack-final-check.abc/data/db"
echo keep >"$T1/other-project/f"
echo keep >"$T1/zerostack-check.lock"
mkdir -p "$T1/zerostack-held.lock"
ln -s "$T1/other-project" "$T1/zerostack-link"
touch -t 202601010000 "$T1/zerostack-final-check.abc" "$T1/zerostack-final-check.abc/data" \
  "$T1/zerostack-final-check.abc/data/db" "$T2/zerostack-user-test-1"
echo now >"$T2/zerostack-fresh.x/f" # changed just now: kept

# Worktrees: merged, fresh from develop, merged but changed, not merged, merged with notes.
wt() { g -C "$R" worktree add -q -b "$2" "$T/$1" refs/remotes/origin/develop; }
commit_in() { echo "$2" >"$1/$2"; g -C "$1" add "$2"; g -C "$1" commit -qm "$2"; }
wt ZeroStack-merged feat/merged
commit_in "$T/ZeroStack-merged" merged.txt
mkdir -p "$T/ZeroStack-merged/web/node_modules" && echo x >"$T/ZeroStack-merged/web/node_modules/f" # ignored: goes with it
wt ZeroStack-notes feat/notes
commit_in "$T/ZeroStack-notes" notes.txt
mkdir -p "$T/ZeroStack-notes/.project"
echo p >"$T/ZeroStack-notes/.project/private-patterns.txt"
echo n >"$T/ZeroStack-notes/.project/notes.md"
wt ZeroStack-dirty feat/dirty
commit_in "$T/ZeroStack-dirty" dirty.txt
for b in feat/merged feat/notes feat/dirty; do g -C "$R" merge -q --no-ff -m "merge $b" "$b"; done
g -C "$R" update-ref refs/remotes/origin/develop HEAD
echo wip >"$T/ZeroStack-dirty/wip.txt"
wt ZeroStack-fresh feat/fresh
wt ZeroStack-open feat/open
commit_in "$T/ZeroStack-open" open.txt
mkdir -p "$T/ZeroStack-plain"

run() { (cd "$T" && CLEAN_LOCAL_TMPDIRS="$T1 $T2" CLEAN_LOCAL_DOCKER=0 CLEAN_LOCAL_CHECK_LOCK="$T/check.lock" "$R/scripts/clean-local.sh" "$@"); }

out=$(run)
echo "$out" | grep -q "would remove .*web/dist" || fail "dry run does not list web/dist: $out"
echo "$out" | grep -q "would free" || fail "no summary line: $out"
[ -d "$R/web/dist" ] && [ -d "$T1/zerostack-final-check.abc" ] && [ -d "$T/ZeroStack-merged" ] ||
  fail "the dry run removed something"

# While a check holds its lock, the checkout's output stays.
if command -v lsof >/dev/null 2>&1; then
  out=$( (exec 9>"$T/check.lock"; run --apply) )
  [ -d "$R/web/dist" ] || fail "output removed while a check held the lock: $out"
  echo "$out" | grep -q "a check holds" || fail "lock reason missing: $out"
fi

out=$(run --apply)
echo "$out" | grep -q "^freed " || fail "no freed line: $out"
for d in bin dist internal/webui/dist web/dist web/test-results web/playwright-report web/blob-report; do
  [ ! -e "$R/$d" ] || fail "$d is still there"
done
for f in web/node_modules/f .project/f .secret/f docs/f web/src/f CLAUDE.md go.mod; do
  [ -f "$R/$f" ] || fail "$f was removed"
done
[ ! -e "$T1/zerostack-final-check.abc" ] || fail "an old temporary directory is still there"
[ ! -e "$T2/zerostack-user-test-1" ] || fail "an old user-test directory is still there"
[ -f "$T2/zerostack-fresh.x/f" ] || fail "a recently changed temporary directory was removed"
[ -f "$T1/other-project/f" ] || fail "another project's temporary directory was removed"
[ -f "$T1/zerostack-check.lock" ] && [ -d "$T1/zerostack-held.lock" ] || fail "a lock was removed"
[ -L "$T1/zerostack-link" ] || fail "a link was removed"
[ ! -e "$T/ZeroStack-merged" ] || fail "the merged worktree is still there"
! g -C "$R" rev-parse -q --verify refs/heads/feat/merged >/dev/null || fail "the merged branch is still there"
for w in notes dirty fresh open plain; do
  [ -d "$T/ZeroStack-$w" ] || fail "worktree ZeroStack-$w was removed"
done
echo "$out" | grep -q "ZeroStack-notes: has notes" || fail "notes reason missing: $out"
echo "$out" | grep -q "ZeroStack-dirty: feat/dirty has changes" || fail "dirty reason missing: $out"
echo "$out" | grep -q "ZeroStack-fresh: feat/fresh has no commits of its own" || fail "fresh reason missing: $out"
echo "$out" | grep -q "ZeroStack-open: feat/open is not merged" || fail "open reason missing: $out"
echo "$out" | grep -q "ZeroStack-plain: not a worktree" || fail "plain reason missing: $out"

# The guard refuses a checkout that is not ZeroStack's.
echo "module example.com/other" >"$R/go.mod"
if run >/dev/null 2>&1; then fail "ran outside a ZeroStack checkout"; fi

echo "clean-local-test: ok"
