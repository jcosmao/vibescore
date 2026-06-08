# VibeScore — build & run helpers
ROOT ?= $(HOME)/nas.lan/guitare/GuitarPro
DB   ?= vibescore.db
ADDR ?= :8080

.PHONY: all web build server indexer index serve dev test tidy clean clear-cache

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
