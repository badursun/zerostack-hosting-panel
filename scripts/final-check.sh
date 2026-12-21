#!/usr/bin/env bash
# Run the complete local verification pass once: build prerequisites, checks, smoke tests,
# all Playwright projects, the Docker Compose/systemd rehearsals and the private-data scan.
#
# Independent jobs run together up to FINAL_CHECK_JOBS (default 4). The Docker rehearsals
# share one lane and run one after another because they own fixed container/project names.
# A failed job never stops the remaining jobs; the script exits non-zero if any step failed.
# Every step, including a skipped disk-full-test on non-Linux hosts, appears in the final table.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)

now_ms() { python3 -c 'import time; print(int(time.time() * 1000))'; }

format_ms() {
  awk -v ms="$1" 'BEGIN {
    s = ms / 1000
    if (s < 60) printf "%.1fs", s
    else printf "%dm%04.1fs", int(s / 60), s - int(s / 60) * 60
  }'
}

record_result() { # record_result <id> <status> <ms> <note>
  local id=$1 status=$2 ms=$3 note=$4
  printf '%s\n' "$status" > "$RESULTS/$id.status"
  printf '%s\n' "$ms" > "$RESULTS/$id.ms"
  printf '%s\n' "$note" > "$RESULTS/$id.note"
}

run_cmd() { # run_cmd <id> <label> <command...>
  local id=$1 label=$2
  shift 2
  local log="$LOGS/$id.log" start end code status note ms
  start=$(now_ms)
  if ( cd "$ROOT" && "$@" ) >"$log" 2>&1; then
    code=0
  else
    code=$?
  fi
  end=$(now_ms)
  ms=$((end - start))
  if [ "$code" -eq 0 ]; then
    status=PASS note=""
  else
    status=FAIL note="exit $code"
  fi
  record_result "$id" "$status" "$ms" "$note"
  return 0
}

run_with_env() { # run_with_env <id> <label> <env-file> <command...>
  local id=$1 label=$2 envfile=$3
  shift 3
  local log="$LOGS/$id.log" start end code status note ms
  start=$(now_ms)
  if ( cd "$ROOT" && . "$envfile" && unset CI && "$@" ) >"$log" 2>&1; then
    code=0
  else
    code=$?
  fi
  end=$(now_ms)
  ms=$((end - start))
  if [ "$code" -eq 0 ]; then
    status=PASS note=""
  else
    status=FAIL note="exit $code"
  fi
  record_result "$id" "$status" "$ms" "$note"
  return 0
}

safe_name() { printf '%s' "$1" | sed 's/[^A-Za-z0-9._-]/_/g'; }

job_disk_full() {
  local host
  host=$(uname -s)
  if [ "$host" != Linux ]; then
    record_result disk-full-test SKIP 0 "needs Linux tmpfs (host is $host)"
    return 0
  fi
  run_cmd disk-full-test "disk-full-test" make disk-full-test
}

job_docker() {
  # These own fixed Docker project/container names (zs-rehearsal, zs-systemd, ...), so they
  # run one after another in this single worker. Each still records its own row.
  run_cmd install-smoke "install-smoke" make install-smoke
  run_cmd recovery-rehearsal "recovery-rehearsal" make recovery-rehearsal
  run_cmd e2e-compose "e2e-compose" make e2e-compose
  run_cmd update-rehearsal "update-rehearsal" make update-rehearsal
  run_cmd systemd-rehearsal "systemd-rehearsal" make systemd-rehearsal
}

job_pickers() {
  run_with_env e2e-pickers "e2e: pickers (all projects)" "$PORTS/pickers.env" \
    pnpm --dir web exec playwright test -c playwright.pickers.config.ts --output="$PW_OUT/e2e-pickers"
}

job_e2e_project() { # job_e2e_project <id>  (id is e2e-<safe project name>)
  local id=$1
  local safe=${id#e2e-}
  local project
  project=$(cat "$PORTS/$safe.name")
  run_with_env "$id" "e2e: $project" "$PORTS/$safe.env" \
    pnpm --dir web exec playwright test --project="$project" --output="$PW_OUT/$safe"
}

run_job() {
  local id=$1
  case "$id" in
    docker) job_docker ;;
    check) run_cmd check "make check" make check ;;
    # `make deps build` already ran once before the pool. Mark build as already made so
    # `make smoke` does not rebuild web/dist while `make check` is building it too.
    smoke) run_cmd smoke "smoke" make -o build smoke ;;
    scan-private) run_cmd scan-private "scan-private" scripts/scan-private.sh ;;
    disk-full-test) job_disk_full ;;
    e2e-pickers) job_pickers ;;
    e2e-*) job_e2e_project "$id" ;;
    *) record_result "$id" FAIL 0 "unknown job" ;;
  esac
}

label_for() {
  case "$1" in
    prepare) echo "prepare (deps + build)" ;;
    check) echo "make check" ;;
    smoke) echo "smoke" ;;
    install-smoke) echo "install-smoke" ;;
    recovery-rehearsal) echo "recovery-rehearsal" ;;
    e2e-compose) echo "e2e-compose" ;;
    update-rehearsal) echo "update-rehearsal" ;;
    systemd-rehearsal) echo "systemd-rehearsal" ;;
    disk-full-test) echo "disk-full-test" ;;
    e2e-pickers) echo "e2e: pickers (all projects)" ;;
    e2e-*) echo "e2e: ${1#e2e-}" ;;
    scan-private) echo "scan-private" ;;
    *) echo "$1" ;;
  esac
}

# Internal mode: one job in its own process, started by the xargs pool below. This avoids
# several workers reading a shared queue and keeps every job's result file independent.
if [ "${1:-}" = "--run-job" ]; then
  WORK=${FINAL_CHECK_WORK:?}
  RESULTS="$WORK/results"
  LOGS="$WORK/logs"
  PORTS="$WORK/ports"
  PW_OUT="$WORK/playwright"
  run_job "${2:?}"
  exit 0
fi

MAX_JOBS=${FINAL_CHECK_JOBS:-4}
case "$MAX_JOBS" in
  ''|*[!0-9]*|0) echo "final-check: FINAL_CHECK_JOBS must be a positive integer" >&2; exit 2 ;;
esac

WORK=$(mktemp -d "${TMPDIR:-/tmp}/zerostack-final-check.XXXXXX")
RESULTS="$WORK/results"
LOGS="$WORK/logs"
PORTS="$WORK/ports"
PW_OUT="$WORK/playwright"
mkdir -p "$RESULTS" "$LOGS" "$PORTS" "$PW_OUT"

# Build once before the pool so every Playwright project and smoke use the same binary and
# no two jobs race on web/dist or internal/webui/dist.
run_cmd prepare "prepare (make deps build)" make deps build

# Discover every project in the main Playwright config. The picker config runs as one step
# because its webServer builds a shared temp directory.
PROJECTS_RAW=$(cd "$ROOT" && pnpm --dir web exec playwright test --list --reporter=json 2>/dev/null \
  | python3 -c 'import json,sys
try:
    d=json.load(sys.stdin)
    print("\n".join(p["name"] for p in d["config"]["projects"]))
except Exception:
    pass' 2>/dev/null || true)
if [ -z "$PROJECTS_RAW" ]; then
  echo "final-check: could not list Playwright projects; using the known project list" >&2
  PROJECTS_RAW=$(printf '%s\n' desktop tablet phone-390 phone-360 webkit)
fi
PROJECTS=()
while IFS= read -r p; do
  [ -n "$p" ] && PROJECTS+=("$p")
done <<< "$PROJECTS_RAW"

# Each Playwright project gets five free localhost ports (control, origin, admin, forms,
# DNS responder) and the picker harness gets one. All sockets stay bound in Python until
# every port is chosen.
PORT_LINES=$(python3 - "${#PROJECTS[@]}" "${PROJECTS[@]}" <<'PY'
import socket, sys
projects = sys.argv[2:]
socks = []
ports = []
for _ in range(len(projects) * 5 + 1):
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.bind(("127.0.0.1", 0))
    socks.append(s)
    ports.append(s.getsockname()[1])
for i, project in enumerate(projects):
    base = i * 5
    print(project, ports[base], ports[base + 1], ports[base + 2], ports[base + 3], ports[base + 4])
print("__pickers__", ports[-1], "", "", "", "")
for s in socks:
    s.close()
PY
)
while read -r name cp op ap fp dp; do
  [ -z "$name" ] && continue
  if [ "$name" = "__pickers__" ]; then
    printf 'export PICKERS_PORT=%s\n' "$cp" > "$PORTS/pickers.env"
  else
    safe=$(safe_name "$name")
    printf '%s\n' "$name" > "$PORTS/$safe.name"
    {
      printf 'export E2E_CONTROL_PORT=%s\n' "$cp"
      printf 'export E2E_ORIGIN_PORT=%s\n' "$op"
      printf 'export E2E_ADMIN_PORT=%s\n' "$ap"
      printf 'export E2E_FORMS_PORT=%s\n' "$fp"
      printf 'export E2E_DNS_PORT=%s\n' "$dp"
    } > "$PORTS/$safe.env"
  fi
done <<< "$PORT_LINES"

ORDER=(prepare check smoke install-smoke recovery-rehearsal e2e-compose update-rehearsal systemd-rehearsal disk-full-test)
JOBS=(docker check smoke scan-private disk-full-test e2e-pickers)
for p in "${PROJECTS[@]}"; do
  safe=$(safe_name "$p")
  ORDER+=("e2e-$safe")
  JOBS+=("e2e-$safe")
done
ORDER+=(e2e-pickers scan-private)
for job in "${JOBS[@]}"; do
  [ "$job" = docker ] && continue
  found=0
  for row in "${ORDER[@]}"; do
    if [ "$row" = "$job" ]; then
      found=1
      break
    fi
  done
  if [ "$found" -eq 0 ]; then
    echo "final-check: internal error: job '$job' is missing from the result table" >&2
    exit 2
  fi
done

workers=$MAX_JOBS
if [ "$workers" -gt "${#JOBS[@]}" ]; then
  workers=${#JOBS[@]}
fi

# xargs -P bounds the number of parallel jobs and blocks until every job has finished;
# each job runs this script in --run-job mode and writes only its own result and log.
export FINAL_CHECK_WORK="$WORK"
printf '%s\n' "${JOBS[@]}" | xargs -P "$workers" -n 1 bash "$0" --run-job || true

failed=0
printf '\n%-27s %-7s %9s  %s\n' "STEP" "RESULT" "DURATION" "NOTE"
printf '%-27s %-7s %9s  %s\n' "---------------------------" "-------" "---------" "----"
for id in "${ORDER[@]}"; do
  label=$(label_for "$id")
  if [ -f "$RESULTS/$id.status" ]; then
    status=$(cat "$RESULTS/$id.status")
    ms=$(cat "$RESULTS/$id.ms")
    note=$(cat "$RESULTS/$id.note")
  else
    status=FAIL
    ms=0
    note="no result recorded"
  fi
  [ "$status" = FAIL ] && failed=1
  printf '%-27s %-7s %9s  %s\n' "$label" "$status" "$(format_ms "$ms")" "$note"
done

if [ "$failed" -ne 0 ]; then
  printf '\nfinal-check: FAILED; step logs are in %s\n' "$LOGS" >&2
  exit 1
fi
printf '\nfinal-check: all steps passed\n'
rm -rf "$WORK"
