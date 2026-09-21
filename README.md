# VibeScore

Indexes a collection of Guitar Pro (`.gpx` / `.gp` / `.gp5`) files and renders
each one as a simplified lead sheet: chord diagrams, a bar grid, and chords
aligned above the lyrics — all colored by scale degree.

![VibeScore screenshot](assets/screenshot.png)

## Features

- **Search** by title, artist, album, tempo, time signature, key, and
  user-assigned tags (e.g. acoustic, chant — filtered with AND semantics) —
  with facets, sorting, pagination, and a "Starred" (favourites) tab — the
  default tab when the app opens.
- **Pattern library**: scores filed under `_patterns/<type>/` in the collection
  (e.g. `_patterns/drum/`, `_patterns/bass/`) are indexed as **patterns** rather
  than songs — same list, same search, tagged and filterable by their type. The
  **Create** page loops them over its grid.
- **Public read-only sharing**: a writer publishes a single song as an
  unguessable `/share/<token>` link — the chart, the tab and playback, nothing
  writable and no path to any other song. Created/rotated/revoked from the song
  page; details and trust model in [`PUBLIC_SHARE.md`](PUBLIC_SHARE.md).
- **Multi-user practice state**: identity comes from the SSO proxy headers.
  Each user (read-only included) keeps their OWN starred list and per-song
  practice overlays — MIDI mix + FX, backing-track volumes/mutes/solos/offsets,
  backing sync, transpose — layered over the song's shared defaults. **Levels
  stay personal for good**: per-channel and per-stem volume, mute and solo are
  never promoted as a shared default, not even by an admin publishing a setup.
  Admins
  get a "defaults…" picker on the song page listing every user's saved
  version per kind, and can promote one as the shared default (what everyone
  without an override gets). Library content (files, notes, stems, bindings)
  stays writer-gated; song **tags** are per-user too — any writer can see and
  add tags, but only deletes the ones they added (auto-generated pattern
  tags belong to no one and can't be deleted from the UI). One-shot
  migration of the legacy global starred flags: `-migrate-starred-to=<user>`
  (or `MIGRATE_STARRED_TO`).
  Each user also keeps a **private markdown note** per song next to the shared
  one, and **video memos** are per-user property: anyone (read-only included)
  uploads their own clips — visible to all, labelled with the uploader — but
  only the uploader or an admin can rename/delete them. Non-admins can
  **request their setup as the song default** ("→ proposer comme défaut" in
  the song mixer panel); an admin sees pending requests (Config page and 🎧
  chips on the song panels), **listens to the song with the requester's
  settings** (`/song/:id?as=<user>`, admin-only preview with an
  accept/reject banner) and one-click promotes mix/FX, sync, stem offsets
  and transpose as the shared default (levels excepted).
- **Draft setup, published in one click**: a freshly uploaded backing stem is a
  **brouillon** — only its uploader and the admins see it (it is absent from
  everyone else's mixer, from its audio URL and from the public share link), so
  a song can be set up in the open without half-finished stems reaching the
  band. The mixer panels carry a **⇧ publier** button (admin): it makes every
  draft stem of the song visible AND promotes the admin's own mix/FX, sync,
  stem offsets and transpose as the song's shared defaults, in one action
  (levels stay the admin's own).
  Other users' personal overrides are left untouched. A published stem can be
  sent back to draft from its row ("publiée"). Stems that predate this feature
  were already live, so they stay published.
- **Key detection** inferred from the chords actually played (diatonic
  coverage: IV–V vamps, minor keys), not the file's notated signature.
- **Song view**:
  - the key's I→VII scale with fingerings;
  - song chords annotated with their **degree** (roman numerals), sorted by
    degree and **colored per degree** (adapts to the theme);
  - bar grid: `%` for a repeated chord, `𝄽` for a chordless bar, hover for the
    diagram — the fingering is lifted **per occurrence from the tab itself**
    (the shape each track actually strikes there, 2+ notes at once; one
    diagram per guitar, left to right in the tab's track order and labelled
    with the track names, and a keys part standing in when no guitar plays a
    chord and the file draws no diagram for it), falling back to the file/library
    shape when the tab holds no clear chord there; hovering a chord in
    **tablature mode** shows the same diagram;
  - **tablature mode** (also from the song page before playing it, next to
    "Play this song": read-only until the song is played, so clicking the tab
    never moves the song currently in the player): each note is a filled
    circle colored by what it plays
    **against the chord under it** — root, third, fifth, seventh — using the
    same per-degree palette as the chords, with the **root in red** as the
    landmark (a bar with no chord repeats the previous one, as on the sheet).
    Notes that are not struck read as hollow rings: a **tied** (held) note in
    its colour, a **muted** note as a grey `x`. Hovering a note names the pitch
    it sounds and what it is in that chord (`G#4 · b3 of Em`) and, when 2+
    notes are struck together there, pops the **diagram of that exact stack** —
    read off the tab, not off the bar's chord name, so a bar holding several
    voicings shows each one under its own notes; inside such a stack the note's
    reading moves into that popover, above the diagram. The strip above the
    staff picks which tracks are overlaid (one pill per track, coloured like its
    notes) and warns about a **non-standard tuning**. Two collapsible legends
    sit at the strip's right edge instead of a permanent row of chips: **Notes**
    (the colour key — `T 2 3 4 5 6 7`, Tonique/Seconde/Tierce/Quarte/Quinte/
    Sixte/Septieme, each naming the intervals it shares on hover, plus
    jouée/tenue/morte for a note's state) and **Rythme** (see below); each opens
    its own panel, only one at a time. The playhead line passes behind the dots;
  - the **rhythm lane** under the staff spells the written value of every beat
    in bigger, higher-contrast glyphs than the grid above it: stems with beams
    or flags for eighths, sixteenths and thirty-seconds, an augmentation dot
    for dotted values, a hollow head for half and whole notes, a bracketed `3`
    over each triplet group (just the number for a lone triplet note with
    nothing to bracket), and the matching rest glyph. Guitar Pro gives only a
    duration, so the value, the dot and the tuplet are derived from it (0.75
    quarter = dotted eighth, a third of one = triplet eighth). The **Rythme**
    legend panel spells out ronde/blanche/noire/croche/double-croche/pointée/
    triolet/silence against their glyphs;
  - the **chord diagrams** (scale strip, song chords, hover popover) use the
    same dots: each pressed fret is labelled by its interval in that chord
    (`R`, `3`, `5`, `b7`…) and colored to match, the open-string marker takes
    its note's color, a shape up the neck is marked by its starting fret as a
    bare bold number, and the card border keeps the chord's degree in the key;
  - chords aligned to the changes above the lyrics.
- **Playback**: tunable synth bass (presets), a real **backing track** synced
  to the bar grid, metronome, auto-scroll, a floating mini-transport that stays
  reachable while the sheet scrolls (SoundCloud-style waveform seek bar with
  color-coded section labels for one-click jumps, shift-drag range looping and
  a large bar/timecode readout), and karaoke lyric highlighting that follows
  the bars. The transport is tinted by the active source (MIDI/track) and view
  (chords/tab); in tab mode a section strip sits right above it. A
  **transposition stepper** sits beside the tempo (tab mode is unavailable while
  it is non-zero: transposing moves the chords and the playback, not the tab's
  frets, which would stay in the file's key).
- **App-wide player and playlist**: the audio engine is an app-level singleton,
  so playback survives navigation — the song keeps playing while you search,
  open another chart or edit the grid. A persistent **player bar** appears
  whenever the queue is non-empty, and the **playlist** popover (reachable from
  both that bar and the song transport) lists the queue with drag-reorder,
  remove and click-to-play: a title click plays the song *and* opens its sheet,
  the ▶ button plays it in the background without leaving the page.
- **In-browser MIDI synth** (SpessaSynth): upload **.sf2 / .sf3 / .dls** sound
  banks (SFZ isn't supported by the synth — convert to sf2 with Polyphone). An
  uploaded `.sf2` can be **compressed to `.sf3` on the server** (Vorbis samples,
  quality chosen at upload): the SoundFont rewriting is ours in Go, only the
  sample encoding is delegated to `ffmpeg` — without `ffmpeg` on `PATH` the
  upload is simply kept uncompressed.
  Fonts are typed **GM** (a full General-MIDI set — eligible as the one global
  default that renders every song) or **specific** (a subset: one voice/
  instrument — override-only, never the default); the type auto-detects from the
  preset coverage and can be forced in Config. Pick any preset of any uploaded
  bank per mixer channel via a fuzzy-search modal. Each mixer row keeps only
  **volume + pan**; all tone/FX shaping lives in the **pedalboard insert**
  (FX button): comp/sustain → drive → tube → modulation
  (chorus/tremolo/phaser) → 3-band EQ → volume → delay → reverb
  (hall/plate/spring), patched into that channel's audio path only, each pedal
  toggleable with its own knobs. A row's whole sound (instrument + pedalboard)
  can be saved as a **named preset**, stored server-side and reusable on every
  song. The synth reports its **boot stages**, soundfont download progress and
  engine errors in the transport bar, with a watchdog that names the stuck stage
  rather than hanging silently.
- **Per-channel MP3 overrides**: bind an existing backing stem to any MIDI mixer
  channel (e.g. the voice) — the synth channel mutes and the stem plays mixed
  into MIDI playback, kept in sync on one clock (pitch-preserving under tempo
  changes, with a per-track offset nudge). Unbind to return it to the backing
  panel. Overrides ride the MIDI master volume and get an automatic loudness
  makeup (quiet stem exports are boosted to compete with the synth's mastered
  level; the row's volume slider stacks on top).
- **Global tempo map**: the backing-sync grid (offset / tempo / section markers)
  is the song's one timeline — MIDI playback is rate-warped bar by bar to follow
  it, so synth channels and MP3 overrides stay locked together. The transport
  shows the map's **average tempo** (total beats over the real timeline, so it
  matches the song exactly rather than the base bpm), and that overrides the GP's
  embedded tempo on MIDI too. A **waveform
  sync editor** (🌊 in the mixer panels) shows the
  audio Audacity-style with the bar/beat grid, sections and chords overlaid:
  click a transient to pin the nearest bar there (per-bar tempo-map
  resolution), right-click to remove a marker, drag a line to fine-adjust —
  including the **first** one, which anchors the song's start on its own, where
  shift-drag slides the whole grid (offset) and takes every aligned bar with it.
  The **END** line pins where the song really ends, and backing playback stops
  there rather than running into the file's tail. A separate **START** flag
  (bottom edge, green) marks where *playback* actually begins — decoupled from
  the grid's bar 1, for a pre-intro or count-off in the audio that has no
  matching bar. It's a ghost at bar 1 until dragged; once pinned, Play (from
  stop) and the count-in target it instead of bar 1. Right-click clears it back
  to the bar-1 default. Wheel zooms, clicking the labels/ruler seeks. Edits
  stay a draft until **Save** applies them to the song.
- **Create**: author a chord grid of your own — pick a key and a **church mode**
  (Major/Ionian, Dorian, Phrygian, Lydian, Mixolydian, Minor/Aeolian, Locrian),
  drop in its diatonic chords, and play the structure over a **bourdon drone**
  with stackable **drum and bass pattern overlays** taken from the pattern
  library. Drone and overlays each get their own mixer strip (instrument +
  pedalboard, like the song mixer), the grid shows the full cycle including the
  silence bars, and structures are kept in the browser (localStorage).
- **Per-song, without touching the source file**: favourite, per-bar
  annotations (text + custom diagram), fingering overrides, display
  **transposition** (±11) that MIDI playback *and* the backing audio follow
  (SoundTouch pitch-shift, tempo preserved), markdown note.
- **MIDI generation**: a song with no `.mid` beside it is rendered on demand
  through **MuseScore** (`--mscore`, headless) and cached; Play generates it
  when it turns out to be missing. Without a MuseScore binary the feature is
  simply off.
- **Mobile**: the tab scrolls horizontally, the playing bar drops to the
  essentials, the audio graph and buffer are sized for phone-class devices, the
  audio context starts on the first gesture and the screen is held awake during
  playback.
- **Download** the original source file.
- **Light / dark theme**, persisted.
- **Extensible formats**: container decoding (BCFZ / BCFS / zip / raw gpif) and
  GPIF parsing **100 % in Go**, no cgo → single static binary.

## Install

Requires **Go ≥ 1.26** (the patch level is pinned in `go.mod`, see the comment
there) and **Node ≥ 18** (CI builds on the current LTS).

Optional, feature by feature: **MuseScore** for `.gp*` → `.mid` generation
(`--mscore`) and **ffmpeg** for `.sf2` → `.sf3` soundfont compression. Both are
detected at startup and their feature is simply off when missing.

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
| `--max-upload` (`MAX_UPLOAD`) | `2G` | max request body size — raise it for large soundfonts |
| `--dev` | off | permissive CORS for the Vite dev server |

Identity comes from a trusted SSO proxy in front of the app; the header names
and the group→role mapping are configurable:
`--auth-user-header` (`Remote-User`), `--auth-name-header` (`Remote-Name`),
`--auth-groups-header` (`Remote-Groups`), `--auth-ro-group` / `--auth-rw-group`
/ `--auth-admin-group` (comma-separated, each also an env var) and
`--auth-logout-url` for the link the UI redirects to.

### Docker

`Dockerfile` is multi-stage: it builds the SPA and a static, cgo-free server
binary, then copies it into a **prebuilt base image** (`Dockerfile.base`:
Debian slim + a headless MuseScore under xvfb + `ffmpeg`), so an app rebuild
never re-downloads MuseScore. Build the base once, then the app:

```sh
docker build -f Dockerfile.base -t jcosmao/vibescore-base .   # rarely
docker build -t vibescore .

docker run -p 8080:8080 \
  -v ~/path/to/GuitarPro:/music:ro \
  -v vibescore-data:/data \
  vibescore
```

- Mount the collection at `/music` (read-only is fine).
- The `/data` volume holds the index database, the uploaded backing stems and
  the uploaded soundfonts.
- `make docker` / `make docker-base` / `make docker-all` wrap the same builds
  and pushes (Docker Hub, `jcosmao/vibescore`).
- **CI publishes the app image too**: `.forgejo/workflows/docker.yml` builds it
  on every push to master and pushes `git.cosmao.info/<owner>/vibescore` with
  two tags, `latest` and the short commit SHA. The runner has no Docker daemon,
  so the build runs under **kaniko**: the job's container is the kaniko
  executor and it pulls the source itself as a git context (no
  `actions/checkout`: that image carries no Node, so JS actions cannot run in
  it). The instance host and scheme come from `GITHUB_SERVER_URL`, the address
  the runner itself reaches Forgejo on: hardcoding the public hostname made
  kaniko dial the public IP from inside the runner network and time out on the
  NAT hairpin. Both workflows need one repo secret, `REGISTRY_TOKEN`: a Forgejo
  access token with `read:repository` (git context) and `write:package`
  (registry).
- The registry answers the push with a token realm built from Forgejo's own
  `ROOT_URL` (`https://git.cosmao.info/v2/token`), which the cluster cannot
  route back to itself, so the push would time out where the clone did not. The
  job resolves the ingress service in-cluster (`INGRESS_SVCS`, Traefik by
  default) and maps the public name onto it in its own `/etc/hosts`; TLS still
  verifies, the SNI is unchanged. Moving the instance, or moving Traefik to
  another namespace, means editing `PUBLIC_HOST` / `INGRESS_SVCS` at the top of
  both workflows.
- The base image has its own **manual** workflow,
  `.forgejo/workflows/docker-base.yml` (run it from the Actions tab, inputs: MuseScore
  version tag + AppImage URL). It pushes
  `git.cosmao.info/<owner>/musescore:<version>`, which is what the app
  workflow's `BASE_IMAGE` points at; `make docker` still builds against the
  Docker Hub copy locally.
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

`make smoke` is the only check that **executes** the page. `npm run build`
accepts an undeclared identifier and `go test` never opens a browser, so a
missing import can kill playback on every platform while both stay green — which
is exactly what happened once. It indexes `testdata/` into a throwaway database,
serves it, opens a song, clicks Play and fails on any exception. It needs
chromium or chrome on `PATH` (or `CHROME=/path/to/binary`) and skips loudly
without one. It does not verify that sound comes out: the repo carries no
soundfont, so it stops at "no soundfont installed".

## API

REST API under `/api`. With the server running, the interactive docs (Redoc)
are at **http://localhost:8080/api/docs**, and the raw spec at
`/api/openapi.yaml`. Source schema:
[`internal/api/openapi.yaml`](internal/api/openapi.yaml).
