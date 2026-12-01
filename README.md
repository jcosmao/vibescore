# VibeScore

Indexes a collection of Guitar Pro (`.gpx` / `.gp` / `.gp5`) files and renders
each one as a simplified lead sheet: chord diagrams, a bar grid, and chords
aligned above the lyrics, all colored by scale degree.

![VibeScore screenshot](assets/screenshot.png)

## Features

- **Library**: search and filter by title, artist, album, tempo, time
  signature, key and tags (filters live in the URL). The sidebar holds
  navigation, tags, recent songs and a "What's new" list.
- **Song view**: chords colored by degree, scale strip with fingerings, bar
  grid with diagrams lifted from the tab, engraved rhythm lane, and a
  **tablature mode** with interval coloring and playing techniques. The key is
  inferred from the chords played, not the notated signature.
- **Playback**: MIDI, synth bass and backing tracks synced to the bar grid,
  meter-aware metronome and count-in, sound cues pinned on the grid, looping,
  tap tempo, transposition, master EQ, karaoke lyrics, quick mix (`X`). An
  app-wide player and playlist survive navigation.
- **Tempo map**: a waveform sync editor (offset, tempo, section markers,
  START/END) drives MIDI and MP3 playback together.
- **In-browser MIDI synth** (SpessaSynth): `.sf2`/`.sf3`/`.dls` soundfonts with
  optional `.sf3` compression, and a pedalboard per channel (compressor, Tube
  Screamer, amp sim, modulation, EQ, volume, delay, reverb) with dB-tapered
  level knobs and named presets. Mixer edits are kept only after "Save mix".
- **Backing tracks**: multichannel files (`.ogx`, unencrypted `.mogg`, any audio
  with more than 2 channels) are split into stems; `.zip` / `.tar.gz` archives
  upload as one track per audio file. A stem can replace a MIDI channel, synced
  and loudness-matched.
- **MIDI generation** via MuseScore when no `.mid` exists; failures show
  MuseScore's own error.
- **Multi-user**: stars, mix/FX, sync, transpose, notes, video memos and tags
  are per user. Writers can share tags with users or with groups they manage;
  admins can promote a user's setup as the song's default.
- **Linked files**: PDF sheet music and photos, visible to everyone and on the
  public share.
- **Public read-only sharing**: `/share/<token>` links (chart + playback
  only). See [`PUBLIC_SHARE.md`](PUBLIC_SHARE.md).
- **Per-song extras**: bar annotations, fingering overrides, original file
  download.
- **Pattern library**: bass/drum patterns under `_patterns/<type>/` are indexed
  apart from the songs.
- **Mobile-friendly**, light/dark theme in three palettes (default, Gruvbox
  Material, Catppuccin).
- **Pure Go parsing** (BCFZ/BCFS/zip/raw GPIF): single static binary, no cgo.

## Install

Requires **Go >= 1.26.11** (pinned in `go.mod`) and **Node 22.22+ (22.x) or
24.11+**.

Optional: **MuseScore** (set with `--mscore`) for `.mid` generation, and
**ffmpeg** / **ffprobe** (found on `PATH`) for `.sf3` compression and multitrack
splitting. Without them, only those features are disabled.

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

Environment variables are in parentheses; `--help` lists every flag.

| Flag | Default | What it does |
| --- | --- | --- |
| `--db` | `vibescore.db` | SQLite index database |
| `--root` | - | collection root (also enables `POST /api/reindex`) |
| `--addr` | `:8080` | listen address |
| `--backing` | `<db dir>/backing` | uploaded backing stems |
| `--soundfont-dir` (`SOUNDFONT_DIR`) | `<db dir>/soundfonts` | uploaded `.sf2`/`.sf3`/`.dls` banks |
| `--uploads-dir` (`UPLOADS_DIR`) | `<root>/_uploads` | where UI-uploaded scores land when the root is read-only |
| `--mscore` (`MSCORE`) | - | MuseScore binary for `.mid` generation (empty disables it) |
| `--max-upload` (`MAX_UPLOAD`) | `2G` | max request body size (bytes, or `K`/`M`/`G`/`T` suffix); raise it for large soundfonts |
| `--dev` | off | permissive CORS for the Vite dev server |

Identity comes from a trusted SSO proxy in front of the app. Headers and
group-to-role mapping are configurable (each flag also reads an env var):
`--auth-user-header` (default `Remote-User`), `--auth-name-header`
(`Remote-Name`), `--auth-groups-header` (`Remote-Groups`), `--auth-ro-group` /
`--auth-rw-group` / `--auth-admin-group` (comma-separated) and
`--auth-logout-url`.

The audit log (Configuration > Activity log) records every `/api` request,
rejected ones included. Client IPs come from `X-Forwarded-For`, trusting only
hops appended by loopback, link-local or private-range proxies.

### Recommended soundfonts

No soundfont is bundled. Download one, extract it if needed, then upload it in
**Configuration > Soundfont** (admin). Set single-instrument banks to
**Specific**: they are only used as per-channel overrides.

| Soundfont | Use | License |
| --- | --- | --- |
| **[Live HQ Natural GM 3.0](https://musical-artifacts.com/artifacts/1176)** ([download](https://drive.google.com/file/d/1D7MLTSUrMV1ptEQQkGRMa3JT0aTqQm-g/view?usp=sharing)) | Full GM, recommended; large | CC BY |
| **[Alex's GM 1.3](https://musical-artifacts.com/artifacts/1390)** ([`.sf2`](https://musical-artifacts.com/artifacts/1390/alex_gm.sf2)) | Full GM, recommended; live sound | CC BY 3.0 |
| [MuseScore General](https://musescore.org/en/handbook/3/soundfonts-and-sfz-files) ([`.sf3`, 40 MB](https://ftp.osuosl.org/pub/musescore/soundfont/MuseScore_General/MuseScore_General.sf3), [`.sf2`, 216 MB](https://ftp.osuosl.org/pub/musescore/soundfont/MuseScore_General/MuseScore_General.sf2)) | Full GM, lightweight as `.sf3` | [MIT](https://ftp.osuosl.org/pub/musescore/soundfont/MuseScore_General/MuseScore_General_License.md) |
| [GeneralUser GS](https://schristiancollins.com/generaluser.php) | Full GM/GS | Custom, see its license |
| [FreePats Clean Electric Guitar](https://freepats.zenvoid.org/ElectricGuitar/clean-electric-guitar.html) (`.7z`) | Clean guitar, good with the amp sim | CC0 |
| [Fender Jaguar](https://musical-artifacts.com/artifacts/3184) | Electric guitar | Listed as CC BY 3.0, description says GPL |

### Docker

The app image is built on a prebuilt base, `jcosmao/musescore:4.7.3`
(`Dockerfile.base`: Debian slim, headless MuseScore, ffmpeg), pinned by digest
and pulled automatically:

```sh
docker build -t vibescore .

docker run -p 8080:8080 \
  -v ~/path/to/GuitarPro:/music:ro \
  -v vibescore-data:/data \
  vibescore
```

- `/music` is the collection (read-only is fine); `/data` holds the database,
  backing stems and soundfonts.
- First run: the index is empty. Use **Configuration > Reindex** (admin) or
  `POST /api/reindex`.
- `make docker` / `make docker-base` build the app / base image;
  `make docker-all` builds and pushes both to Docker Hub.

### Frontend development

```sh
make dev                 # terminal 1: Go API with permissive CORS (:8080)
cd web && npm run dev    # terminal 2: Vite (proxies /api to :8080)
```

### Checks

```sh
make test        # Go test suite
make security    # govulncheck, gosec, golangci-lint, npm audit (mirrors CI)
make smoke       # drives a headless browser through Play, fails on any JS error
```

`make smoke` is the only check that **executes** the page. It needs chromium or
chrome on `PATH` (or `CHROME=/path/to/binary`) and skips without one, unless
`SMOKE_REQUIRE_BROWSER=1` is set (as in CI).

### CI

Forgejo Actions (`.forgejo/workflows/`):

- `ci.yml`: security checks, `go test -race` and the smoke test on every push to
  master and PR. On master, also builds and pushes the image to the Forgejo
  registry (kaniko), then deploys once every job passes.
- `docker-base.yml`: manual build of the base image.
- `renovate.yml`: nightly dependency and Docker digest updates, with a 7-day
  cooldown (except security fixes).

## API

REST API under `/api`. With the server running, the interactive docs (Redoc)
are at **http://localhost:8080/api/docs**, and the raw spec at
`/api/openapi.yaml`. Source schema:
[`internal/api/openapi.yaml`](internal/api/openapi.yaml).
