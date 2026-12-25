# ZeroStack Hosting Panel — development tasks. Published artifacts are built only by GitHub Actions.
SHELL := /bin/bash
.DEFAULT_GOAL := help

MODULE  := github.com/badursun/zerostack-hosting-panel
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
# Commit date, the same source as the image build metadata in release.yml and build.yml.
DATE    ?= $(shell TZ=UTC git show -s --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ HEAD 2>/dev/null || echo unknown)
LDFLAGS := -s -w \
	-X $(MODULE)/internal/buildinfo.Version=$(VERSION) \
	-X $(MODULE)/internal/buildinfo.Commit=$(COMMIT) \
	-X $(MODULE)/internal/buildinfo.Date=$(DATE)
GOFLAGS_BUILD := -trimpath -tags webui,nodynamic -ldflags "$(LDFLAGS)"
PNPM := pnpm --dir web

.PHONY: help
help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  %-14s %s\n",$$1,$$2}'

.PHONY: deps
deps: ## Install web dependencies (frozen lockfile)
	$(PNPM) install --frozen-lockfile

.PHONY: web
web: ## Build the panel UI and copy it for embedding
	$(PNPM) build
	rm -rf internal/webui/dist
	cp -R web/dist internal/webui/dist

.PHONY: build
build: web ## Build bin/zerostack with the embedded UI
	CGO_ENABLED=0 go build $(GOFLAGS_BUILD) -o bin/zerostack ./cmd/zerostack

.PHONY: dev
dev: ## Run control on 127.0.0.1:8080 (run `pnpm --dir web dev` alongside for the UI)
	ZEROSTACK_DATA_DIR=$${ZEROSTACK_DATA_DIR:-./data} ZEROSTACK_PANEL_HOST=$${ZEROSTACK_PANEL_HOST:-localhost} \
	ZEROSTACK_SECRET_KEY=$${ZEROSTACK_SECRET_KEY:-ZGV2LW9ubHktbm90LWEtc2VjcmV0LTMyLWJ5dGVzISE=} ZEROSTACK_LOG_FORMAT=text ZEROSTACK_DEV=true \
	go run ./cmd/zerostack control

# Parallel tests per package: enough to finish the control tests well within the package timeout,
# few enough to leave a shared machine usable.
TEST_PARALLEL ?= 4
# Every Go test runs (-count=1) locally, on pull requests to main and in the release. CI towards
# develop sets GO_TEST_COUNT= so Go's test cache skips the packages whose inputs did not change.
GO_TEST_COUNT ?= -count=1

.PHONY: go-check
go-check: ## Go formatting, go.mod tidiness, vet, staticcheck, race tests, vulnerability scan
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed:"; gofmt -l .; exit 1; }
	@go mod tidy -diff || { echo "go.mod/go.sum are not tidy: run go mod tidy"; exit 1; }
	go vet ./...
	go tool staticcheck ./...
	go test -race -tags nodynamic $(GO_TEST_COUNT) -parallel $(TEST_PARALLEL) ./...
	go tool govulncheck ./...

# VITEST_CHANGED=<git ref> (CI towards develop): only the unit tests related to the files changed
# since that ref; vitest runs them all when its config or the dependencies changed.
VITEST_CHANGED ?=

.PHONY: web-check
web-check: ## Web lint, i18n, typecheck, tests, build, production dependency audit
	$(PNPM) audit --prod
ifeq ($(VITEST_CHANGED),)
	$(PNPM) check
else
	$(PNPM) lint && $(PNPM) i18n:check && $(PNPM) typecheck && \
	$(PNPM) exec vitest run --changed $(VITEST_CHANGED) --passWithNoTests && $(PNPM) build
endif

.PHONY: notices
notices: ## Regenerate THIRD_PARTY_NOTICES from the Go and web dependencies
	scripts/third-party-notices.py > THIRD_PARTY_NOTICES.tmp
	mv THIRD_PARTY_NOTICES.tmp THIRD_PARTY_NOTICES

.PHONY: notices-check
notices-check: ## Fail if THIRD_PARTY_NOTICES is out of date (NOTICES=buildable: only if it cannot be made)
ifeq ($(NOTICES),buildable)
	@scripts/third-party-notices.py > /dev/null
else
	@scripts/third-party-notices.py | diff -u THIRD_PARTY_NOTICES - || { echo "THIRD_PARTY_NOTICES is stale; run: make notices"; exit 1; }
endif

.PHONY: systemd-check
systemd-check: ## Verify the systemd units with systemd-analyze (Linux)
	scripts/systemd-check.sh

.PHONY: systemd-rehearsal
systemd-rehearsal: ## Real systemd update rehearsal in a Linux container named zs-systemd (needs Docker)
	scripts/systemd-rehearsal.sh

.PHONY: bench
bench: ## Origin micro-benchmarks + local load/soak benchmark report (docs/benchmarks.md)
	scripts/bench.sh

.PHONY: docs
docs: ## Regenerate deploy/CONFIGURATION.md and .env.example from config tags
	go run ./tools/configdoc -out deploy/CONFIGURATION.md -env-out .env.example

.PHONY: fuzz
fuzz: ## Fuzz the origin path normalizer and the archive validator for 30s each
	go test -run='^$$' -fuzz=FuzzCleanPath -fuzztime=30s ./internal/origin
	go test -run='^$$' -fuzz=FuzzInspect -fuzztime=30s ./internal/archive

.PHONY: sample
sample: ## Write the deterministic sample sites into ./data
	go run ./tools/samplesite -data ./data

.PHONY: hygiene
hygiene: ## Scan tracked files for private data
	scripts/scan-private.sh

.PHONY: check
check: hygiene go-check web-check notices-check ## Everything CI runs

.PHONY: itest
itest: ## Integration tests against real Caddy and Traefik containers (and ZEROSTACK_TEST_S3_* storage, if set) (needs Docker)
	go test -tags integration -count=1 ./internal/proxy/... ./internal/backup
	go test -tags integration -count=1 -run '^TestFormsAcceptance' ./internal/control

.PHONY: disk-full-test
disk-full-test: ## Full-disk suspend/delete and GC test on a small Linux tmpfs (needs Linux and mount)
	scripts/disk-full-test.sh

.PHONY: e2e
e2e: build ## Browser tests (Playwright) against the real binary
	$(PNPM) exec playwright test

.PHONY: screenshots
screenshots: build ## Take the README screenshots again (Playwright, sample data) into assets/screenshots
	scripts/readme-screenshots.sh

.PHONY: ui-shots
ui-shots: build ## Screenshot matrix for UI review: LABEL=before|after (default before) into .project/ui-shots/<LABEL>; index.html compares two
	UI_SHOTS_LABEL=$(or $(LABEL),before) scripts/sample-panel.sh node scripts/ui-shots.mjs

.PHONY: site
site: ## Build the project page into site/dist (needs Node 24, no packages)
	node site/build.mjs

.PHONY: site-preview
site-preview: site ## Build the project page and serve it on http://127.0.0.1:8790/
	python3 -m http.server --bind 127.0.0.1 --directory site/dist 8790

.PHONY: final-check
final-check: ## Run every check, smoke test, rehearsal and browser project once (FINAL_CHECK_JOBS limits parallelism)
	scripts/final-check.sh

.PHONY: siteexport
siteexport: ## Build the separate site export tool (tools/siteexport; not part of the ZeroStack binary)
	cd tools/siteexport && go build -o ../../bin/siteexport .

.PHONY: siteexport-test
siteexport-test: ## Tests of the site export tool (needs Chrome or Chromium for the browser test)
	cd tools/siteexport && go test -count=1 ./...

.PHONY: smoke
smoke: build ## End-to-end smoke test of the real binary (control + origin)
	scripts/smoke-api.sh

.PHONY: install-smoke
install-smoke: ## From-scratch compose smoke test (Caddy then Traefik, local image, needs Docker)
	scripts/install-smoke.sh

.PHONY: update-rehearsal
update-rehearsal: ## Docker Compose update rehearsal: vA->vB under load, failed vC taken back, restart, admin rollback (needs Docker)
	scripts/update-rehearsal.sh

.PHONY: e2e-compose
e2e-compose: ## Panel writing paths against the real Compose image and MinIO (needs Docker and Go)
	scripts/e2e-compose.sh

.PHONY: recovery-rehearsal
recovery-rehearsal: ## Server-loss recovery rehearsal: real image, Compose and MinIO (needs Docker)
	scripts/recovery-rehearsal.sh

.PHONY: ci-check
ci-check: deps check smoke ## CI entry point

RELEASE_URL ?= https://$(MODULE)/releases/download/$(VERSION)
.PHONY: release-files
release-files: web ## Release binaries, checksums and unsigned description in dist/ (used by release.yml)
	rm -rf dist && mkdir dist
	set -e; for arch in amd64 arm64; do \
	  CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build $(GOFLAGS_BUILD) -o dist/zerostack_linux_$$arch ./cmd/zerostack; \
	done
	set -e; for p in darwin/arm64 darwin/amd64 windows/amd64 linux/amd64 linux/arm64; do \
	  os=$${p%/*}; arch=$${p#*/}; ext=; if [ $$os = windows ]; then ext=.exe; fi; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build $(GOFLAGS_BUILD) -o dist/zerostack-mcp_$${os}_$$arch$$ext ./cmd/zerostack-mcp; \
	done
	cp deploy/compose/standalone/compose.yml dist/compose-standalone.yml
	cp deploy/compose/caddy/compose.yml dist/compose-caddy.yml
	cp deploy/compose/traefik/compose.yml dist/compose-traefik.yml
	cp deploy/compose/standalone/Caddyfile dist/Caddyfile
	git archive --format=zip HEAD:examples/test-site > dist/test-site.zip
	go run ./tools/releasesign describe -version $(VERSION) -url $(RELEASE_URL) -dir dist

.PHONY: image
image: ## Build a local development image (never pushed)
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg DATE=$(DATE) -t zerostack:dev .

.PHONY: clean
clean: ## Remove build output
	rm -rf bin web/dist internal/webui/dist

.PHONY: clean-local
clean-local: ## List ZeroStack's local build/test leftovers, temp dirs, images and merged worktrees (APPLY=1 removes)
	scripts/clean-local.sh $(if $(APPLY),--apply)
