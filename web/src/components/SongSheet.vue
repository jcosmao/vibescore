<script setup>
import { computed, reactive, ref, watch, onMounted, onUnmounted } from 'vue'
import ChordDiagram from './ChordDiagram.vue'
import { chordDegree, degreeRank, degreeColorIndex, diatonicChords } from '../music.js'
import { chordShape, transposeSong } from '../chordlib.js'
import { createPlayer, previewSynth } from '../playback.js'
import { marked } from 'marked'
import { guess } from 'web-audio-beat-detector'
import {
  putAnnotation, deleteAnnotation, putChordOverride, deleteChordOverride,
  uploadBacking, deleteBacking, setBackingSync, backingAudioUrl,
  syncLyrics, clearLyricsSync,
} from '../api.js'

// Renders the converted song JSON like reference/viewer.html: a chord-diagram
// strip, then one row per section (bar-chord grid aligned with its lyrics).
const props = defineProps({
  song: { type: Object, required: true },
  songId: { type: [String, Number], default: null },
  annotations: { type: Array, default: () => [] },
  note: { type: String, default: '' },
})
const emit = defineEmits(['changed', 'save-note'])

// --- song-level markdown note ---
const noteEditing = ref(false)
const noteDraft = ref('')
const noteHtml = computed(() => (props.note ? marked.parse(props.note, { breaks: true }) : ''))
function startNote() {
  noteDraft.value = props.note || ''
  noteEditing.value = true
}
function saveNote() {
  emit('save-note', noteDraft.value)
  noteEditing.value = false
}
defineExpose({ startNote })

// --- lyrics sync with LRCLIB (manual; never automatic) ---
const lyricSyncing = ref(false)
const lyricSyncMsg = ref('')
const lyricsSynced = computed(() => !!props.song.lyrics_synced)
async function doSyncLyrics() {
  if (lyricSyncing.value || props.songId == null) return
  lyricSyncing.value = true
  lyricSyncMsg.value = ''
  try {
    const r = await syncLyrics(props.songId)
    lyricSyncMsg.value = `Synced ${r.matched}/${r.total} words from ${r.artist} – ${r.track}`
    emit('changed') // reload so the re-flowed lyrics render
  } catch (err) {
    lyricSyncMsg.value = String(err.message || err)
  } finally {
    lyricSyncing.value = false
  }
}
async function clearLyrics() {
  if (props.songId == null) return
  try {
    await clearLyricsSync(props.songId)
    lyricSyncMsg.value = ''
    emit('changed')
  } catch (err) {
    lyricSyncMsg.value = String(err.message || err)
  }
}

// Apply display transposition (semitones) to everything shown.
const view = computed(() => transposeSong(props.song, props.song.transpose || 0))

const meta = computed(() => view.value.metadata || {})

// Source file format tag + download link (from the indexed file on disk).
const fileFormat = computed(() => {
  const fn = props.song.filename || ''
  const ext = fn.includes('.') ? fn.split('.').pop() : ''
  return (ext || props.song.format || '').toUpperCase()
})

// --- per-bar annotations (text + optional custom chord diagram) ----------- //
// Keyed by absolute bar number. Local reactive map so edits show immediately.
const annMap = reactive({})
for (const a of props.annotations) annMap[a.bar] = a

const openBar = ref(null) // bar whose editor is open
const editing = ref(false)
const form = reactive({ text: '', name: '', frets: '', base: '' })

// Diagram shown in a chip's hover popover: the bar's annotation override if any,
// otherwise the chord's own diagram. null if neither exists.
function popDiagram(bar, chord) {
  const a = annMap[bar]
  if (a && a.diagram) return a.diagram
  const c = chordMap.value[chord]
  if (c) return { name: chord, frets: c.frets, base_fret: c.base_fret }
  return null
}

function startEdit(bar) {
  openBar.value = bar
  editing.value = true
  const a = annMap[bar]
  form.text = a?.text || ''
  form.name = a?.diagram?.name || ''
  form.frets = a?.diagram ? serializeFrets(a.diagram.frets) : ''
  form.base = a?.diagram?.base_fret ? String(a.diagram.base_fret) : ''
}
function closeEdit() {
  editing.value = false
  openBar.value = null
}

// "x 3 2 0 1 0" -> [null,3,2,0,1,0]; "x"/"-"/"" = muted.
function parseFrets(s) {
  const toks = s.trim().split(/[\s,]+/).filter((t) => t !== '')
  return toks.map((t) => (/^\d+$/.test(t) ? parseInt(t, 10) : null))
}
function serializeFrets(frets) {
  if (!frets) return ''
  return frets.map((f) => (f === null || f === undefined ? 'x' : f)).join(' ')
}

async function saveAnn() {
  const bar = openBar.value
  const ann = { text: form.text.trim() }
  const frets = parseFrets(form.frets)
  if (frets.length) {
    ann.diagram = {
      name: form.name.trim() || '?',
      frets,
      base_fret: form.base ? parseInt(form.base, 10) : 0,
    }
  }
  try {
    await putAnnotation(props.songId, bar, ann)
    if (!ann.text && !ann.diagram) delete annMap[bar]
    else annMap[bar] = { bar, ...ann }
  } catch (e) {
    alert(String(e))
  }
  closeEdit()
}

async function removeAnn() {
  const bar = openBar.value
  try {
    await deleteAnnotation(props.songId, bar)
    delete annMap[bar]
  } catch (e) {
    alert(String(e))
  }
  closeEdit()
}
const chordMap = computed(() => view.value.chords || {})
// Song chords ordered by scale degree (I..VII first, then non-diatonic).
const chordEntries = computed(() =>
  Object.entries(view.value.chords || {}).sort(
    (a, b) => degreeRank(meta.value.key, a[0]) - degreeRank(meta.value.key, b[0])))
const overriddenSet = computed(() => new Set(view.value.chord_overrides || []))

// Diatonic chords (I..VII) of the song key, for the scale strip at the top.
const scaleChords = computed(() => diatonicChords(meta.value.key))

// Fingering for a scale chord: the song's own diagram if it uses that chord,
// otherwise a standard fingering from the library.
function scaleFrets(name) {
  const c = chordMap.value[name]
  if (c && c.frets) return { frets: c.frets, base_fret: c.base_fret || 0 }
  return chordShape(name) || { frets: null, base_fret: 0 }
}

// Roman-numeral degree of a chord within the song key ("" if not derivable).
function degree(name) {
  return chordDegree(meta.value.key, name)
}

// --- custom chord fingering override (per song chord) --------------------- //
const editChord = ref(null)
const cform = reactive({ frets: '', base: '' })
function startChordEdit(name, c) {
  editChord.value = name
  cform.frets = serializeFrets(c.frets)
  cform.base = c.base_fret ? String(c.base_fret) : ''
}
function closeChordEdit() {
  editChord.value = null
}
async function saveChord(name) {
  const frets = parseFrets(cform.frets)
  try {
    await putChordOverride(props.songId, name, {
      frets,
      base_fret: cform.base ? parseInt(cform.base, 10) : 0,
    })
    emit('changed')
  } catch (e) {
    alert(String(e))
  }
  closeChordEdit()
}
async function resetChord(name) {
  try {
    await deleteChordOverride(props.songId, name)
    emit('changed')
  } catch (e) {
    alert(String(e))
  }
  closeChordEdit()
}

// Colour by scale degree (I..VII), via CSS vars so the palette adapts to the
// light/dark theme. Non-diatonic chords get a neutral colour.
function chordColor(name) {
  const i = degreeColorIndex(meta.value.key, name)
  return i >= 0 ? `var(--deg-${i})` : 'var(--muted)'
}

// Always 4 bars per line, regardless of meter.
const barsPerLine = 4

// Per-bar render cells, carrying the chord forward across bars where the chord
// track left no symbol (the chord is still played — e.g. the rhythm guitar
// strikes it every bar). Each cell: { kind: 'chord'|'repeat'|'rest', chords }.
//  - chord  : the chord changes here  -> show name(s)
//  - repeat : same chord as the previous bar (re-struck or carried) -> "%"
//  - rest   : no chord sounding yet (leading bars) -> rest glyph
function barCells(bars) {
  let last = null
  return bars.map((b) => {
    const ch = b.chords || []
    if (ch.length) {
      const rep = last && ch.length === last.length && ch.every((c, k) => c === last[k])
      last = ch
      return { kind: rep ? 'repeat' : 'chord', chords: ch }
    }
    if (last) {
      // No chord change this bar: only the previous bar's LAST chord sustains.
      // "%" (repeat the whole previous bar) is only correct when that bar held a
      // single chord; after a multi-chord bar, show the one chord still sounding.
      const carried = [last[last.length - 1]]
      const rep = last.length === 1
      last = carried
      return { kind: rep ? 'repeat' : 'chord', chords: carried }
    }
    return { kind: 'rest', chords: [] }
  })
}
const sectionCells = computed(() => (view.value.sections || []).map((s) => barCells(s.bars || [])))

// --- playback ---
// Two independent sources: the synth (generated bass, uses `bpm`) or the
// backing track (real audio, uses `trackBpm` for the mapping/metronome). The
// metronome is independent of both and can play over either.
const playing = ref(false)
const source = ref('synth')   // 'synth' | 'track'
const bpm = ref(90)           // synth-mode tempo
const trackBpm = ref(120)     // backing-track tempo (metronome + time↔bar mapping)
const metronome = ref(true)
const autoscroll = ref(true)
const startBar = ref(0)
const currentBar = ref(0)
const metroOpen = ref(false)
let player = null

// live-tunable synth params (persisted as one JSON blob)
const synthOpen = ref(false)
const SYNTH_DEFAULTS = {
  engine: 'Synth', wave: 'triangle', octave: 2, volume: -10, wet: 0.4,
  cutoff: 400, filterQ: 1, detune: 0, portamento: 0,
  harmonicity: 1, modIndex: 5,
  attack: 0.04, decay: 0.2, sustain: 0.7, release: 0.6,
}
const synth = reactive({ ...SYNTH_DEFAULTS, ...readSynth() })
function readSynth() {
  try { return JSON.parse(localStorage.getItem('synth') || '{}') } catch { return {} }
}
watch(synth, () => localStorage.setItem('synth', JSON.stringify(synth)), { deep: true })

const BUILTIN_PRESETS = {
  Piano: { engine: 'Synth', wave: 'triangle', octave: 4, attack: 0.005, decay: 1.2, sustain: 0.0, release: 0.5, cutoff: 1800, filterQ: 1, wet: 0.3, volume: -8 },
  Bass: { engine: 'Synth', wave: 'triangle', octave: 2, attack: 0.04, decay: 0.2, sustain: 0.7, release: 0.6, cutoff: 400, filterQ: 1, wet: 0.4, volume: -10 },
  Pad: { engine: 'Synth', wave: 'sawtooth', octave: 3, attack: 0.6, decay: 0.4, sustain: 0.8, release: 1.5, cutoff: 900, filterQ: 1, wet: 0.7, volume: -14 },
  EPiano: { engine: 'FM', wave: 'sine', octave: 4, harmonicity: 3, modIndex: 8, attack: 0.005, decay: 1.0, sustain: 0.1, release: 0.6, cutoff: 2500, filterQ: 1, wet: 0.35, volume: -10 },
}
// user-saved presets (persisted)
const userPresets = reactive(readUserPresets())
function readUserPresets() {
  try { return JSON.parse(localStorage.getItem('synthPresets') || '{}') } catch { return {} }
}
watch(userPresets, () => localStorage.setItem('synthPresets', JSON.stringify(userPresets)), { deep: true })

function applyPreset(name) {
  const p = BUILTIN_PRESETS[name] || userPresets[name]
  if (p) Object.assign(synth, p)
}
function savePreset() {
  const name = prompt('Preset name?')
  if (!name) return
  userPresets[name] = { ...synth }
}
function deletePreset(name) { delete userPresets[name] }
function testSynth() { previewSynth({ ...synth }) }

const beatsPerBar = computed(() => {
  const ts = (meta.value.time_signatures || [])[0] || '4/4'
  const n = parseInt(ts, 10)
  return n > 0 ? n : 4
})

// metronome: volume + per-beat click pattern (0 off, 1 click, 2 accent)
const metroVol = ref(Number(localStorage.getItem('metroVol') ?? -14))
watch(metroVol, (v) => localStorage.setItem('metroVol', v))
const clicks = ref([])
watch(beatsPerBar, () => {
  const n = beatsPerBar.value
  const cur = clicks.value
  clicks.value = Array.from({ length: n }, (_, i) => (cur[i] != null ? cur[i] : i === 0 ? 2 : 1))
}, { immediate: true })
function cycleClick(i) {
  const next = [...clicks.value]
  next[i] = (next[i] + 1) % 3
  clicks.value = next
}

// Bars in play order with the effective (carried) chord per bar.
const flatBars = computed(() => {
  const out = []
  for (const sec of view.value.sections || []) {
    let last = null
    const bars = sec.bars || []
    for (let bi = 0; bi < bars.length; bi++) {
      const ch = bars[bi].chords || []
      if (ch.length) last = ch[ch.length - 1]
      // Carry the full chord list so the synth can play each change in the bar;
      // an empty bar sustains the last chord.
      out.push({
        absBar: sec.start_bar + bi,
        chord: ch.length ? ch[0] : last,
        chords: ch.length ? ch : (last ? [last] : []),
      })
    }
  }
  return out
})
function idxOfBar(absBar) { return flatBars.value.findIndex((b) => b.absBar === absBar) }

function scrollToBar(absBar) {
  const el = document.querySelector(`[data-bar="${absBar}"]`)
  if (el) el.scrollIntoView({ block: 'center', behavior: 'smooth' })
}

// --- backing track (real audio synced to the bar grid) ---
const hasBacking = computed(() => !!props.song.backing)
const trackOpen = ref(false)
const audioEl = ref(null)
const offset = ref(0) // seconds where bar 1 starts in the audio
const posIdxF = ref(0) // live fractional bar index (for the position readout)
const posAudio = ref(0) // live audio time
const posText = computed(() => {
  const i = Math.max(0, posIdxF.value)
  const bar = Math.floor(i) + 1
  const beat = Math.floor((i - Math.floor(i)) * beatsPerBar.value) + 1
  return `bar ${bar} · beat ${beat} · ${fmtTime(posAudio.value)}`
})
const markers = reactive({}) // absBar -> time(s)
let usingBacking = false
let raf = null

// load saved sync (offset, trackBpm, markers)
{
  const s = props.song.backing_sync
  if (s) {
    const syncData = typeof s === 'string' ? JSON.parse(s) : s
    if (typeof syncData.offset === 'number') offset.value = syncData.offset
    if (typeof syncData.bpm === 'number') trackBpm.value = syncData.bpm
    for (const m of syncData.markers || []) markers[m.bar] = m.time
  }
}
// the backing source needs a track; fall back to synth otherwise
watch(hasBacking, (h) => { if (!h) source.value = 'synth' }, { immediate: true })
// fully stop any playback (used when switching source so a paused engine can't
// resume on the wrong source)
function fullStop() {
  if (usingBacking) stopBacking()
  if (player) { player.stop(); player = null }
  playing.value = false
}
watch(source, (s) => { fullStop(); metronome.value = s === 'synth' })

const barDur = () => (60 / trackBpm.value) * beatsPerBar.value
// Raw anchors (no offset): bar 1 at 0 by tempo, plus each section marker pinning
// its bar to a tapped time. `offset` is then a GLOBAL shift applied on top, so it
// always moves the whole grid — with or without markers.
function rawAnchors() {
  const a = []
  const hasBar0 = Object.keys(markers).some((b) => idxOfBar(Number(b)) === 0)
  if (!hasBar0) a.push({ time: 0, idx: 0 })
  for (const bar of Object.keys(markers)) {
    const i = idxOfBar(Number(bar))
    if (i >= 0) a.push({ time: markers[bar], idx: i })
  }
  a.sort((x, y) => x.time - y.time)
  if (!a.length) a.push({ time: 0, idx: 0 })
  return a
}
// offset shifts the MP3 vs the bar/click grid: negative = the audio runs ahead
// of the clicks, positive = behind. The grid (bars + metronome) stays in sync
// with itself; only the audio slides.
function timeToIndex(tAudio) {
  const a = rawAnchors()
  const bd = barDur()
  const t = tAudio + offset.value
  if (t <= a[0].time) return a[0].idx - (a[0].time - t) / bd
  for (let i = 0; i < a.length - 1; i++) {
    if (t <= a[i + 1].time) {
      const s = a[i]
      const e = a[i + 1]
      const f = (t - s.time) / Math.max(0.001, e.time - s.time)
      return s.idx + f * (e.idx - s.idx)
    }
  }
  const last = a[a.length - 1]
  return last.idx + (t - last.time) / bd
}
function indexToTime(idx) {
  const a = rawAnchors()
  const bd = barDur()
  let raw
  if (idx <= a[0].idx) raw = a[0].time - (a[0].idx - idx) * bd
  else {
    raw = a[a.length - 1].time + (idx - a[a.length - 1].idx) * bd
    for (let i = 0; i < a.length - 1; i++) {
      if (idx <= a[i + 1].idx) {
        const s = a[i]
        const e = a[i + 1]
        const f = (idx - s.idx) / Math.max(0.0001, e.idx - s.idx)
        raw = s.time + f * (e.time - s.time)
        break
      }
    }
  }
  return raw - offset.value
}

// metronome layered over the backing track, scheduled on the audio clock with
// look-ahead (rAF would be too jittery). clickCtx is the WebAudio clock.
let clickCtx = null
let schedTimer = null
let lastScheduled = -Infinity // highest beat index already scheduled
function scheduleClick(when, accent) {
  const o = clickCtx.createOscillator()
  const g = clickCtx.createGain()
  o.type = 'square'
  o.frequency.value = accent ? 1568 : 880
  const vol = Math.pow(10, (metroVol.value || -14) / 20) * (accent ? 1 : 0.6)
  g.gain.setValueAtTime(vol, when)
  g.gain.exponentialRampToValueAtTime(0.0001, when + 0.05)
  o.connect(g).connect(clickCtx.destination)
  o.start(when)
  o.stop(when + 0.06)
}
function clickScheduler() {
  if (!playing.value || !usingBacking) { schedTimer = null; return }
  const audio = audioEl.value
  if (metronome.value && audio && !audio.paused) {
    const bpb = beatsPerBar.value
    const now = audio.currentTime
    const horizon = now + 0.15
    // derive the beat range from the *current* audio time each tick (so seeks /
    // pauses never leave a stale counter), skipping beats already scheduled.
    let beat = Math.max(Math.ceil(timeToIndex(now) * bpb), lastScheduled + 1)
    for (let guard = 0; guard < 64; guard++) {
      const beatTime = indexToTime(beat / bpb)
      if (!(beatTime <= horizon)) break // also breaks on NaN
      if (beatTime >= now - 0.03) {
        const bib = ((beat % bpb) + bpb) % bpb
        const mode = clicks.value[bib] != null ? clicks.value[bib] : bib === 0 ? 2 : 1
        if (mode > 0) scheduleClick(clickCtx.currentTime + Math.max(0, beatTime - now), mode === 2)
      }
      lastScheduled = beat
      beat++
    }
  }
  schedTimer = setTimeout(clickScheduler, 25)
}
function startClicks() {
  if (!clickCtx) clickCtx = new (window.AudioContext || window.webkitAudioContext)()
  lastScheduled = -Infinity
  clearTimeout(schedTimer)
  clickCtx.resume().then(() => { if (playing.value && usingBacking) clickScheduler() })
}
function stopClicks() { clearTimeout(schedTimer); schedTimer = null }
function resyncClicks() { lastScheduled = -Infinity } // after a seek

function startBacking() {
  if (player) { player.stop(); player = null }
  const audio = audioEl.value
  if (!audio) return
  if (startBar.value) audio.currentTime = Math.max(0, indexToTime(Math.max(0, idxOfBar(startBar.value))))
  audio.play()
  playing.value = true
  usingBacking = true
  startClicks()
  loopBacking()
}
function loopBacking() {
  if (!playing.value) return
  const audio = audioEl.value
  const idxF = timeToIndex(audio.currentTime)
  posIdxF.value = idxF
  posAudio.value = audio.currentTime
  // floor (not round) so a bar lights up exactly on its downbeat — in sync with
  // the metronome's accented click — and stays lit until the next bar starts.
  const idx = Math.floor(idxF + 1e-3)
  const fb = flatBars.value
  if (idx >= 0 && idx < fb.length) {
    const ab = fb[idx].absBar
    if (ab !== currentBar.value) {
      currentBar.value = ab
      if (autoscroll.value) scrollToBar(ab)
    }
  }
  raf = requestAnimationFrame(loopBacking)
}
function stopBacking() {
  const audio = audioEl.value
  if (audio) audio.pause()
  playing.value = false
  usingBacking = false
  if (raf) cancelAnimationFrame(raf)
  stopClicks()
  currentBar.value = 0
}

// mark a section's start at the current audio time
function markSection(absBar) {
  const audio = audioEl.value
  markers[absBar] = audio ? +audio.currentTime.toFixed(2) : 0
}
function clearMarker(absBar) { delete markers[absBar] }
function fmtTime(t) {
  if (t == null) return '—'
  const m = Math.floor(t / 60)
  const s = Math.floor(t % 60)
  const d = Math.floor((t % 1) * 10)
  return `${m}:${String(s).padStart(2, '0')}.${d}`
}
// theoretical time of a bar from the tempo, with bar 1 at 0s
function theoTime(absBar) {
  const i = idxOfBar(absBar)
  return i < 0 ? 0 : i * (60 / trackBpm.value) * beatsPerBar.value
}
// align the whole grid by tempo using this tapped point, then drop the marker
function offsetFromMarker(absBar) {
  const m = markers[absBar]
  if (m == null) return
  offset.value = +(theoTime(absBar) - m).toFixed(2)
  delete markers[absBar]
}

// persist sync (debounced)
let syncTimer = null
watch([offset, trackBpm, () => ({ ...markers })], () => {
  if (!hasBacking.value || props.songId == null) return
  clearTimeout(syncTimer)
  syncTimer = setTimeout(() => {
    const data = {
      offset: offset.value,
      bpm: trackBpm.value,
      markers: Object.keys(markers).map((b) => ({ bar: Number(b), time: markers[b] })),
    }
    setBackingSync(props.songId, data).catch(() => {})
  }, 600)
})

async function onLoadTrack(e) {
  const file = e.target.files && e.target.files[0]
  if (!file) return
  try {
    await uploadBacking(props.songId, file)
    emit('changed') // reload to pick up the backing url
  } catch (err) { alert(String(err)) }
}
async function removeTrack() {
  try { await deleteBacking(props.songId); emit('changed') } catch (err) { alert(String(err)) }
}
async function detectTempo() {
  try {
    const res = await fetch(backingAudioUrl(props.songId))
    const buf = await res.arrayBuffer()
    const ctx = new (window.AudioContext || window.webkitAudioContext)()
    const audioBuf = await ctx.decodeAudioData(buf)
    const t = await guess(audioBuf)
    ctx.close()
    if (t && t.bpm) trackBpm.value = Math.round(t.bpm)
  } catch (err) { alert('Tempo detection failed: ' + err) }
}

function startSynth() {
  if (usingBacking) stopBacking()
  let bars = flatBars.value
  if (!bars.length) return
  const from = bars.findIndex((b) => b.absBar === startBar.value)
  if (from > 0) bars = bars.slice(from)
  playing.value = true
  usingBacking = false
  player = createPlayer({
    bpm: () => bpm.value,
    beatsPerBar: beatsPerBar.value,
    bars,
    opts: () => ({
      metronome: metronome.value, bass: true,
      metroVol: metroVol.value, clicks: clicks.value,
      ...synth,
    }),
    onBar: (absBar) => { currentBar.value = absBar; if (autoscroll.value) scrollToBar(absBar) },
    onStop: () => { playing.value = false; player = null; currentBar.value = 0 },
  })
}

function togglePlay() {
  if (playing.value) { pausePlayback(); return }
  // resume if already engaged, else start fresh
  if (usingBacking) {
    const a = audioEl.value
    if (a) { a.play(); playing.value = true; startClicks(); loopBacking() }
  } else if (player) {
    player.resume(); playing.value = true
  } else if (source.value === 'track' && hasBacking.value) {
    startBacking()
  } else {
    startSynth()
  }
}
function pausePlayback() {
  playing.value = false
  if (usingBacking) { audioEl.value?.pause(); if (raf) cancelAnimationFrame(raf); stopClicks() }
  else player?.pause()
}

function onBarClick(absBar) {
  startBar.value = absBar
  currentBar.value = absBar
  if (source.value === 'track' && hasBacking.value && audioEl.value) {
    // jump the audio to that bar (keeps playing if it was)
    audioEl.value.currentTime = Math.max(0, indexToTime(Math.max(0, idxOfBar(absBar))))
    resyncClicks()
  } else {
    // synth mode: drop the current/paused engine so the next start is fresh from
    // the clicked bar. If it was playing, restart now (deferred so the shared
    // Tone.Transport settles); if paused, the next Play will start from here.
    const wasPlaying = playing.value && !usingBacking
    if (player) { player.stop(); player = null }
    if (wasPlaying) {
      playing.value = true
      setTimeout(() => { if (playing.value) startSynth() }, 40)
    }
  }
}

// keyboard navigation (ignored while typing in a field)
function curIdx() {
  const b = currentBar.value || startBar.value
  const i = idxOfBar(b)
  return i < 0 ? 0 : i
}
function jumpTo(absBar) {
  if (absBar == null) return
  onBarClick(absBar)
  scrollToBar(absBar)
}
function navBar(d) {
  const fb = flatBars.value
  if (!fb.length) return
  jumpTo(fb[Math.min(fb.length - 1, Math.max(0, curIdx() + d))].absBar)
}
function navSection(d) {
  const starts = (view.value.sections || []).map((s) => s.start_bar)
  if (!starts.length) return
  const cur = currentBar.value || startBar.value
  if (d > 0) jumpTo(starts.find((s) => s > cur) ?? starts[starts.length - 1])
  else { const p = starts.filter((s) => s < cur); jumpTo(p.length ? p[p.length - 1] : starts[0]) }
}
function onKey(e) {
  const el = document.activeElement
  if (el && /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName)) return
  switch (e.code) {
    case 'Space': e.preventDefault(); togglePlay(); break
    case 'ArrowRight': e.preventDefault(); navBar(1); break
    case 'ArrowLeft': e.preventDefault(); navBar(-1); break
    case 'ArrowDown': e.preventDefault(); navSection(1); break
    case 'ArrowUp': e.preventDefault(); navSection(-1); break
    case 'Home': e.preventDefault(); jumpTo(flatBars.value[0] && flatBars.value[0].absBar); break
    case 'KeyM': metronome.value = !metronome.value; break
  }
}
onMounted(() => {
  if (meta.value.tempo_bpm) {
    bpm.value = meta.value.tempo_bpm
    if (!(props.song.backing_sync && props.song.backing_sync.bpm)) trackBpm.value = meta.value.tempo_bpm
  }
  window.addEventListener('keydown', onKey)
})
onUnmounted(() => {
  player?.stop()
  if (raf) cancelAnimationFrame(raf)
  stopClicks()
  window.removeEventListener('keydown', onKey)
})

// Port of lyricBlock(): align chord names above each visual lyric line, but
// emit the chord row as tokens so each chord can keep its own colour.
function lyricLines(lyrics) {
  if (!lyrics) return []
  const at = {}
  ;(lyrics.chords || []).forEach((c) => { at[c.pos] = c.chord })
  const out = []
  let offset = 0
  for (const line of lyrics.text.split('\n')) {
    let row = ''
    for (let i = 0; i < line.length; i++) {
      const c = at[offset + i]
      if (c) {
        if (row.length < i) row += ' '.repeat(i - row.length)
        row += c + ' '
      }
    }
    out.push({ chordRow: row.trimEnd() ? tokenizeRow(row) : null, lyric: line || ' ' })
    offset += line.length + 1
  }
  return out
}

// Split a padded chord row into chord/whitespace tokens, preserving spacing.
function tokenizeRow(row) {
  const parts = []
  const re = /(\S+)|(\s+)/g
  let m
  while ((m = re.exec(row))) {
    if (m[1]) parts.push({ t: m[1], chord: true })
    else parts.push({ t: m[2], chord: false })
  }
  return parts
}
</script>

<template>
  <div class="song-meta">
    <span class="pill fmt" v-if="fileFormat">{{ fileFormat }}</span>
    <span class="pill">{{ meta.bars || '?' }} bars</span>
    <span class="pill">{{ (meta.time_signatures || []).join(', ') }}</span>
    <span class="pill" v-if="meta.key">🎼 {{ meta.key }}</span>
    <span class="pill" v-if="meta.tempo_bpm">♩ = {{ meta.tempo_bpm }} bpm</span>
    <span class="pill" v-if="meta.album">{{ meta.album }}</span>
  </div>

  <div class="lyrics-sync" v-if="songId != null">
    <button class="lyric-sync-btn" :disabled="lyricSyncing" @click="doSyncLyrics">
      🎤 {{ lyricSyncing ? 'Syncing…' : 'Sync lyrics with LRCLIB' }}
    </button>
    <button v-if="lyricsSynced" class="lyric-sync-clear" @click="clearLyrics" title="Revert to original layout">↺ Clear</button>
    <span v-if="lyricsSynced" class="pill ok">✓ synced</span>
    <span v-if="lyricSyncMsg" class="lyric-sync-msg">{{ lyricSyncMsg }}</span>
  </div>

  <div class="note-panel" v-if="songId != null && (note || noteEditing)">
    <div class="note-head">
      <span class="note-title">Notes</span>
      <button v-if="!noteEditing" class="note-edit" @click="startNote">✎ Edit</button>
    </div>
    <template v-if="noteEditing">
      <textarea v-model="noteDraft" rows="6" placeholder="Markdown supported…"></textarea>
      <div class="note-actions">
        <button @click="saveNote">Save</button>
        <button @click="noteEditing = false">Cancel</button>
      </div>
    </template>
    <div v-else class="md" v-html="noteHtml"></div>
  </div>

  <div class="scale" v-if="scaleChords.length">
    <h3>Scale — {{ meta.key }}</h3>
    <div class="scale-row">
      <div class="scale-chord" v-for="sc in scaleChords" :key="sc.roman">
        <span class="roman">{{ sc.roman }}</span>
        <ChordDiagram
          :name="sc.name"
          :frets="scaleFrets(sc.name).frets"
          :base-fret="scaleFrets(sc.name).base_fret"
          :color="chordColor(sc.name)"
        />
      </div>
    </div>
  </div>

  <div class="chords" v-if="chordEntries.length">
    <h3>Song chords</h3>
    <div class="chords-row">
      <div class="song-chord" v-for="[nm, c] in chordEntries" :key="nm">
        <span class="roman" v-if="degree(nm)">{{ degree(nm) }}</span>
        <ChordDiagram :name="nm" :frets="c.frets" :base-fret="c.base_fret" :color="chordColor(nm)" />
        <button
          v-if="songId != null && !props.song.transpose"
          class="chord-edit"
          :class="{ on: overriddenSet.has(nm) }"
          @click="startChordEdit(nm, c)"
        >✎ {{ overriddenSet.has(nm) ? 'edited' : 'fingering' }}</button>

        <div v-if="editChord === nm" class="annot-pop">
          <div class="annot-row">
            <label>Frets ({{ nm }})</label>
            <input v-model="cform.frets" placeholder="x 3 2 0 1 0  (x = étouffée)" />
          </div>
          <div class="annot-row">
            <label>Start fret</label>
            <input v-model="cform.base" placeholder="0" style="width:60px" />
          </div>
          <div class="annot-actions">
            <button @click="saveChord(nm)">Save</button>
            <button v-if="overriddenSet.has(nm)" @click="resetChord(nm)">Reset</button>
            <button @click="closeChordEdit">Cancel</button>
          </div>
        </div>
      </div>
    </div>
  </div>

  <!-- playback bar (just below the song chords) -->
  <div class="playbar" v-if="songId != null">
    <button class="play" @click="togglePlay"
      title="Play / Pause — Space&#10;← → bar · ↑ ↓ section · Home start · M metronome">{{ playing ? '⏸ Pause' : '▶ Play' }}</button>
    <span class="src" v-if="hasBacking">
      <button :class="{ on: source === 'synth' }" @click="source = 'synth'">Synth</button>
      <button :class="{ on: source === 'track' }" @click="source = 'track'">Track</button>
    </span>
    <button class="pmode toggle" :class="{ on: metronome }" @click="metronome = !metronome">Metronome</button>
    <button class="pmode toggle" :class="{ on: autoscroll }" @click="autoscroll = !autoscroll">Scroll</button>
    <span class="muted">Start: bar {{ startBar || 1 }} <span class="hint">(click a bar)</span></span>
    <span class="spacer" />
    <button class="pmode ico" :class="{ on: synthOpen }" @click="synthOpen = !synthOpen" title="Synth">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
        <line x1="4" y1="8" x2="20" y2="8" /><circle cx="9" cy="8" r="2.2" fill="var(--card)" />
        <line x1="4" y1="16" x2="20" y2="16" /><circle cx="15" cy="16" r="2.2" fill="var(--card)" />
      </svg>
    </button>
    <button class="pmode ico" :class="{ on: metroOpen }" @click="metroOpen = !metroOpen" title="Metronome">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round" stroke-linecap="round">
        <path d="M8 21 L10 4 h4 l2 17 Z" /><line x1="6.5" y1="21" x2="17.5" y2="21" /><line x1="13" y1="8" x2="16" y2="5" />
      </svg>
    </button>
    <button v-if="hasBacking" class="pmode ico" :class="{ on: trackOpen }" @click="trackOpen = !trackOpen" title="Backing track">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
        <line x1="4" y1="10" x2="4" y2="14" /><line x1="9" y1="5" x2="9" y2="19" />
        <line x1="14" y1="8" x2="14" y2="16" /><line x1="19" y1="3" x2="19" y2="21" />
      </svg>
    </button>
    <label v-else class="loadtrack ico" title="Load backing track">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
        <line x1="4" y1="10" x2="4" y2="14" /><line x1="9" y1="5" x2="9" y2="19" />
        <line x1="14" y1="8" x2="14" y2="16" /><line x1="19" y1="3" x2="19" y2="21" />
      </svg>
      <input type="file" accept="audio/*" @change="onLoadTrack" hidden />
    </label>
    <button class="pmode ico help"
      title="Shortcuts&#10;Space  play / pause&#10;← →   bar&#10;↑ ↓   section&#10;Home  start&#10;M     metronome">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <circle cx="12" cy="12" r="9" /><path d="M9.5 9.2a2.6 2.6 0 1 1 3.6 2.4c-.9.5-1.1 1-1.1 1.9" /><circle cx="12" cy="17" r="0.6" fill="currentColor" />
      </svg>
    </button>
  </div>

  <!-- backing track panel -->
  <div class="cfgpanel" v-if="songId != null && hasBacking" v-show="trackOpen">
    <div class="col-title">Backing track</div>
    <audio ref="audioEl" :src="backingAudioUrl(songId) + '?v=' + encodeURIComponent(song.backing)" controls preload="metadata" @ended="stopBacking" @seeked="resyncClicks"></audio>
    <div class="trow" v-if="playing && usingBacking"><span class="muted">▶ {{ posText }}</span></div>
    <div class="trow">
      <label>Offset <input type="number" step="0.05" v-model.number="offset" /> s</label>
      <label>Tempo <input type="number" v-model.number="trackBpm" /> bpm</label>
      <button @click="detectTempo">Auto-tempo</button>
      <label class="loadtrack repl">Replace<input type="file" accept="audio/*" @change="onLoadTrack" hidden /></label>
      <button class="danger" @click="removeTrack">Remove track</button>
    </div>
    <div class="markers">
      <div class="muted">Section markers — play the track, hit ⏺ when each section starts. “Theory” = time from tempo (bar 1 = 0s).</div>
      <div class="mrow mhead muted">
        <span>Section</span><span>Theory</span><span>Marked</span><span></span>
      </div>
      <div class="mrow" v-for="sec in view.sections" :key="sec.start_bar">
        <span class="mname">{{ sec.name }}</span>
        <span class="mtime muted">{{ fmtTime(theoTime(sec.start_bar)) }}</span>
        <span class="mtime">{{ markers[sec.start_bar] != null ? fmtTime(markers[sec.start_bar]) : '—' }}</span>
        <span class="mbtns">
          <button @click="markSection(sec.start_bar)" title="Mark current audio time">⏺</button>
          <button v-if="markers[sec.start_bar] != null" @click="offsetFromMarker(sec.start_bar)" title="Set global offset from this marker">↳ offset</button>
          <button v-if="markers[sec.start_bar] != null" class="del" @click="clearMarker(sec.start_bar)" title="Clear">×</button>
        </span>
      </div>
    </div>
  </div>

  <!-- metronome panel -->
  <div class="cfgpanel" v-if="songId != null && metroOpen">
    <div class="col-title">Metronome</div>
    <label class="cfg-row">Volume <input type="range" min="-40" max="12" step="1" v-model.number="metroVol" /> {{ metroVol }} dB</label>
    <div class="beats">
      <span class="pname">Clicks</span>
      <span class="beatrow">
        <button
          v-for="(m, i) in clicks" :key="i"
          class="beat" :class="'m' + m"
          @click="cycleClick(i)"
          :title="['off', 'click', 'accent'][m]"
        >{{ i + 1 }}</button>
      </span>
    </div>
    <p class="muted small">click a beat: off → click → accent</p>
  </div>

  <!-- synth panel -->
  <div class="cfgpanel" v-if="songId != null && synthOpen">
    <div class="col-title">Synth (generated bass)</div>
    <div class="presets">
      <span class="muted">Presets:</span>
      <button v-for="p in ['Piano', 'EPiano', 'Bass', 'Pad']" :key="p" @click="applyPreset(p)">{{ p }}</button>
      <button v-for="(_, name) in userPresets" :key="name" class="upreset" @click="applyPreset(name)">
        {{ name }} <span class="del" @click.stop="deletePreset(name)">×</span>
      </button>
      <button class="save" @click="savePreset">＋ Save</button>
      <button class="test" @click="testSynth">▶ Test</button>
    </div>
    <div class="synth-col">
      <label>Tempo <input type="range" min="40" max="240" step="1" v-model.number="bpm" /> {{ bpm }} bpm</label>
      <label>Engine
        <select v-model="synth.engine"><option>Synth</option><option>FM</option><option>AM</option></select>
      </label>
      <label>Wave
        <select v-model="synth.wave">
          <option>sine</option><option>triangle</option><option>sawtooth</option><option>square</option>
        </select>
      </label>
      <label>Octave <input type="range" min="1" max="5" step="1" v-model.number="synth.octave" /> {{ synth.octave }}</label>
      <label>Volume <input type="range" min="-40" max="0" step="1" v-model.number="synth.volume" /> {{ synth.volume }} dB</label>
      <label>Attack <input type="range" min="0" max="1" step="0.005" v-model.number="synth.attack" /> {{ synth.attack }} s</label>
      <label>Decay <input type="range" min="0" max="2" step="0.05" v-model.number="synth.decay" /> {{ synth.decay }} s</label>
      <label>Sustain <input type="range" min="0" max="1" step="0.05" v-model.number="synth.sustain" /> {{ Math.round(synth.sustain * 100) }} %</label>
      <label>Release <input type="range" min="0" max="3" step="0.05" v-model.number="synth.release" /> {{ synth.release }} s</label>
      <label>Cutoff <input type="range" min="100" max="4000" step="50" v-model.number="synth.cutoff" /> {{ synth.cutoff }} Hz</label>
      <label>Filter Q <input type="range" min="0" max="12" step="0.5" v-model.number="synth.filterQ" /> {{ synth.filterQ }}</label>
      <label>Detune <input type="range" min="-1200" max="1200" step="10" v-model.number="synth.detune" /> {{ synth.detune }} c</label>
      <label>Glide <input type="range" min="0" max="0.3" step="0.01" v-model.number="synth.portamento" /> {{ synth.portamento }} s</label>
      <label>Reverb <input type="range" min="0" max="1" step="0.05" v-model.number="synth.wet" /> {{ Math.round(synth.wet * 100) }} %</label>
      <template v-if="synth.engine === 'FM' || synth.engine === 'AM'">
        <label>Harmonics <input type="range" min="0.5" max="8" step="0.5" v-model.number="synth.harmonicity" /> {{ synth.harmonicity }}</label>
        <label v-if="synth.engine === 'FM'">Mod idx <input type="range" min="0" max="20" step="1" v-model.number="synth.modIndex" /> {{ synth.modIndex }}</label>
      </template>
    </div>
  </div>

  <div class="section" v-for="(sec, si) in view.sections" :key="si">
    <h2>{{ sec.name }} <span class="muted">(bar {{ sec.start_bar }})</span></h2>
    <div class="secrow">
      <div
        class="barchords"
        :style="{ gridTemplateColumns: `repeat(${barsPerLine}, minmax(0, 1fr))` }"
      >
        <div
          class="bar"
          v-for="(b, bi) in sec.bars"
          :key="bi"
          :data-bar="sec.start_bar + bi"
          :class="{
            annotated: annMap[sec.start_bar + bi],
            playing: currentBar === sec.start_bar + bi,
            startbar: startBar === sec.start_bar + bi,
            pick: true,
          }"
          @click="onBarClick(sec.start_bar + bi)"
        >
          <span class="barnum">{{ sec.start_bar + bi }}</span>
          <button
            v-if="songId != null"
            class="annot-btn"
            :class="{ has: annMap[sec.start_bar + bi] }"
            @click.stop="startEdit(sec.start_bar + bi)"
            :title="annMap[sec.start_bar + bi] ? 'Annotation (click to edit)' : 'Add annotation'"
          >{{ annMap[sec.start_bar + bi] ? '📝' : '＋' }}</button>

          <!-- rest: no chord sounding yet (leading bars) -->
          <span
            v-if="sectionCells[si][bi].kind === 'rest'"
            class="chip empty"
            title="rest / no chord"
          >𝄽</span>

          <!-- repeat: same chord as previous bar (struck again, % simile) -->
          <span
            v-else-if="sectionCells[si][bi].kind === 'repeat'"
            class="chip repeat"
            :style="{ color: chordColor(sectionCells[si][bi].chords[0]), borderColor: chordColor(sectionCells[si][bi].chords[0]) }"
            title="same chord repeated"
          >%</span>

          <!-- chord change: the chord name(s) -->
          <template v-else>
            <span
              v-for="c in sectionCells[si][bi].chords"
              :key="c"
              class="chip"
              :style="{ color: chordColor(c), borderColor: chordColor(c) }"
            >
              <span class="chip-name">{{ c }}</span>
              <span class="chip-deg" v-if="degree(c)">{{ degree(c) }}</span>
              <!-- one hover popover: annotation override (diagram + comment) when
                   present, else the chord's own diagram -->
              <span
                class="chip-pop"
                v-if="popDiagram(sec.start_bar + bi, c) || annMap[sec.start_bar + bi]?.text"
              >
                <div class="annot-text" v-if="annMap[sec.start_bar + bi]?.text">{{ annMap[sec.start_bar + bi].text }}</div>
                <ChordDiagram
                  v-if="popDiagram(sec.start_bar + bi, c)"
                  :name="popDiagram(sec.start_bar + bi, c).name"
                  :frets="popDiagram(sec.start_bar + bi, c).frets"
                  :base-fret="popDiagram(sec.start_bar + bi, c).base_fret"
                  :color="chordColor(c)"
                />
              </span>
            </span>
          </template>

          <!-- annotation editor (opens on click of the marker) -->
          <div v-if="openBar === sec.start_bar + bi && editing" class="annot-pop">
            <div class="annot-row">
              <label>Note</label>
              <textarea v-model="form.text" rows="2" placeholder="comment…"></textarea>
            </div>
            <div class="annot-row">
              <label>Chord</label>
              <input v-model="form.name" placeholder="nom (ex: C#m7)" />
            </div>
            <div class="annot-row">
              <label>Frets</label>
              <input v-model="form.frets" placeholder="x 3 2 0 1 0  (x = étouffée)" />
            </div>
            <div class="annot-row">
              <label>Start fret</label>
              <input v-model="form.base" placeholder="0" style="width:60px" />
            </div>
            <div class="annot-actions">
              <button @click.stop="saveAnn">Save</button>
              <button @click.stop="removeAnn" v-if="annMap[sec.start_bar + bi]">Delete</button>
              <button @click.stop="closeEdit">Cancel</button>
            </div>
          </div>
        </div>
      </div>
      <div class="lyrics" v-if="sec.lyrics">
        <template v-for="(l, li) in lyricLines(sec.lyrics)" :key="li">
          <pre v-if="l.chordRow" class="chordrow"><span
            v-for="(p, pi) in l.chordRow"
            :key="pi"
            :style="p.chord ? { color: chordColor(p.t), fontWeight: 600 } : null"
          >{{ p.t }}</span></pre>
          <pre>{{ l.lyric }}</pre>
        </template>
      </div>
    </div>
  </div>
</template>

<style scoped>
.barchords {
  display: grid;
  gap: 8px;
  flex: 1 1 420px;
  max-width: 520px;
  min-width: 0;
}
.bar {
  display: flex;
  align-items: stretch;
  gap: 4px;
  position: relative;
  padding: 10px 8px 9px 13px;
  min-height: 52px;
  background: var(--card);
  border: 1px solid var(--border);
  border-left: 3px solid var(--muted);
  border-radius: 6px;
}
.barnum {
  position: absolute;
  top: 1px;
  left: 4px;
  font-size: 9px;
  color: var(--muted);
  font-variant-numeric: tabular-nums;
}
.chip {
  flex: 1 1 0;
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 2px;
  font-size: 16px;
  font-weight: 700;
  line-height: 1;
  padding: 4px 4px;
  border: 1px solid currentColor;
  border-radius: 5px;
  white-space: nowrap;
  cursor: default;
}
.chip-deg {
  font-size: 10px;
  font-weight: 600;
  opacity: 0.8;
  font-variant-numeric: tabular-nums;
}
.chip.empty {
  color: var(--muted);
  border-color: transparent;
  font-weight: 400;
  font-size: 22px;
  line-height: 1;
}
.chip.repeat {
  font-size: 20px;
  border-style: dashed;
  opacity: 0.7;
}
/* hover popover: the guitar diagram for this chord, like the top strip */
.chip-pop {
  display: none;
  position: absolute;
  bottom: calc(100% + 6px);
  left: 50%;
  transform: translateX(-50%);
  z-index: 20;
  pointer-events: none;
}
.chip:hover .chip-pop {
  display: block;
}

/* scale strip + chord strip */
h3 {
  color: var(--muted);
  font-size: 12px;
  text-transform: uppercase;
  letter-spacing: 0.5px;
  margin: 0 0 8px;
}
.scale {
  margin: 18px 0 24px;
}
.chords {
  display: block;
  margin: 18px 0 30px;
}
.scale-row,
.chords-row {
  display: flex;
  flex-wrap: wrap;
  gap: 14px;
}
.scale-chord {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
}
.scale-chord .roman,
.song-chord .roman {
  font-size: 13px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  color: var(--fg);
}
.song-chord {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
}
.chord-edit {
  font-size: 11px;
  padding: 2px 6px;
  color: var(--muted);
}
.pill.fmt { font-weight: 600; letter-spacing: .5px; }
.lyrics-sync { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin: 2px 0 14px; }
.lyric-sync-btn { font-size: 12px; padding: 4px 10px; border-radius: 8px; cursor: pointer; }
.lyric-sync-btn:disabled { opacity: .6; cursor: default; }
.lyric-sync-clear { font-size: 12px; padding: 4px 8px; border-radius: 8px; cursor: pointer; }
.lyric-sync-msg { font-size: 12px; color: var(--muted); }
.pill.ok { color: #2e7d32; border-color: #2e7d32; }

.note-panel {
  margin: 8px 0 18px;
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 10px 14px;
  background: var(--card);
}
.note-head { display: flex; align-items: center; gap: 10px; }
.note-title { font-size: 12px; text-transform: uppercase; letter-spacing: .5px; color: var(--muted); }
.note-edit { margin-left: auto; font-size: 12px; padding: 3px 8px; }
.note-panel textarea { width: 100%; margin-top: 8px; font-family: inherit; font-size: 14px; }
.note-actions { display: flex; gap: 8px; margin-top: 8px; }
.note-empty { font-size: 13px; padding: 2px 0; }
.md { font-size: 14px; line-height: 1.5; }
.md :first-child { margin-top: 4px; }
.md :last-child { margin-bottom: 0; }
.md h1, .md h2, .md h3 { font-size: 1.05em; margin: 10px 0 4px; }
.md code { background: var(--bg); padding: 1px 4px; border-radius: 4px; }
.md pre { background: var(--bg); padding: 8px; border-radius: 6px; overflow-x: auto; }
.md a { color: var(--accent); text-decoration: underline; }
.md ul, .md ol { padding-left: 20px; margin: 4px 0; }
.md blockquote { border-left: 3px solid var(--border); margin: 4px 0; padding-left: 10px; color: var(--muted); }

.chord-edit.on {
  color: var(--accent);
  border-color: var(--accent);
}

/* annotations */
.bar.annotated {
  border-left-color: var(--accent);
}
.bar.playing {
  outline: 2px solid var(--accent);
  outline-offset: 1px;
}
.bar.startbar {
  box-shadow: inset 0 0 0 2px var(--accent);
}
.bar.pick { cursor: pointer; }
.bar.pick:hover { background: var(--border); }

.playbar {
  display: flex; align-items: center; gap: 14px; flex-wrap: wrap;
  margin: 4px 0 18px; padding: 8px 12px;
  border: 1px solid var(--border); border-radius: 10px; background: var(--card);
  font-size: 13px; color: var(--muted);
}
/* sober ghost buttons */
.playbar button {
  background: transparent; border: 1px solid transparent; border-radius: 7px;
  padding: 5px 9px; color: var(--fg); transition: background .12s, border-color .12s, color .12s;
}
.playbar button:hover:not(:disabled) { background: var(--border); border-color: transparent; }
.playbar .play {
  background: var(--accent); color: #1a1a1a; font-weight: 600; border: none; min-width: 84px;
}
.playbar .play:hover:not(:disabled) { filter: brightness(1.08); background: var(--accent); }
.playbar .pmode.on { color: var(--accent); background: var(--border); }
/* pill toggles (Metronome / Scroll) */
.playbar .toggle { border: 1px solid var(--border); border-radius: 14px; padding: 4px 12px; color: var(--muted); }
.playbar .toggle::before {
  content: ''; display: inline-block; width: 8px; height: 8px; border-radius: 50%;
  background: var(--muted); margin-right: 7px; vertical-align: middle; transition: background .12s;
}
.playbar .toggle.on { color: var(--fg); border-color: var(--accent); background: transparent; }
.playbar .toggle.on::before { background: var(--accent); }
.playbar .toggle:hover { background: var(--border); }
.playbar .ico { display: inline-flex; align-items: center; justify-content: center; padding: 5px; color: var(--muted); }
.playbar .ico:hover { color: var(--fg); background: var(--border); }
.playbar .ico.on { color: var(--accent); }
.playbar .ico svg { width: 18px; height: 18px; display: block; }
.playbar .help { margin-left: 2px; }
.playbar label { display: flex; align-items: center; gap: 5px; }
.playbar .spacer { flex: 1; }
.playbar .hint { font-size: 11px; opacity: 0.7; }
/* source toggle (Synth | Track) */
.playbar .src { display: inline-flex; border: 1px solid var(--border); border-radius: 7px; overflow: hidden; }
.playbar .src button { border: none; border-radius: 0; padding: 5px 12px; color: var(--muted); }
.playbar .src button:hover { background: var(--border); }
.playbar .src button.on { background: var(--accent); color: #1a1a1a; font-weight: 600; }

/* config panels (synth / metronome / backing track) */
.cfgpanel {
  display: flex; flex-direction: column; gap: 8px;
  width: fit-content; max-width: 100%;
  margin: -10px 0 18px; padding: 10px 12px;
  border: 1px solid var(--border); border-top: none;
  border-radius: 0 0 10px 10px; background: var(--card);
  font-size: 12px; color: var(--muted);
}
.cfgpanel .col-title { color: var(--fg); font-weight: 600; }
.cfgpanel .synth-col { display: flex; flex-direction: column; gap: 7px; }
/* name | slider | value, one control per row */
.cfgpanel label { display: grid; grid-template-columns: 78px 1fr 52px; align-items: center; gap: 10px; }
.cfgpanel label > input[type='range'] { width: 100%; }
.cfgpanel label > select { justify-self: start; }
.cfgpanel .presets { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.cfgpanel .presets button { font-size: 12px; padding: 3px 10px; }
.cfgpanel .presets .save { border-style: dashed; }
.cfgpanel .presets .test { margin-left: auto; font-weight: 600; }
.cfgpanel .presets .del { color: var(--muted); margin-left: 4px; }
.cfgpanel .presets .del:hover { color: var(--accent); }
.cfgpanel .beats { display: flex; align-items: center; gap: 10px; }
.cfgpanel .pname { color: var(--muted); width: 78px; }
.cfgpanel .small { font-size: 11px; margin: 0; }
.cfgpanel .beatrow { display: flex; gap: 5px; flex-wrap: wrap; }
.cfgpanel .beat { width: 28px; height: 28px; padding: 0; font-size: 12px; font-variant-numeric: tabular-nums; }
.cfgpanel .beat.m0 { opacity: 0.4; }
.cfgpanel .beat.m1 { color: var(--fg); border-color: var(--fg); }
.cfgpanel .beat.m2 { color: var(--accent); border-color: var(--accent); font-weight: 700; }
.cfgpanel audio { width: 100%; max-width: 520px; height: 32px; }
.cfgpanel .trow { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.cfgpanel .trow input[type='number'] { width: 70px; }
.cfgpanel .trow .danger { margin-left: auto; }
.cfgpanel .markers { display: flex; flex-direction: column; gap: 4px; }
.cfgpanel .mrow { display: grid; grid-template-columns: 150px 60px 60px auto; align-items: center; gap: 10px; }
.cfgpanel .mhead { font-size: 11px; }
.cfgpanel .mname { color: var(--fg); }
.cfgpanel .mtime { font-variant-numeric: tabular-nums; }
.cfgpanel .mbtns { display: flex; gap: 6px; }
.cfgpanel .mbtns button { font-size: 12px; padding: 2px 8px; }
.cfgpanel .mbtns .del { color: var(--muted); }
.loadtrack { cursor: pointer; }
.annot-btn {
  position: absolute;
  top: 0;
  right: 1px;
  padding: 0 2px;
  font-size: 11px;
  line-height: 1.2;
  background: none;
  border: none;
  color: var(--muted);
  opacity: 0;
  cursor: pointer;
}
.bar:hover .annot-btn,
.annot-btn.has {
  opacity: 1;
}
.annot-pop {
  position: absolute;
  top: calc(100% + 4px);
  left: 0;
  z-index: 30;
  min-width: 210px;
  max-width: 280px;
  padding: 10px;
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: 8px;
  box-shadow: 0 6px 20px rgba(0, 0, 0, 0.4);
  text-align: left;
}
.annot-text {
  font-size: 13px;
  white-space: pre-wrap;
  margin-bottom: 6px;
}
.annot-row {
  display: flex;
  flex-direction: column;
  gap: 3px;
  margin-bottom: 6px;
}
.annot-row label {
  font-size: 11px;
  color: var(--muted);
}
.annot-row input,
.annot-row textarea {
  font-size: 13px;
  width: 100%;
}
.annot-actions {
  display: flex;
  gap: 6px;
  flex-wrap: wrap;
}
.annot-actions button {
  font-size: 12px;
  padding: 4px 8px;
}
</style>
