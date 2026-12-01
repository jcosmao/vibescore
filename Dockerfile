# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183

# Prebuilt heavy base (Debian + MuseScore + Qt libs); see Dockerfile.base.
# Global ARG so it can be used in the runtime FROM below.
ARG BASE_IMAGE=jcosmao/musescore:4.7.3@sha256:b17c2f2ef51a52ccca0eec2bd05cc021f51eeca90f2015795e70702baa02398c

# --- Stage 1: build the Vue SPA (embedded into the Go binary) ---
FROM node:alpine@sha256:6bd9ab43c0ec0190ca7b2d193906cb8b7edf6e7f4afa43ddeccd6452710bffb5 AS web
# Build stamp: docker builds have no .git, so the hash is passed in explicitly
# (falls back to "dev" when absent). See web/vite.config.js.
ARG BUILD_STAMP=
WORKDIR /app/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN BUILD_STAMP="$BUILD_STAMP" npm run build

# --- Stage 2: build the static Go server (pure-Go SQLite, no cgo) ---
FROM golang:1-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Bring in the freshly built SPA so go:embed picks it up.
COPY --from=web /app/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /vibescore ./cmd/server

# --- Stage 3: runtime — FROM the prebuilt base (Debian + MuseScore + Qt libs).
# The base rarely changes, so app rebuilds don't re-download/extract MuseScore.
# Build it once: docker build -f Dockerfile.base -t jcosmao/musescore:4.7.3 .
FROM ${BASE_IMAGE}
# The base image already drops to `app`; /usr/local/bin is root-owned, so take
# root back for the copy and hand it straight back below.
USER root
COPY --from=build /vibescore /usr/local/bin/vibescore
# Soundfonts (.sf2/.sf3) are uploaded via the UI to /data/soundfonts (PVC).
# HOME / QT_QPA_PLATFORM / XDG_RUNTIME_DIR / MSCORE come from the base image.
USER app

WORKDIR /data
EXPOSE 8080

# Mount the Guitar Pro / MuseScore collection at /music (read-only is fine),
# and a persistent volume at /data for the index DB + uploaded backing tracks.
VOLUME ["/data"]
ENTRYPOINT ["vibescore"]
CMD ["--db", "/data/vibescore.db", "--root", "/music", "--addr", ":8080", "--backing", "/data/backing"]
