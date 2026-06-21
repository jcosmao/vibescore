# syntax=docker/dockerfile:1

# Prebuilt heavy base (Debian + MuseScore + Qt libs); see Dockerfile.base.
# Global ARG so it can be used in the runtime FROM below.
ARG BASE_IMAGE=jcosmao/musescore:3.6.2

# --- Stage 1: build the Vue SPA (embedded into the Go binary) ---
FROM node:alpine AS web
WORKDIR /app/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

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
# Build it once: docker build -f Dockerfile.base -t jcosmao/vibescore-base .
FROM ${BASE_IMAGE}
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
