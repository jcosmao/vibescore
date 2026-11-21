# VibeScore

Indexes a collection of Guitar Pro (`.gpx` / `.gp` / `.gp5`) files and renders
each one as a simplified lead sheet: chord diagrams, a bar grid, and chords
aligned above the lyrics — all colored by scale degree.

![VibeScore screenshot](assets/screenshot.png)

## Features

- **Library**: search by title, artist, album, tempo, time signature, key and
  tags, with removable filter chips, sorting and pagination; filters live in the
  URL. Above the list, a collapsible "What's new" feed shows who added
  which score, backing track, video or linked file (draft backing tracks only to
  their uploader and the admins); it hides while a search or filter is active. A collapsible sidebar (icon rail when collapsed) holds the navigation and
  the personal tags, the recently opened songs and, bottom left, the
  Configuration page (tabs: soundfont, MIDI library and instrument tester,
  setup requests, activity log, reindex, API docs); theme and shortcut help sit
  top right. On a phone the sidebar becomes a
  drawer behind a bottom tab bar. Each row is a link (Ctrl/middle-click opens a
  tab) with Play and Add-to-playlist buttons on hover.
- **Pattern library**: bass/drum patterns under `_patterns/<type>/` are
  indexed apart from the songs: kept out of the library and its filters.
- **Public read-only sharing**: `/share/<token>` links (chart + playback
  only). See [`PUBLIC_SHARE.md`](PUBLIC_SHARE.md).
- **Multi-user practice state**: each user keeps their own starred list, MIDI
  mix/FX, backing volumes, sync, transpose, markdown note, video memos and
  tags (personal: nobody else sees them, read-only users included; a writer
  can share one of their tags with other users or with a group they manage,
  who then see it and can put songs under it; only whoever put a song under a
  shared tag takes it off; Configuration > Sharing lists
  and edits the shares). Admins can
  promote any user's setup as the song's shared default, or publish a draft
  setup in one click.
- **Linked files**: PDF sheet music and photos attached to a song (Files tab),
  visible to everyone and on the public share; added by any user, renamed or
  deleted by their uploader or an admin.
- **Key detection** inferred from the chords actually played, not the file's
  notated signature.
- **Song view**: scale strip with fingerings, chords colored by degree, bar
  grid with diagrams lifted from the tab itself, a **tablature mode** with
  per-note interval coloring, a rhythm lane in real engraved notes (Bravura
  font), and the playing techniques stored in the file (hammer-on / pull-off,
  slides, bends, vibrato, palm mute, let ring, harmonics, grace notes, tapping,
  accents and staccato).
- **Playback**: synth bass, a backing track synced to the bar grid,
  a meter-aware metronome and count-in (per-bar signatures, dotted pulse in
  6/8, 9/8, 12/8), sound cues (single clicks pinned on any beat or
  subdivision of the grid, per user; cues on the two bars drawn before bar 1
  make a custom count-in), auto-scroll, a floating transport with waveform seek and
  looping, tap tempo (scaled through the tempo map, so sections keep their
  relative tempos), a 5-band master EQ, karaoke lyric highlighting, transposition. On a
  wide screen a quick mix (mute / solo / volume per track) opens as a right
  sidebar with X or its transport button; the full mixer stays in the transport.
- **App-wide player and playlist**: playback survives navigation; a
  persistent player bar and playlist popover manage the queue.
- **In-browser MIDI synth** (SpessaSynth): upload `.sf2`/`.sf3`/`.dls`
  soundfonts, optional server-side `.sf3` compression, a pedalboard FX chain
  per channel (compressor, Tube Screamer, amp sim with Fender Deluxe Reverb /
  Blues Junior / Vox AC30 / Marshall Plexi voicings and cabinet, modulation,
  EQ, delay, reverb), named presets (save, rename, overwrite, delete). The
  instrument picker applies each pick live and stays open; mixer edits are
  kept only once saved ("Save mix"), a reload brings back the saved mix.
- **Multitrack import**: a multichannel file (`.ogx`, unencrypted Rock Band
  `.mogg`, any audio with more than 2 channels) is split server-side with
  ffmpeg into one stem per instrument: silent channels dropped, stereo pairs
  kept together, stems named by channel for renaming.
- **Stem archives**: a `.zip` / `.tar.gz` of audio files uploads as one track
  per supported file (named after it); other members are skipped.
- **Per-channel MP3 overrides**: bind a backing stem to a MIDI channel,
  synced and loudness-matched.
- **Global tempo map**: a waveform sync editor (offset/tempo/section
  markers, START/END points) drives MIDI and MP3 playback together.
- **Per-song extras**: favourite, bar annotations, fingering overrides,
  display transposition, markdown note.
- **MIDI generation** on demand via MuseScore when no `.mid` exists.
- **Mobile-friendly**, light/dark theme in three palettes (default, Gruvbox Material, Catppuccin), download original source file.
- **Extensible formats**: container decoding (BCFZ/BCFS/zip/raw gpif) and
  GPIF parsing 100% in Go — single static binary, no cgo.

## Install

Requires **Go ≥ 1.26** (pinned in `go.mod`) and **Node ≥ 18**.

Optional, feature by feature: **MuseScore** for `.gp*` → `.mid` generation
(`--mscore`) and **ffmpeg** for `.sf2` → `.sf3` compression. Both are
detected at startup; missing just disables that feature.

```sh
# 1. Build the frontend (embedded into the server binary)
make web

# 2. Index the collection (incremental on later runs)
make index ROOT=~/path/to/GuitarPro DB=vibescore.db

# 3. Run the server (API + UI) on http://localhost:8080
make serve ROOT=~/path/to/GuitarPro DB=vibescore.db
```

> The server needs `--root`: the database stores only a **relative** path and
> reconstructs the absolute path from `--root` (so the database is portable).
>
> If the server runs with `--uploads-dir` / `UPLOADS_DIR`, give the indexer the
> same value (`UPLOADS_DIR=... make index ...`): otherwise it does not see the
> UI-uploaded scores and prunes them from the database.

### Server flags

Every flag below also reads an environment variable of the same name in caps
with underscores where noted; `--help` lists them all.

| Flag | Default | What it does |
| --- | --- | --- |
| `--db` | `vibescore.db` | SQLite index database |
| `--root` | — | collection root (also enables `POST /api/reindex`) |
| `--addr` | `:8080` | listen address |
| `--backing` | `<db dir>/backing` | uploaded backing stems |
| `--soundfont-dir` (`SOUNDFONT_DIR`) | `<db dir>/soundfonts` | uploaded `.sf2`/`.sf3` banks |
| `--uploads-dir` (`UPLOADS_DIR`) | `<root>/_uploads` | where UI-uploaded scores land when the root is read-only |
| `--mscore` (`MSCORE`) | — | MuseScore binary for `.mid` generation (empty disables it) |
| `--max-upload` (`MAX_UPLOAD`) | `2G` | max request body size (bytes, or `K`/`M`/`G`/`T` suffix) — raise it for large soundfonts |
| `--dev` | off | permissive CORS for the Vite dev server |

Identity comes from a trusted SSO proxy in front of the app; the header names
and the group→role mapping are configurable:
`--auth-user-header` (`Remote-User`), `--auth-name-header` (`Remote-Name`),
`--auth-groups-header` (`Remote-Groups`), `--auth-ro-group` / `--auth-rw-group`
/ `--auth-admin-group` (comma-separated, each also an env var) and
`--auth-logout-url` for the link the UI redirects to.
The audit log (Configuration > Activity log) records every `/api` request,
reads and auth-rejected calls included, with user, IP, path and query, status,
the error message returned and the names of uploaded files.
The client IP recorded in the audit log comes from `X-Forwarded-For`, but only
hops appended by trusted proxies (loopback, link-local, private ranges) count,
so a client cannot spoof it by sending the header itself.

### Docker

`Dockerfile` is multi-stage: it builds the SPA and a static, cgo-free server
binary, then copies it into a prebuilt base image (`Dockerfile.base`: Debian
slim + headless MuseScore under xvfb + `ffmpeg`). Build the base once, then
the app:

```sh
docker build -f Dockerfile.base -t jcosmao/vibescore-base .   # rarely
docker build -t vibescore .

docker run -p 8080:8080 \
  -v ~/path/to/GuitarPro:/music:ro \
  -v vibescore-data:/data \
  vibescore
```

- Mount the collection at `/music` (read-only is fine).
- The `/data` volume holds the index database, uploaded backing stems and
  uploaded soundfonts.
- `make docker` / `make docker-base` / `make docker-all` wrap the same builds
  and pushes (Docker Hub, `jcosmao/vibescore`).
- CI builds and pushes the image on every push to master
  (`.forgejo/workflows/ci.yml`, under kaniko — the runner has no Docker
  daemon). The base image has its own manual workflow,
  `.forgejo/workflows/docker-base.yml`.
- First run: the index is empty — click **Réindexer** in the UI (or
  `POST /api/reindex`) to scan the collection.

### Frontend development

```sh
make dev                 # terminal 1: Go API with permissive CORS (:8080)
cd web && npm run dev    # terminal 2: Vite (proxies /api → :8080)
```

### Checks

```sh
make test        # Go test suite
make security    # govulncheck, gosec, golangci-lint, npm audit (mirrors CI)
make smoke       # drives a headless browser through Play, fails on any JS error
```

`make smoke` is the only check that **executes** the page — it indexes
`testdata/` into a throwaway database, opens a song, clicks Play and fails on
any exception. Needs chromium or chrome on `PATH` (or `CHROME=/path/to/binary`);
without one it skips, unless `SMOKE_REQUIRE_BROWSER=1` is set (CI sets it).
CI runs `go test -race` and the smoke test in its `test` job, and only deploys once
it and the security jobs pass.

## API

REST API under `/api`. With the server running, the interactive docs (Redoc)
are at **http://localhost:8080/api/docs**, and the raw spec at
`/api/openapi.yaml`. Source schema:
[`internal/api/openapi.yaml`](internal/api/openapi.yaml).
