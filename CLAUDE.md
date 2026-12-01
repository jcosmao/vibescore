# VibeScore

Self-hosted Guitar Pro library. Go API (Echo v5, pure-Go SQLite, no cgo) and a
Vue 3 SPA embedded in a single binary. Features and flags: `README.md`.

## Working with me

- I write in French, so answer in French, briefly. Code, comments, commits, docs
  and UI text are in English.
- "propose", "visuel" or "design": show a mockup or a real screenshot and do not
  edit the code. Wait for "implem" / "on implem".
- When I pick options ("1 2 3 et 6", "tout sauf le lecteur"), implement those
  and nothing else. Take visual requests literally and keep every existing
  option reachable, even if it moves to a menu.
- For a bug, find the root cause first (logs, real data, the built bundle). Say
  what is proven and what is only likely. If the cause is unclear, say so.
- For a review, check every finding against the code before reporting or fixing
  it: code that looks dead may be used by a scoped style or another view.
- Do not guess APIs, versions, flags or URLs. Check them.

## Map

| Path | Role |
| --- | --- |
| `cmd/server`, `cmd/indexer` | entry points |
| `internal/gpx` | container decoding, GPIF parsing, key detection |
| `internal/index` | incremental collection scan |
| `internal/store` | SQLite schema, migrations, queries |
| `internal/api` | routes, roles, audit log, sharing |
| `internal/midi`, `multitrack`, `soundfont` | MIDI processing, stem splitting, sf2 to sf3 |
| `web/src/player.js` | app-wide player and queue; playback survives navigation |
| `web/src/usePlayback.js`, `web/src/playback/` | playback engine, split by subsystem |
| `web/src/midiPlayer.js`, `ampSim.js` | SpessaSynth, per-channel FX, amp sim |
| `web/src/components/SongSheet.vue` | song page (large: read the relevant part first) |
| `web/src/components/transport/` | shared transport bar |

## Code

- Simplest solution that works. No abstraction for a single use, no speculative
  options, no refactoring outside the request.
- Comments explain why (a browser quirk, a past bug, a measured value), not what
  the code does. Keep existing ones accurate when the code changes.
- Plain ASCII punctuation in new text: no em dashes, smart quotes or emojis.
  Accented letters are fine. Use `Icon.vue` for UI icons, not Unicode glyphs.

## Backend

- Keep the server cgo-free. MuseScore, ffmpeg and ffprobe are optional: without
  them, only their own features are disabled.
- The database stores paths relative to `--root`. The collection may be
  read-only, so support `--uploads-dir` when writing scores.
- Migrations run when the database opens and must work on existing databases:
  add new columns to the schema and as an `ALTER TABLE`. Reindexing must never
  erase user data.
- For each new write route, choose who may call it: add it to the admin or
  read-only-allowed list in `Register` if needed, then check ownership in the
  handler. Practice state (stars, tags, mix, sync, transpose...) is per user;
  only an admin can make a setup the shared default. Cover permissions in tests.
- `/api/docs` is generated from the route table. There is no spec to edit.
- Treat uploads as hostile: allowlist extensions, cap body and decompressed
  sizes. Anything passed to `v-html` must be escaped, or sanitized with
  DOMPurify if it is HTML.
- After changing the parser or converter, run `make clear-cache`, or songs keep
  their cached JSON.
- Golden files (`testdata/*.json`) have no update flag. Regenerate them with a
  temporary program that calls `gpx.LoadSong` (2-space `MarshalIndent` plus a
  final newline), delete it, and check that only the intended fields changed.

## Frontend

- Check UI changes in dark and light, in all three palettes (default, Gruvbox,
  Catppuccin), and on desktop and phone. Use the CSS variables from `style.css`.
- On phones, `document.documentElement.scrollWidth` must equal `innerWidth`.
  Wider content makes the browser zoom out, and taps miss their targets.
- The song being viewed may not be the one playing. Check `isCurrent` before
  showing a cursor or controlling playback. Test MIDI and backing tracks, and
  seeking while playing, stopped and finished.
- Create or resume audio only after a user gesture. Avoid decoding or heavy work
  during playback: it causes audible stutter.
- Do not write vendor prefixes by hand when the build adds them. Vite 8
  (lightningcss) dropped `backdrop-filter` when `-webkit-backdrop-filter` was
  next to it. If a style has no effect, check the CSS in `web/dist`.
- `web/dist` is committed so that `go build` works without Node. After changing
  `web/src`, commit `index.html`, the new assets and the deleted old ones
  together. On a merge conflict in `web/dist`, rebuild it.
- The SPA is embedded at compile time: rebuild and restart the server to see a
  change. A browser reload is not enough.

## Checks

| Change | Run |
| --- | --- |
| Go | `make test` |
| `web/src` | `make smoke` (builds the SPA, then runs it in a browser) |
| Dependencies | `make security`, plus the checks for the code that uses them |
| Before pushing code | `make test && make security`, plus `make smoke` for web changes |

- A successful build does not prove that the page works; only `make smoke` runs
  it. If it skips because there is no browser, it did not pass. It has no
  soundfont, so it does not test the sound.
- Never pipe a check into `tail` or `grep` before a commit or push: the pipe
  hides its exit code. Use `set -o pipefail`, or log to a file and check the
  exit code.
- Headless browser: `--mute-audio` and `--disable-gpu` break AudioWorklet.
  Without them, sound may reach the speakers, so route it through a zero-gain
  node. Stop leftover Chromium processes afterwards.
- For visual changes, look at a screenshot of the real app.
- CI also runs `go test -race`, OSV, Trivy and hadolint.

## Git and releases

- Conventional commits: `feat(web): ...`, `fix(midi): ...`. One topic per
  commit. The body says what was wrong or why it changed.
- Update the README in the same commit when a feature, flag or requirement
  changes. Keep it short.
- Once I ask for a commit and the checks pass, push it to `origin/master`
  without asking again. If the push is rejected, fetch, rebase, rebuild
  `web/dist` if needed, and rerun the checks.
- A green push to `origin/master` deploys to production. Check the CI result
  before saying a change is live.
- Dependencies must be at least 7 days old, except for security fixes. Even
  then, prefer a fixed version that is old enough. Commit the lockfile.
- In CI, do not use `setup-go` or `setup-node`: their downloads can hang. Use
  the job image or a vendor download with timeouts and retries.
- Never print or commit secrets, including rendered manifests and deploy diffs.
  Show resource names only. Do not rely on regex redaction.
