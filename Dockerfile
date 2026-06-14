# syntax=docker/dockerfile:1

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

# --- Stage 3: minimal runtime ---
FROM alpine:latest
# CA bundle (for the lyrics-sync HTTPS call to lrclib.net) copied from the build
# stage, which already ships it — avoids an apk fetch at build time.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /vibescore /usr/local/bin/vibescore

# Run as a non-root user; own /data so the index DB + uploads stay writable.
RUN addgroup -S app && adduser -S -G app app \
    && mkdir -p /data && chown app:app /data
USER app

WORKDIR /data
EXPOSE 8080

# Mount the Guitar Pro / MuseScore collection at /music (read-only is fine),
# and a persistent volume at /data for the index DB + uploaded backing tracks.
VOLUME ["/data"]
ENTRYPOINT ["vibescore"]
CMD ["--db", "/data/vibescore.db", "--root", "/music", "--addr", ":8080", "--backing", "/data/backing"]
