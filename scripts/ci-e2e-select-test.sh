#!/usr/bin/env bash
# Checks which browser tests scripts/ci-e2e-select.sh picks for changed paths.
set -euo pipefail
cd "$(dirname "$0")/.."
fail=0
# expect <line> <path...>: the output holds that line.
expect() {
  local want=$1; shift
  local got
  got=$(printf '%s\n' "$@" | BASE="${BASE:-}" scripts/ci-e2e-select.sh)
  if ! printf '%s\n' "$got" | grep -Fxq -- "$want"; then
    echo "FAIL: [$*] gave:" >&2
    printf '  %s\n' "$got" >&2
    echo "  want: $want" >&2
    fail=1
  fi
}
# Unknown, shared and API paths run everything.
expect "e2e=full" ""
expect "e2e=full" web/src/components/ui/button.tsx
expect "e2e=full" web/src/api/hooks.ts
expect "e2e=full" web/src/ui/select.tsx
expect "e2e=full" web/src/layout/AppShell.tsx
expect "e2e=full" web/e2e/helpers.ts
expect "e2e=full" web/playwright.config.ts
expect "e2e=full" web/package.json
expect "e2e=full" internal/control/api_sites.go
expect "e2e=full" internal/control/routing.go
expect "specs=e2e/dashboard.spec.ts" internal/control/hostload.go
expect "specs=e2e/agent-providers.spec.ts e2e/agent.spec.ts" internal/control/agent_providers.go web/src/pages/AgentProviders.tsx
expect "e2e=none" .github/workflows/release.yml assets/screenshots/x.webp
expect "e2e=full" go.mod
expect "e2e=full" Makefile
expect "e2e=full" .github/workflows/ci.yml
expect "e2e=full" scripts/e2e-map.txt
expect "reason=full: touched internal/control/api_sites.go" web/src/pages/Mail.tsx internal/control/api_sites.go
expect "reason=full: no rule for web/src/App.tsx" web/src/App.tsx
# One feature: its own browser tests.
expect "specs=e2e/mail.spec.ts" web/src/pages/Mail.tsx
expect "specs=e2e/agent-providers.spec.ts e2e/agent.spec.ts" web/src/pages/AgentProviders.tsx web/src/agent/draft.tsx
expect "specs=e2e/dashboard.spec.ts" web/src/pages/DashboardPage.tsx web/src/pages/DashboardPage.test.tsx
expect "specs=e2e/forms-browsers.spec.ts e2e/forms-turnstile.spec.ts e2e/forms.spec.ts" internal/forms/handler.go
expect "specs=e2e/login.spec.ts" web/e2e/login.spec.ts
expect "reason=selected: e2e/mail.spec.ts" web/src/pages/Mail.tsx README.md
expect "pickers=false" web/src/pages/Mail.tsx
# A deleted spec runs nothing by itself.
expect "e2e=none" web/e2e/gone.spec.ts
# Go code every flow goes through: everything.
expect "e2e=full" internal/origin/serve.go
expect "e2e=full" internal/publish/commit.go
expect "e2e=full" internal/siteops/edit.go
expect "e2e=full" internal/db/migrations/0040_x.sql
expect "e2e=full" internal/db/db.go
expect "e2e=full" internal/auth/session.go
expect "e2e=full" internal/i18n/mail.go
expect "e2e=full" internal/content/store.go
expect "specs=e2e/agent-providers.spec.ts e2e/agent.spec.ts" internal/agent/provider/openai.go
expect "specs=e2e/performance.spec.ts" internal/loadtest/run.go
# Go code no flow reaches, tests and documentation: no browser test.
expect "e2e=none" internal/mcpbridge/bridge.go cmd/zerostack-mcp/main.go
expect "e2e=none" internal/control/traffic_test.go internal/publish/commit_test.go
expect "e2e=none" web/src/lib/format.test.ts docs/ROADMAP.md
expect "reason=none: no change a browser test reads" internal/logging/log.go
# The picker harness alone.
expect "e2e=some" web/e2e-pickers/pickers.spec.ts
expect "pickers=true" web/e2e-pickers/pickers.spec.ts
expect "specs=" web/e2e-pickers/pickers.spec.ts
# A locale file without a base to compare with runs everything.
expect "e2e=full" web/src/locales/en.json

# Every spec the map names is there.
for name in $(grep -v '^#' scripts/e2e-map.txt | awk 'NF > 1 { for (i = 2; i <= NF; i++) print $i }' | sort -u); do
  case "$name" in full|none|self|pickers|locale) continue ;; esac
  [ -f "web/e2e/$name.spec.ts" ] || { echo "FAIL: scripts/e2e-map.txt names $name, there is no web/e2e/$name.spec.ts" >&2; fail=1; }
done

# Locale files against a base: new keys need nothing, a changed key runs everything.
repo="$(mktemp -d)"
trap 'rm -rf "$repo"' EXIT
mkdir -p "$repo/scripts" "$repo/web/src/locales" "$repo/web/e2e"
cp scripts/ci-e2e-select.sh scripts/e2e-map.txt "$repo/scripts/"
touch "$repo/web/e2e/mail.spec.ts"
printf '{\n  "a": "A",\n  "b": "B"\n}\n' > "$repo/web/src/locales/en.json"
git -C "$repo" init -q
git -C "$repo" -c user.name=t -c user.email=t@example.com add -A
git -C "$repo" -c user.name=t -c user.email=t@example.com commit -qm base
locale() {
  local want=$1 content=$2
  printf '%s' "$content" > "$repo/web/src/locales/en.json"
  git -C "$repo" -c user.name=t -c user.email=t@example.com commit -qam change
  local got
  got=$(printf '%s\n' web/src/locales/en.json web/src/pages/Mail.tsx | BASE=HEAD^1 "$repo/scripts/ci-e2e-select.sh" | sed -n 's/^e2e=//p')
  [ "$got" = "$want" ] || { echo "FAIL: locale [$content] gave e2e=$got, want $want" >&2; fail=1; }
  git -C "$repo" reset -q --hard HEAD^1
}
locale some $'{\n  "a": "A",\n  "b": "B",\n  "c": "C"\n}\n'
locale some $'{\n  "a": "A",\n  "aa": "AA",\n  "b": "B"\n}\n'
locale full $'{\n  "a": "A",\n  "b": "Bee"\n}\n'
locale full $'{\n  "a": "A"\n}\n'

[ "$fail" = 0 ] && echo "ci-e2e-select: all cases pass"
exit "$fail"
