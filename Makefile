# VibeScore — build & run helpers
ROOT ?= $(HOME)/nas.lan/guitare/GuitarPro
DB   ?= vibescore.db
ADDR ?= :8080

# Docker
IMAGE      ?= jcosmao/vibescore
TAG        ?= latest
DOCKER     ?= sudo docker
# apt needs DNS in the build container; the default bridge often can't resolve.
NET        ?= host
# MuseScore base image (MuseScore 4.7.3 AppImage — correct GP import on modern .gpx).
BASE_IMAGE ?= jcosmao/musescore:4.7.3

.PHONY: all web build server indexer index serve dev test smoke tidy clean clear-cache \
        docker-base docker docker-push docker-all docker-base-push \
        security security-go security-web deps-check

all: web build

# Build the Vue SPA into web/dist (embedded by the Go server).
web:
	cd web && npm install && npm run build

# Build both Go binaries into ./bin, then drop stale song-JSON caches so new
# converter output shows up without a full reindex.
build: server indexer clear-cache
server:
	go build -o bin/vibescore-server ./cmd/server
indexer:
	go build -o bin/vibescore-indexer ./cmd/indexer

# Drop cached song JSON (re-parsed on next view). No-op if the DB is absent.
clear-cache:
	@if [ -f "$(DB)" ]; then go run ./cmd/indexer --db "$(DB)" --clearcache; else echo "no $(DB), skip clear-cache"; fi

# Index the whole collection into the SQLite database.
index:
	go run ./cmd/indexer --root "$(ROOT)" --db "$(DB)"

# Run the API + embedded SPA (production-style, single binary).
serve:
	go run ./cmd/server --db "$(DB)" --root "$(ROOT)" --addr "$(ADDR)"

# Dev mode: run the Go API with permissive CORS, then `cd web && npm run dev`
# in another terminal (Vite proxies /api to :8080).
dev:
	go run ./cmd/server --db "$(DB)" --root "$(ROOT)" --dev --addr "$(ADDR)"

test:
	go test ./...

# Playback smoke test: indexes testdata into a throwaway DB, serves it, drives a
# headless browser to a song, clicks Play and fails on any JS exception. This is
# the only check that EXECUTES the page — `npm run build` accepts an undeclared
# identifier and `go test` never opens a browser, so a missing import can kill
# playback everywhere while both stay green. Skips (exit 0) with a loud message
# when no chromium/chrome is on PATH; set CHROME=/path/to/binary to point it.
# Depends on `web` so it always runs against the current sources, never a stale
# bundle embedded in the binary.
smoke: web
	node web/scripts/smoke-playback.mjs

tidy:
	go mod tidy

clean:
	rm -rf bin $(DB) $(DB)-wal $(DB)-shm

# --- Security -------------------------------------------------------------- #
# Same checks the CI runs, runnable before you push. Tools are installed on
# demand into $(go env GOPATH)/bin; osv-scanner falls back to a skip if absent.
GOBIN := $(shell go env GOPATH)/bin

security: security-go security-web ## Run all local security checks.

security-go:
	@command -v $(GOBIN)/govulncheck >/dev/null || go install golang.org/x/vuln/cmd/govulncheck@latest
	$(GOBIN)/govulncheck ./...
	@command -v $(GOBIN)/gosec >/dev/null || go install github.com/securego/gosec/v2/cmd/gosec@latest
	# G115 (int overflow on conversion) excluded to match CI: every hit is an intentional narrowing
	$(GOBIN)/gosec -severity medium -confidence medium -exclude=G115 ./...
	@command -v $(GOBIN)/golangci-lint >/dev/null || go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
	$(GOBIN)/golangci-lint run
	@# The two lockfiles by name rather than a recursive scan: --skip-git is gone
	@# in v2, and .claude/worktrees holds detached checkouts whose stale go.mod
	@# would swamp the report with findings from code that is not this branch.
	@# CI scans recursively instead — it has no worktrees. Exceptions live in
	@# osv-scanner.toml, which the scanner picks up on its own.
	@if [ -x "$(GOBIN)/osv-scanner" ]; then $(GOBIN)/osv-scanner ./go.mod ./web/package-lock.json; \
	elif command -v osv-scanner >/dev/null; then osv-scanner ./go.mod ./web/package-lock.json; \
	else echo "osv-scanner not installed, skip (install: go install github.com/google/osv-scanner/cmd/osv-scanner@latest)"; fi

security-web:
	cd web && npm ci && npm audit --audit-level=high

# Show available upgrades for both ecosystems. Renovate enforces the 7-day
# supply-chain cooldown on the PRs it opens; this target is just visibility.
deps-check:
	@echo "== npm (web) =="
	@cd web && npm outdated || true
	@echo "== go modules =="
	@go list -m -u all 2>/dev/null | grep '\[' || echo "go modules up to date"
	@echo "Renovate applies the 7-day cooldown automatically when opening upgrade PRs."

# --- Docker ---------------------------------------------------------------- #
# Heavy base (Debian + MuseScore + Qt libs). Build/push rarely (MS version bump).
docker-base:
	$(DOCKER) build --network=$(NET) -f Dockerfile.base -t $(BASE_IMAGE) .
docker-base-push: docker-base
	$(DOCKER) push $(BASE_IMAGE)

# App image (FROM the base). Fast: just web+go+binary.
docker:
	$(DOCKER) build --network=$(NET) --build-arg BASE_IMAGE=$(BASE_IMAGE) \
	  --build-arg BUILD_STAMP="$$(git rev-parse --short HEAD) $$(date -u +%Y-%m-%dT%H:%M)" -t $(IMAGE):$(TAG) .
docker-push: docker
	$(DOCKER) push $(IMAGE):$(TAG)

# Everything: base + app, both pushed.
docker-all: docker-base-push docker-push
