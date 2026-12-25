#!/usr/bin/env bash
# Lists, and with --apply removes, ZeroStack's own local build and test leftovers:
#   - build and test output in this checkout (all of it is made again by the build);
#   - temporary directories our scripts create (zerostack-* in $TMPDIR and /tmp);
#   - local Docker images our scripts build, removed by name (never a prune);
#   - sibling worktrees ../ZeroStack-* that are clean and whose branch is merged into
#     origin/develop.
# Anything else is never touched: web/node_modules, .project/, .secret/, docs/, CLAUDE.md, the Go
# and Playwright caches. Every removal goes through remove_path, which accepts only the patterns
# above. The default is a dry run.
#
#   scripts/clean-local.sh            # what would go, with sizes
#   scripts/clean-local.sh --apply    # remove it
#
# Test hooks (scripts/clean-local-test.sh): CLEAN_LOCAL_TMPDIRS replaces the temporary roots,
# CLEAN_LOCAL_CHECK_LOCK the check lock; CLEAN_LOCAL_DOCKER=0 skips Docker. CLEAN_LOCAL_MIN_AGE
# (minutes, default 30) keeps temporary directories that changed more recently.
set -euo pipefail

APPLY=0
case "${1:-}" in
  --apply) APPLY=1 ;;
  "" | --dry-run) ;;
  -h | --help) sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
  *) echo "usage: $0 [--apply]" >&2; exit 2 ;;
esac

ROOT=$(cd "$(dirname "$0")/.." && pwd -P)
MODULE=github.com/badursun/zerostack-hosting-panel
if ! head -n 1 "$ROOT/go.mod" 2>/dev/null | grep -qx "module $MODULE"; then
  echo "clean-local: $ROOT is not a ZeroStack checkout" >&2
  exit 1
fi
# The lock the checks take with lockf -k: never removed, never opened.
CHECK_LOCK=${CLEAN_LOCAL_CHECK_LOCK:-/tmp/zerostack-check.lock}
MIN_AGE=${CLEAN_LOCAL_MIN_AGE:-30}
case "$MIN_AGE" in '' | *[!0-9]*) echo "clean-local: CLEAN_LOCAL_MIN_AGE must be minutes" >&2; exit 2 ;; esac

if [ -n "${CLEAN_LOCAL_TMPDIRS+x}" ]; then
  TMP_ROOTS=$CLEAN_LOCAL_TMPDIRS
else
  TMP_ROOTS="${TMPDIR:-/tmp} /tmp"
fi
# Absolute, without a trailing slash, each once.
roots=
for r in $TMP_ROOTS; do
  [ -d "$r" ] || continue
  r=$(cd "$r" && pwd -P)
  case " $roots " in *" $r "*) ;; *) roots="$roots $r" ;; esac
done
TMP_ROOTS=$roots

REPO_OUTPUTS="bin dist internal/webui/dist web/dist web/test-results web/playwright-report web/blob-report"
# Images the scripts and the Makefile build: zerostack:dev, zerostack:install-smoke, zs-e2e:*,
# zs-recovery:*, zs-rehearsal:*, zs-systemd-base:*.
IMAGE_REPOS="zerostack zs-e2e zs-recovery zs-rehearsal zs-systemd-base"

IMG_TALLY=$(mktemp)
WT_LIST=$(mktemp)
trap 'rm -f "$IMG_TALLY" "$WT_LIST"' EXIT

freed_kb=0
would=0
kept=0

human() { # kilobytes -> short size
  awk -v k="$1" 'BEGIN { s="KMGT"; i=1; while (k >= 1024 && i < 4) { k /= 1024; i++ } printf (i == 1 ? "%d%sB" : "%.1f%sB"), k, substr(s, i, 1) }'
}
size_kb() { du -sk "$1" 2>/dev/null | awk '{print $1+0}'; }
note_kept() { kept=$((kept + 1)); printf '  kept  %s: %s\n' "$1" "$2"; }

# The guard: true only for a path one of the patterns above allows.
allowed() {
  local p=$1 o r base
  case "$p" in '' | / | //* | *..* | *'*'*) return 1 ;; esac
  case "$p" in /*) ;; *) return 1 ;; esac
  [ "$p" != "$CHECK_LOCK" ] || return 1
  for o in $REPO_OUTPUTS; do [ "$p" = "$ROOT/$o" ] && return 0; done
  base=${p##*/}
  case "$base" in *.lock) return 1 ;; esac
  for r in $TMP_ROOTS; do
    case "$p" in "$r"/zerostack-*) [ "${p%/*}" = "$r" ] && [ -d "$p" ] && [ ! -L "$p" ] && return 0 ;; esac
  done
  return 1
}

remove_path() { # path label
  local p=$1 kb
  if ! allowed "$p"; then
    echo "clean-local: refusing to remove $p (not on the allow-list)" >&2
    exit 1
  fi
  kb=$(size_kb "$p")
  if [ "$APPLY" = 1 ]; then
    rm -rf -- "$p"
    printf '  removed %8s  %s\n' "$(human "$kb")" "$2"
  else
    printf '  would remove %8s  %s\n' "$(human "$kb")" "$2"
  fi
  freed_kb=$((freed_kb + kb))
  would=$((would + 1))
}

# A process holding the check lock means a check runs now and may be building.
check_running() {
  command -v lsof >/dev/null 2>&1 || return 1
  [ -e "$CHECK_LOCK" ] || return 1
  lsof -t -- "$CHECK_LOCK" >/dev/null 2>&1
}

# Working directories of this user's processes, one per line.
cwds() {
  command -v lsof >/dev/null 2>&1 || return 0
  lsof -a -u "$(id -u)" -d cwd -Fn 2>/dev/null | sed -n 's/^n//p'
}
CWDS=$(cwds)
in_use() { # dir: a process works inside it
  printf '%s\n' "$CWDS" | awk -v d="$1" 'index($0, d) == 1 && (length($0) == length(d) || substr($0, length(d) + 1, 1) == "/") { f=1 } END { exit !f }'
}

echo "Build and test output in $ROOT"
if check_running; then
  note_kept "$ROOT" "a check holds $CHECK_LOCK"
else
  for o in $REPO_OUTPUTS; do
    [ -e "$ROOT/$o" ] && remove_path "$ROOT/$o" "$o"
  done
fi

echo "Temporary directories"
for r in $TMP_ROOTS; do
  for p in "$r"/zerostack-*; do
    [ -e "$p" ] || continue
    case "$p" in *.lock) continue ;; esac
    [ -d "$p" ] && [ ! -L "$p" ] || continue
    if in_use "$p"; then
      note_kept "$p" "a process works in it"
    elif [ "$MIN_AGE" -gt 0 ] && [ -n "$(find "$p" -mmin "-$MIN_AGE" -print 2>/dev/null | head -n 1)" ]; then
      note_kept "$p" "changed in the last $MIN_AGE minutes"
    elif command -v lsof >/dev/null 2>&1 && [ -n "$(lsof -t +D "$p" 2>/dev/null | head -n 1)" ]; then
      note_kept "$p" "a process has a file open in it"
    else
      remove_path "$p" "$p"
    fi
  done
done

echo "Docker images"
if [ "${CLEAN_LOCAL_DOCKER:-1}" = 0 ]; then
  echo "  skipped"
elif ! command -v docker >/dev/null 2>&1 || ! docker info >/dev/null 2>&1; then
  echo "  skipped: Docker is not running"
else
  used=$(docker ps -aq | while read -r c; do docker inspect --format '{{.Image}}' "$c" 2>/dev/null; done)
  for repo in $IMAGE_REPOS; do
    docker image ls --format '{{.Repository}}:{{.Tag}}' "$repo" 2>/dev/null | while read -r ref; do
      case "$ref" in *:'<none>' | '') continue ;; esac
      id=$(docker image inspect --format '{{.Id}}' "$ref")
      if printf '%s\n' "$used" | grep -qx "$id"; then
        printf '  kept  %s: a container uses it\n' "$ref"
        continue
      fi
      bytes=$(docker image inspect --format '{{.Size}}' "$ref")
      if [ "$APPLY" = 1 ]; then
        docker rmi "$ref" >/dev/null
        printf '  removed %8s  %s\n' "$(human $((bytes / 1024)))" "$ref"
      else
        printf '  would remove %8s  %s\n' "$(human $((bytes / 1024)))" "$ref"
      fi
      echo "$((bytes / 1024))" >>"$IMG_TALLY"
    done
  done
fi

echo "Sibling worktrees"
COMMON=$(git -C "$ROOT" rev-parse --path-format=absolute --git-common-dir)
MAIN=$(cd "$COMMON/.." && pwd -P)
PARENT=$(cd "$MAIN/.." && pwd -P)
SELF=$(git -C "$ROOT" rev-parse --show-toplevel)
SELF=$(cd "$SELF" && pwd -P)
if ! git -C "$ROOT" rev-parse -q --verify refs/remotes/origin/develop >/dev/null; then
  echo "  skipped: no origin/develop"
else
  # On develop's first-parent line sit only develop's own commits and the merges of pull
  # requests. A branch tip there has no commits of its own (a branch just made from develop):
  # it is someone's new work, not merged work.
  FIRST_PARENT=$(git -C "$ROOT" rev-list --first-parent refs/remotes/origin/develop)
  listed=
  wt=
  git -C "$ROOT" worktree list --porcelain >"$WT_LIST"
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      "worktree "*) wt=${line#worktree } ;;
      "") wt= ;;
    esac
    case "$line" in "worktree "*) ;; *) continue ;; esac
    path=$(cd "$wt" 2>/dev/null && pwd -P) || continue
    [ "${path%/*}" = "$PARENT" ] || continue
    case "${path##*/}" in ZeroStack-*) ;; *) continue ;; esac
    [ "$path" != "$MAIN" ] || continue
    listed="$listed $path"
    name=${path##*/}
    if [ "$path" = "$SELF" ]; then note_kept "$name" "this checkout"; continue; fi
    branch=$(git -C "$path" symbolic-ref -q --short HEAD || true)
    if [ -z "$branch" ]; then note_kept "$name" "no branch (detached)"; continue; fi
    if [ -n "$(git -C "$path" status --porcelain 2>/dev/null)" ]; then note_kept "$name" "$branch has changes"; continue; fi
    tip=$(git -C "$path" rev-parse HEAD)
    if ! git -C "$ROOT" merge-base --is-ancestor "$tip" refs/remotes/origin/develop; then
      note_kept "$name" "$branch is not merged into origin/develop"; continue
    fi
    if printf '%s\n' "$FIRST_PARENT" | grep -qx "$tip"; then
      note_kept "$name" "$branch has no commits of its own yet"; continue
    fi
    if [ -d "$path/.project" ] && [ -n "$(find "$path/.project" -type f ! -name private-patterns.txt -print 2>/dev/null | head -n 1)" ]; then
      note_kept "$name" "has notes in .project/"; continue
    fi
    if in_use "$path"; then note_kept "$name" "a process works in it"; continue; fi
    kb=$(size_kb "$path")
    if [ "$APPLY" = 1 ]; then
      if git -C "$ROOT" worktree remove "$path"; then
        git -C "$ROOT" branch -d "$branch" >/dev/null 2>&1 || echo "  note: branch $branch was kept"
        printf '  removed %8s  %s (%s)\n' "$(human "$kb")" "$name" "$branch"
      else
        note_kept "$name" "git worktree remove refused"; continue
      fi
    else
      printf '  would remove %8s  %s (%s)\n' "$(human "$kb")" "$name" "$branch"
    fi
    freed_kb=$((freed_kb + kb))
    would=$((would + 1))
  done <"$WT_LIST"
  for d in "$PARENT"/ZeroStack-*; do
    [ -d "$d" ] || continue
    d=$(cd "$d" && pwd -P)
    case " $listed " in *" $d "*) ;; *) note_kept "${d##*/}" "not a worktree of this repository" ;; esac
  done
fi

img_kb=$(awk '{ s += $1 } END { print s+0 }' "$IMG_TALLY")
img_n=$(wc -l <"$IMG_TALLY" | tr -d ' ')
freed_kb=$((freed_kb + img_kb))
would=$((would + img_n))
if [ "$APPLY" = 1 ]; then
  echo "freed $(human "$freed_kb") ($would removed, $kept kept)"
else
  echo "would free $(human "$freed_kb") ($would to remove, $kept kept); run with --apply to remove"
fi
