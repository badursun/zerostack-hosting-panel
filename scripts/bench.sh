#!/usr/bin/env bash
# P8 benchmark harness: builds origin, generates the deterministic sample store, runs the Go
# origin micro-benchmarks and a real local load run (30 s at c=100) plus a sustained soak run,
# then appends the measured numbers (never typed by hand) to docs/benchmarks.md.
#
# Usage: scripts/bench.sh            (BENCH_SECONDS=30, BENCH_SOAK_SECONDS=600, BENCH_SOAK_CONCURRENCY=20)
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

BENCH_SECONDS="${BENCH_SECONDS:-30}"
BENCH_SOAK_SECONDS="${BENCH_SOAK_SECONDS:-600}"
BENCH_SOAK_CONCURRENCY="${BENCH_SOAK_CONCURRENCY:-20}"
DATA="$(mktemp -d "${TMPDIR:-/tmp}/zerostack-bench.XXXXXX")"
OUT="$(mktemp -d "${TMPDIR:-/tmp}/zerostack-bench-out.XXXXXX")"
cleanup() {
  [ -n "${ORIGIN_PID:-}" ] && kill "$ORIGIN_PID" 2>/dev/null || true
  wait "${ORIGIN_PID:-}" 2>/dev/null || true
  rm -rf "$DATA" "$OUT"
}
trap cleanup EXIT

echo "== Go origin benchmarks =="
go test -run='^$' -bench=. -benchmem ./internal/origin | tee "$OUT/go-bench.txt"

echo "== Building origin and sample store =="
go build -o "$OUT/zerostack" ./cmd/zerostack
go run ./tools/samplesite -data "$DATA" >/dev/null

read -r ORIGIN_PORT ADMIN_PORT < <(python3 - <<'PY'
import socket
ports = []
for _ in range(2):
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    ports.append(s.getsockname()[1])
    s.close()
print(ports[0], ports[1])
PY
)
echo "== Starting origin on 127.0.0.1:$ORIGIN_PORT (admin $ADMIN_PORT) =="
ZEROSTACK_DATA_DIR="$DATA" ZEROSTACK_ORIGIN_ADDR="127.0.0.1:$ORIGIN_PORT" \
  ZEROSTACK_ORIGIN_ADMIN_ADDR="127.0.0.1:$ADMIN_PORT" ZEROSTACK_ORIGIN_RELOAD=1s \
  ZEROSTACK_LOG_FORMAT=text ZEROSTACK_LOG_LEVEL=warn \
  "$OUT/zerostack" origin >"$OUT/origin.log" 2>&1 &
ORIGIN_PID=$!
for _ in $(seq 1 100); do
  if curl -fsS "http://127.0.0.1:$ADMIN_PORT/healthz" >/dev/null 2>&1; then break; fi
  sleep 0.1
done
curl -fsS "http://127.0.0.1:$ADMIN_PORT/healthz" >/dev/null

echo "== Load run: ${BENCH_SECONDS}s c=100 =="
go run ./tools/benchload --upstream "http://127.0.0.1:$ORIGIN_PORT" --admin "http://127.0.0.1:$ADMIN_PORT" \
  --duration "${BENCH_SECONDS}s" --concurrency 100 --json >"$OUT/load.json"
echo "== Soak run: ${BENCH_SOAK_SECONDS}s c=${BENCH_SOAK_CONCURRENCY} =="
go run ./tools/benchload --upstream "http://127.0.0.1:$ORIGIN_PORT" --admin "http://127.0.0.1:$ADMIN_PORT" \
  --duration "${BENCH_SOAK_SECONDS}s" --concurrency "${BENCH_SOAK_CONCURRENCY}" --json >"$OUT/soak.json"

mkdir -p docs
[ -f docs/benchmarks.md ] || cat > docs/benchmarks.md <<'MD'
# Benchmarks

Measured by `scripts/bench.sh` (never written by hand). Each run appends one dated section.
The numbers measure the local origin process on this machine, not real users across the internet.

MD
python3 - "$OUT" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" <<'PY' >> docs/benchmarks.md
import json, os, platform, subprocess, sys
out, when = sys.argv[1], sys.argv[2]
def cmd(args):
    try:
        return subprocess.check_output(args, text=True, stderr=subprocess.DEVNULL).strip()
    except Exception:
        return ""
machine = platform.machine()
cpu = cmd(["sysctl", "-n", "machdep.cpu.brand_string"]) if platform.system() == "Darwin" else cmd(["sh", "-c", "grep -m1 'model name' /proc/cpuinfo | cut -d: -f2-"])
ram = cmd(["sysctl", "-n", "hw.memsize"]) if platform.system() == "Darwin" else cmd(["sh", "-c", "grep MemTotal /proc/meminfo | awk '{print $2*1024}'"])
print(f"## {when}\n")
print(f"- Machine: {platform.system()} {platform.release()} {machine}, CPU: {cpu or 'unknown'}, cores: {os.cpu_count()}, RAM: {ram or 'unknown'} bytes")
print(f"- Go: {cmd(['go', 'version'])}")
go_bench = open(os.path.join(out, "go-bench.txt")).read().strip()
print("\nGo micro-benchmarks (`go test -run='^$' -bench=. -benchmem ./internal/origin`):\n")
print("```text")
print(go_bench)
print("```")
load = json.load(open(os.path.join(out, "load.json")))
soak = json.load(open(os.path.join(out, "soak.json")))
print("\n| Run | Duration s | Concurrency | Requests | Throughput req/s | p50 ms | p95 ms | p99 ms | Errors | Bytes | Origin CPU % | Origin CPU s | Origin RSS delta MB |")
print("|---|---|---|---|---|---|---|---|---|---|---|---|---|")
for label, r in (("load", load), ("soak", soak)):
    print(f"| {label} | {r['duration_s']:.1f} | {r['concurrency']} | {r['requests']} | {r['throughput_rps']:.1f} | {r['p50_ms']:.2f} | {r['p95_ms']:.2f} | {r['p99_ms']:.2f} | {r['errors']} | {r['bytes_transferred']} | {r['origin_cpu_percent']:.1f} | {r['origin_cpu_seconds']:.3f} | {r['origin_rss_delta_mb']:.2f} |")
print()
PY
echo "Appended results to docs/benchmarks.md"
