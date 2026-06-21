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
# MuseScore base image (MuseScore 3.6.2 AppImage — solid GP import, no crashpad).
BASE_IMAGE ?= jcosmao/musescore:3.6.2

.PHONY: all web build server indexer index serve dev test tidy clean clear-cache \
        docker-base docker docker-push docker-all docker-base-push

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

tidy:
	go mod tidy

clean:
	rm -rf bin $(DB) $(DB)-wal $(DB)-shm

# --- Docker ---------------------------------------------------------------- #
# Heavy base (Debian + MuseScore + Qt libs). Build/push rarely (MS version bump).
docker-base:
	$(DOCKER) build --network=$(NET) -f Dockerfile.base -t $(BASE_IMAGE) .
docker-base-push: docker-base
	$(DOCKER) push $(BASE_IMAGE)

# App image (FROM the base). Fast: just web+go+binary.
docker:
	$(DOCKER) build --network=$(NET) --build-arg BASE_IMAGE=$(BASE_IMAGE) -t $(IMAGE):$(TAG) .
docker-push: docker
	$(DOCKER) push $(IMAGE):$(TAG)

# Everything: base + app, both pushed.
docker-all: docker-base-push docker-push
