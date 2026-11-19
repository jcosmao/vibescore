// Playback smoke test: the check that would have caught the ReferenceError in
// engine.js, where a missing import made every Play click throw and killed
// playback on every platform at once.
//
// Nothing else in the repo executes the page. `npm run build` is happy with an
// undeclared identifier (valid syntax, the bundler leaves it alone) and the Go
// tests never open a browser, so a whole class of fatal frontend bugs shipped
// green. This drives a real browser over the DevTools protocol: index the
// fixtures, serve them, open a song, click Play, and fail on any JS exception.
//
// What it does NOT do is verify that audio comes out — the repo carries no
// soundfont, so the synth is never built. It stops at "no soundfont installed",
// which is the expected end of the road here and is allowlisted below. The
// point is the path getting there without throwing.
import { spawn, spawnSync } from 'node:child_process'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import WebSocket from 'ws'

const PORT = Number(process.env.SMOKE_PORT || 8123)
const ROOT = new URL('../..', import.meta.url).pathname.replace(/\/$/, '')
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

// Messages that are expected on a test instance with no soundfont and no
// gesture-driven audio. Anything else fails the run.
const BENIGN = [
  'no soundfont installed',
  'The AudioContext was not allowed to start',
  'was not allowed to start',
]
const isBenign = (s) => BENIGN.some((b) => s.includes(b))

function findBrowser() {
  for (const bin of [process.env.CHROME, 'chromium', 'chromium-browser', 'google-chrome', 'google-chrome-stable']) {
    if (!bin) continue
    const r = spawnSync('command', ['-v', bin], { shell: true, encoding: 'utf8' })
    if (r.status === 0 && r.stdout.trim()) return r.stdout.trim().split('\n')[0]
  }
  return null
}

const browser = findBrowser()
if (!browser) {
  // CI sets SMOKE_REQUIRE_BROWSER so a missing browser fails instead of passing silently.
  if (process.env.SMOKE_REQUIRE_BROWSER) {
    console.error('FAIL: no chromium/chrome on PATH and SMOKE_REQUIRE_BROWSER is set')
    process.exit(1)
  }
  console.log('SKIP: no chromium/chrome on PATH (set CHROME=/path/to/binary to run this check)')
  process.exit(0)
}

const dir = mkdtempSync(join(tmpdir(), 'vibescore-smoke-'))
const db = join(dir, 'smoke.db')
const procs = []
function cleanup() {
  for (const p of procs) { try { process.kill(-p.pid, 'SIGKILL') } catch { /* already gone */ } }
  try { rmSync(dir, { recursive: true, force: true }) } catch { /* ignore */ }
}
process.on('exit', cleanup)
process.on('SIGINT', () => { cleanup(); process.exit(130) })

function run(cmd, args, opts = {}) {
  const r = spawnSync(cmd, args, { cwd: ROOT, encoding: 'utf8', ...opts })
  if (r.status !== 0) {
    console.error(`FAIL: ${cmd} ${args.join(' ')}\n${r.stdout || ''}${r.stderr || ''}`)
    process.exit(1)
  }
  return r.stdout
}

// 1. Index the checked-in fixtures into a throwaway DB — no dependency on
//    anyone's music collection.
console.log('· indexing testdata')
run('go', ['run', './cmd/indexer', '--root', join(ROOT, 'testdata'), '--db', db])

console.log('· starting server on :' + PORT)
const server = spawn('go', ['run', './cmd/server', '--db', db, '--root', join(ROOT, 'testdata'),
  '--backing', join(dir, 'backing'), '--addr', `127.0.0.1:${PORT}`],
{ cwd: ROOT, detached: true, stdio: ['ignore', 'pipe', 'pipe'] })
procs.push(server)

const base = `http://127.0.0.1:${PORT}`
let songId = null
for (let i = 0; i < 60; i++) {
  await sleep(1000)
  try {
    const r = await fetch(`${base}/api/songs?limit=1`)
    if (!r.ok) continue
    const d = await r.json()
    if (d.songs && d.songs.length) { songId = d.songs[0].id; break }
  } catch { /* not up yet */ }
}
if (songId == null) {
  console.error('FAIL: server never served an indexed song')
  process.exit(1)
}
console.log(`· song ${songId} indexed and served`)

// 2. Real browser. NOT --mute-audio: it stops AudioWorklet modules from loading,
//    which would blind this test to synth-boot failures later. Safe here because
//    the instance has no soundfont, so nothing is ever synthesized.
console.log('· launching browser')
const chrome = spawn(browser, ['--headless=new', '--no-sandbox', '--autoplay-policy=no-user-gesture-required',
  '--remote-debugging-port=9333', `${base}/song/${songId}`],
{ detached: true, stdio: 'ignore' })
procs.push(chrome)

let target = null
for (let i = 0; i < 30; i++) {
  await sleep(500)
  try {
    const list = await (await fetch('http://127.0.0.1:9333/json/list')).json()
    const page = list.find((t) => t.type === 'page')
    if (page) { target = page.webSocketDebuggerUrl; break }
  } catch { /* not up yet */ }
}
if (!target) {
  console.error('FAIL: browser never exposed a debuggable page')
  process.exit(1)
}

// 3. Drive it: wait for the sheet, click Play, watch for anything thrown.
const problems = []
const ws = new WebSocket(target, { perMessageDeflate: false })
let msgId = 0
const pending = new Map()
const send = (method, params = {}) => new Promise((res) => {
  const i = ++msgId
  pending.set(i, res)
  ws.send(JSON.stringify({ id: i, method, params }))
})
const evalJs = async (body, userGesture = false) => {
  const r = await send('Runtime.evaluate', { expression: `(() => { ${body} })()`, returnByValue: true, userGesture })
  if (r.exceptionDetails) return 'ERR: ' + (r.exceptionDetails.exception?.description || '').slice(0, 300)
  return r.result?.value
}

ws.on('message', (raw) => {
  const m = JSON.parse(raw)
  if (m.id && pending.has(m.id)) { pending.get(m.id)(m.result); pending.delete(m.id); return }
  if (m.method === 'Runtime.exceptionThrown') {
    const text = (m.params.exceptionDetails.exception?.description || m.params.exceptionDetails.text || '').slice(0, 500)
    if (!isBenign(text)) problems.push('exception: ' + text)
  }
  if (m.method === 'Runtime.consoleAPICalled' && m.params.type === 'error') {
    const text = m.params.args.map((a) => a.value ?? a.description ?? '').join(' ').slice(0, 500)
    if (!isBenign(text)) problems.push('console.error: ' + text)
  }
})

await new Promise((res) => ws.on('open', res))
await send('Runtime.enable')
// Audio is NOT muted (see above), so the one-bar count-in would click through
// the machine's speakers on every run. Turn it off before the app reads the
// setting, then reload so it starts with it.
await send('Page.enable')
await send('Page.addScriptToEvaluateOnNewDocument', { source: "try { localStorage.setItem('countIn', '0') } catch {}" })
await send('Page.reload')
await send('Log.enable')

// Wait for the Play control specifically, not just any button: the header has
// buttons long before the sheet has loaded its song.
let ready = false
for (let i = 0; i < 60; i++) {
  if (await evalJs("return !!(document.querySelector('button.playthis') || document.querySelector('button.play'))")) { ready = true; break }
  await sleep(500)
}
if (!ready) {
  const diag = await evalJs("return JSON.stringify({buttons: document.querySelectorAll('button').length, body: document.body.innerText.slice(0, 200)})")
  console.error('FAIL: no Play control appeared — the sheet never loaded\n  ' + diag)
  process.exit(1)
}
console.log('· sheet loaded')

// The sheet shows "Play this song" until the global player owns it, then the
// real transport appears; click whichever is present.
const clicked = await evalJs(
  "const b = document.querySelector('button.playthis') || document.querySelector('button.play');"
  + " if (!b) return null; b.click(); return b.className.split(' ')[0]", true)
if (!clicked || String(clicked).startsWith('ERR')) {
  console.error('FAIL: no Play control to click' + (clicked ? ' (' + clicked + ')' : ''))
  process.exit(1)
}
console.log(`· clicked .${clicked}`)
await sleep(8000)

// 4. Sound cues: open the edit grid, pin the first slot, and check that it
//    shows as set and reached the server as the user's 'cues' pref.
const cue = await evalJs(
  "const t = document.querySelector('.cuebtn'); if (!t) return 'no cue toggle'; t.click(); return 'ok'", true)
await sleep(500)
const pinned = cue !== 'ok' ? cue : await evalJs(
  "const s = document.querySelector('.section:not(.precount) .cuestop'); if (!s) return 'no cue stop'; s.click(); return 'ok'", true)
await sleep(1000)
const shown = pinned !== 'ok' ? pinned : await evalJs("return document.querySelector('.cuestop.on') ? 'ok' : 'stop not marked'")
const saved = await (await fetch(`${base}/api/songs/${songId}/prefs`)).json()
if (shown !== 'ok' || !(saved.cues && saved.cues.cues && saved.cues.cues.length === 1)) {
  console.error('FAIL: sound cue not pinned (' + shown + '), server has ' + JSON.stringify(saved.cues))
  process.exit(1)
}
console.log('· sound cue pinned and saved')

// 4b. Pre-roll: the count-in bars before bar 1 take a cue too (bar first-2).
const preOk = await evalJs(
  "const s = document.querySelector('.precount .cuestop'); if (!s) return 'no pre-roll bar'; s.click(); return 'ok'", true)
await sleep(1000)
const saved2 = await (await fetch(`${base}/api/songs/${songId}/prefs`)).json()
const preCue = saved2.cues && saved2.cues.cues && saved2.cues.cues.find((c) => c.bar < 1)
if (preOk !== 'ok' || !preCue) {
  console.error('FAIL: pre-roll cue not pinned (' + preOk + '), server has ' + JSON.stringify(saved2.cues))
  process.exit(1)
}
console.log(`· pre-roll cue pinned on bar ${preCue.bar}`)

// 5. Metronome and cue settings each open from their own caret, not the tempo menu.
for (const [i, title] of [[0, 'Metronome'], [1, 'Sound cues']]) {
  const r = await evalJs(
    `const c = document.querySelectorAll('.subcaret')[${i}]; if (!c) return 'no caret'; c.click(); return 'ok'`, true)
  await sleep(300)
  const menu = r !== 'ok' ? r : await evalJs(
    "const m = document.querySelector('.tmenu'); if (!m) return 'no menu';"
    + " return m.querySelector('.tm-title').textContent + (m.querySelector('input[type=range]') ? '' : ' (no slider)')")
  if (menu !== title) {
    console.error(`FAIL: ${title} caret opened "${menu}"`)
    process.exit(1)
  }
  await evalJs("document.querySelector('.tmenu-veil').click(); return 'ok'", true)
  await sleep(200)
}
console.log('· metronome and cue settings open from their own caret')

// 6. Configuration > Sharing renders (in-app navigation, the player keeps running).
await evalJs("history.pushState({}, '', '/config?tab=sharing'); dispatchEvent(new PopStateEvent('popstate')); return 'ok'")
let sharing = ''
for (let i = 0; i < 20 && sharing !== 'ok'; i++) {
  await sleep(250)
  sharing = await evalJs("return [...document.querySelectorAll('.config h3')].some((h) => h.textContent === 'Shared tags') ? 'ok' : 'missing'")
}
if (sharing !== 'ok') {
  console.error('FAIL: Configuration > Sharing did not render')
  process.exit(1)
}
console.log('· configuration sharing tab renders')

if (problems.length) {
  console.error('\nFAIL: playback threw\n  ' + [...new Set(problems)].join('\n  '))
  process.exit(1)
}
console.log('\nOK: the page boots and Play runs without throwing')
process.exit(0)
