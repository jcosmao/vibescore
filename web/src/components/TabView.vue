<script setup>
// Graphical tablature with a playback cursor (UG-style). Renders one or more
// selected fretted tracks overlaid on a shared staff: fret numbers placed within
// each bar by musical time as circles coloured by their interval in the chord
// sounding under them, a rhythm lane (stems + beams grouped per beat, like UG),
// and a vertical cursor that glides
// across the current bar driven by the playback head. GP string index 0 is the
// LOWEST string (drawn at the bottom).
import { ref, computed, watch, nextTick, onMounted, onUnmounted } from 'vue'
import { chordToneDegreeIndex, chordToneLabel } from '../music.js'

const props = defineProps({
  tracks: { type: Array, default: () => [] }, // selected track objects (.tuning, .beats)
  chordsByBar: { type: Array, default: () => [] }, // [barIdx] -> [{ name, frac, color }]
  sectionsByBar: { type: Array, default: () => [] }, // [barIdx] -> section name ("" = none)
  sectionColorByBar: { type: Array, default: () => [] }, // [barIdx] -> label color ("" = default)
  lyrics: { type: Array, default: () => [] }, // [{ bar, start, text }] sung syllables
  // Bar index for the PAUSED/seek settle only; -1 while playing. The parent
  // freezes it to -1 during playback so this prop never changes mid-play — any
  // prop change re-renders this whole (heavy) tab, and a per-bar change caused a
  // visible glitch at each barline. During playback everything (cursor, karaoke,
  // scroll) is driven imperatively from posFn() in the rAF, so no prop changes
  // and the tab is never re-rendered.
  settleIdx: { type: Number, default: -1 },
  // Imperative live-position getter: returns the fractional play-order bar index
  // from the active source's smoothed audio clock. Read DIRECTLY each frame (no
  // reactive round-trip, no prop re-render) — this is what makes the cursor glide.
  posFn: { type: Function, default: null },
  playing: { type: Boolean, default: false },
  autoscroll: { type: Boolean, default: true },
  barsPerLine: { type: Number, default: 4 },
  loopRange: { type: Object, default: null }, // { a, b } play-order bar indices, inclusive
})
// seek:(barIdx, frac) · loop:(idxA, idxB) · chord-enter/leave: hover a chord
// name to show its diagram (the parent owns the teleported popover) ·
// voicing-enter: hover a note of a stack to show the shape actually played there
const emit = defineEmits(['seek', 'loop', 'chord-enter', 'chord-leave', 'voicing-enter'])

const staffStrings = computed(() =>
  props.tracks.reduce((m, t) => Math.max(m, t.tuning.length), 0) || 6)

const NOTE = ['C', 'C#', 'D', 'D#', 'E', 'F', 'F#', 'G', 'G#', 'A', 'A#', 'B']
function noteName(midi) { return NOTE[((midi % 12) + 12) % 12] }
const stringLabels = computed(() => {
  const t = props.tracks.reduce((a, b) => (b.tuning.length > (a ? a.tuning.length : 0) ? b : a), null)
  const tun = t ? t.tuning : []
  return Array.from({ length: staffStrings.value }, (_, r) =>
    tun.length ? noteName(tun[tun.length - 1 - r]) : '')
})

const barCount = computed(() => {
  let max = -1
  for (const t of props.tracks) for (const b of t.beats) if (b.bar > max) max = b.bar
  return max + 1
})

const bars = computed(() => {
  const n = barCount.value
  const out = Array.from({ length: n }, (_, i) => ({ idx: i, len: 0, layers: [] }))
  props.tracks.forEach((t, ti) => {
    const byBar = Array.from({ length: n }, () => [])
    for (const b of t.beats) {
      if (b.bar < 0 || b.bar >= n) continue
      byBar[b.bar].push(b)
      out[b.bar].len = Math.max(out[b.bar].len, b.start + b.dur)
    }
    out.forEach((bar, i) => bar.layers.push({ ti, tuning: t.tuning, beats: byBar[i] }))
  })
  for (const bar of out) if (bar.len <= 0) bar.len = 4
  return out
})

const lines = computed(() => {
  const out = []
  for (let i = 0; i < bars.value.length; i += props.barsPerLine) out.push(bars.value.slice(i, i + props.barsPerLine))
  return out
})

// dead note -> x; every other note -> the bare fret number. Tied (held, not
// restruck) notes used to be spelt "(3)", but the label now sits inside a fixed
// circle: they read as a faded dot instead (see .fret.tied).
function fretLabel(n) { return n.dead ? 'x' : String(n.fret) }
// Chord sounding at each point of a bar. A bar with no chord of its own repeats
// the previous one (that is what the sheet's "%" means), so the last chord is
// carried forward across bars — otherwise every such bar would lose its colours.
const chordSpans = computed(() => {
  const out = []
  let carry = ''
  for (let i = 0; i < barCount.value; i++) {
    const list = (props.chordsByBar[i] || []).slice().sort((a, b) => a.frac - b.frac)
    const spans = []
    if (carry && (!list.length || list[0].frac > 0)) spans.push({ frac: 0, name: carry })
    for (const c of list) spans.push({ frac: c.frac, name: c.name })
    if (spans.length) carry = spans[spans.length - 1].name
    out.push(spans)
  }
  return out
})
function chordAt(barIdx, frac) {
  let name = ''
  for (const s of (chordSpans.value[barIdx] || [])) {
    if (s.frac <= frac + 1e-6) name = s.name
    else break
  }
  return name
}
// The fingering actually played on one beat: a bar's chord name is only the
// grid's label, but the tab may hold several shapes under it (a bar with two
// voicings, or a chord the grid never names). Notes on this beat, laid out low
// string first like a diagram's frets; strings nobody plays are muted. Under two
// fretted notes there is no shape to draw, so single notes return null.
function beatVoicing(bar, layer, beat) {
  const tun = layer.tuning || []
  const notes = (beat.notes || []).filter((n) => n.string < tun.length)
  if (notes.filter((n) => !n.dead).length < 2) return null
  const frets = Array.from({ length: tun.length }, () => null)
  for (const n of notes) if (!n.dead) frets[n.string] = n.fret
  return { name: chordAt(bar.idx, beat.start / bar.len), frets, tuning: tun, bar: bar.idx }
}
// Two or more fretted notes on one beat: the notes that make up a shape, and so
// the notes whose reading moves from the native title into the popover.
function isStack(layer, beat) {
  const tun = layer.tuning || []
  return (beat.notes || []).filter((n) => !n.dead && n.string < tun.length).length >= 2
}
function onNoteEnter(ev, bar, layer, beat, n) {
  const v = beatVoicing(bar, layer, beat)
  if (v) emit('voicing-enter', ev, { ...v, note: noteTitle(bar, layer, beat, n) })
}
// A note's colour is its interval above the root of the chord under it — root,
// third, fifth, seventh — painted with the app's degree palette (the same
// --deg-N tokens as the chord tiles). Grey when the bar has no known chord.
function noteDegColor(bar, layer, beat, n) {
  const tun = layer.tuning || []
  if (n.dead || n.string >= tun.length) return 'var(--muted)'
  const i = chordToneDegreeIndex(chordAt(bar.idx, beat.start / bar.len), tun[n.string] + n.fret)
  return i >= 0 ? `var(--deg-${i})` : 'var(--muted)'
}
// Hover text for a note: the pitch it sounds and what that pitch is in the chord
// under it ("G#4 · b3 of Em"). Native title — the tab holds a thousand notes, so
// a real popover per note would cost far more than it is worth here.
function noteTitle(bar, layer, beat, n) {
  const tun = layer.tuning || []
  if (n.dead) return 'muted'
  if (n.string >= tun.length) return ''
  const midi = tun[n.string] + n.fret
  const pitch = noteName(midi) + (Math.floor(midi / 12) - 1)
  const chord = chordAt(bar.idx, beat.start / bar.len)
  const label = chordToneLabel(chord, midi)
  const tie = n.tie ? ' (tied)' : ''
  return label ? `${pitch} · ${label} of ${chord}${tie}` : pitch + tie
}
function beatLeft(bar, beat) { return Math.min(98, (beat.start / bar.len) * 100) }
// Beat-subdivision gridline positions (%) inside a bar: one per quarter note,
// excluding the barlines at 0 and end. Reads the bar's total length in quarters.
function beatLines(bar) {
  const out = []
  const n = Math.max(1, Math.round(bar.len))
  for (let q = 1; q < n; q++) out.push((q / bar.len) * 100)
  return out
}
function stringTop(s) { return ((staffStrings.value - 1 - s) + 0.5) / staffStrings.value * 100 }

// --- rhythm lane (UG-style) ------------------------------------------------- //
// GP hands us a duration in quarters and nothing else — no note value, no dot,
// no tuplet flag — so the WRITING is derived from that duration: 0.75 of a
// quarter is a dotted eighth, a third of one is a triplet eighth (an eighth
// squeezed to 2/3). Longest value first so a dotted eighth (0.75) is not read as
// a triplet quarter (0.666) by a sloppy tolerance.
const VALUES = [4, 2, 1, 0.5, 0.25, 0.125, 0.0625] // whole … 64th, in quarters
function noteValue(dur) {
  for (const v of VALUES) {
    const tol = v * 0.03
    if (Math.abs(dur - v) < tol) return { v, dot: false, tup: 1 }
    if (Math.abs(dur - v * 1.5) < tol) return { v, dot: true, tup: 1 }
    if (Math.abs(dur - v * 2 / 3) < tol) return { v, dot: false, tup: 3 }
  }
  return { v: dur, dot: false, tup: 1 } // unwritable duration: draw it plain
}
// Beams/flags for a note value: eighth 1, 16th 2, 32nd 3; quarter and longer 0.
// Reads the VALUE, not the duration — a triplet eighth lasts a third of a
// quarter but is still written with one beam, which the old duration-based
// count got wrong (it drew two, i.e. a 16th).
function beamsOf(v) { return v >= 1 ? 0 : Math.round(Math.log2(0.5 / v)) + 1 }
// The rest glyph for a value (Unicode musical symbols, as the bar grid already
// uses 𝄽 for a chordless bar). "" when the value has no glyph.
const REST_GLYPH = { 4: '𝄻', 2: '𝄼', 1: '𝄽', 0.5: '𝄾', 0.25: '𝄿', 0.125: '𝅀' }
// Build the rhythm for a bar from the PRIMARY (first) selected track: a mark per
// beat (stem + beams/flags, augmentation dot, hollow head for half and whole
// values, a rest glyph where nothing is struck) plus a "3" over each triplet run.
// Memoised per bar (recomputed only when the bars change, never per frame).
const rhythmByBar = computed(() => bars.value.map((bar) => rhythm(bar)))
// lyrics grouped by bar index
const lyricsByBar = computed(() => {
  const m = {}
  for (const l of props.lyrics) (m[l.bar] || (m[l.bar] = [])).push(l)
  return m
})
// Lyrics laid out per LINE (not per bar): a word wider than its bar can then
// borrow free space from the neighbouring bars instead of overlapping. Bars
// share the line width equally (flex: 1), so a syllable at fraction f of bar
// bi sits at (bi + f) / barsInLine of the lane.
const lineLyrics = computed(() => lines.value.map((ln) => {
  const out = []
  ln.forEach((bar, bi) => {
    for (const ly of (lyricsByBar.value[bar.idx] || [])) {
      const frac = Math.max(0, Math.min(0.99, ly.start / bar.len))
      out.push({ text: ly.text, bar: bar.idx, frac, left: ((bi + frac) / ln.length) * 100 })
    }
  })
  return out
}))
function rhythm(bar) {
  const beats = bar.layers[0] ? bar.layers[0].beats : []
  const stems = beats.map((b) => {
    const nv = noteValue(b.dur)
    return {
      x: beatLeft(bar, b), rest: b.rest, dot: nv.dot, tup: nv.tup,
      beams: beamsOf(nv.v),
      head: nv.v >= 2,            // half and whole carry a hollow head
      stem: nv.v < 4,             // a whole note is a head with no stem
      glyph: b.rest ? (REST_GLYPH[nv.v] || '𝄽') : '',
    }
  })
  // Beam groups: consecutive beamed notes inside the same quarter beat. A run of
  // triplets is beamed on its own — the tuplet breaks the group, so a triplet
  // pair is never beamed to the straight note beside it.
  const groups = []
  let cur = null
  beats.forEach((b, i) => {
    const q = Math.floor(b.start + 1e-6)
    const st = stems[i]
    if (st.beams > 0 && !b.rest) {
      if (cur && cur.q === q && cur.tup === st.tup) { cur.idx.push(i); cur.level = Math.max(cur.level, st.beams) }
      else { cur = { q, tup: st.tup, idx: [i], level: st.beams }; groups.push(cur) }
    } else { cur = null }
  })
  const beams = []
  for (const g of groups) {
    if (g.idx.length < 2) continue // single short note -> flags (drawn on the stem)
    const x0 = stems[g.idx[0]].x
    const x1 = stems[g.idx[g.idx.length - 1]].x
    for (let l = 0; l < g.level; l++) beams.push({ x0, x1, l })
  }
  // mark which short stems are lone (need flags rather than a beam)
  const grouped = new Set()
  for (const g of groups) if (g.idx.length >= 2) g.idx.forEach((i) => grouped.add(i))
  stems.forEach((s, i) => { s.flags = (s.beams > 0 && !grouped.has(i)) ? s.beams : 0 })
  // One "3" per triplet GROUP — the same grouping the beams use, so a bar of
  // nine triplet eighths reads as three marked groups, not one long run.
  const tuplets = []
  for (const g of groups) {
    if (g.tup !== 3) continue
    const x0 = stems[g.idx[0]].x
    const x1 = stems[g.idx[g.idx.length - 1]].x
    tuplets.push({ x0, x1, x: (x0 + x1) / 2, n: 3, bracket: g.idx.length >= 2 })
  }
  // triplets long enough to carry no beam (a triplet quarter or half) are never
  // grouped, so they get their own number and no bracket to draw
  stems.forEach((st) => { if (st.tup === 3 && st.beams === 0) tuplets.push({ x0: st.x, x1: st.x, x: st.x, n: 3, bracket: false }) })
  return { stems, beams, tuplets }
}

const lineOf = (barIdx) => Math.floor(barIdx / props.barsPerLine)
// whether the song exposes any structure tags at all (else the lane is hidden)
const hasSections = computed(() => props.sectionsByBar.some(Boolean))

// --- playback painting: FULLY imperative ------------------------------------ //
// The template renders ONCE per song/track change and (during playback) never
// re-renders: no per-frame value is read in the template OR fed in as a prop —
// a per-frame prop would re-render this whole tab every frame. Everything
// per-frame (cursor position, active-bar highlight, karaoke) works imperatively
// on cached DOM nodes, reading the live clock via posFn() — that keeps big tabs
// fluid. No reactive prop changes during playback at all (settleIdx is frozen).
const rootEl = ref(null)
const cursorEl = ref(null)
let barByIdx = new Map()   // bar idx -> { el, grid }
let barGeom = new Map()    // bar idx -> { x, y, w, h } grid box relative to the root
let sylsByLine = []        // line -> [{ el, bar, frac, sung }]
let lastActive = -1
// note highlight: per bar, the beats' fret elements grouped by onset, so the
// beat currently under the cursor can be lit (its fret numbers pop).
let beatsByBar = new Map() // bar idx -> [{ start, els: [span] }] sorted by start
let barLenByIdx = new Map()
let litEls = []            // fret spans currently carrying .on
let lastNoteKey = ''       // "bar:start" of the lit beat — skip repaint when unchanged
function collectDom() {
  barByIdx = new Map()
  beatsByBar = new Map()
  barLenByIdx = new Map()
  litEls = []
  lastNoteKey = ''
  sylsByLine = []
  lastActive = -1
  const root = rootEl.value
  if (!root) return
  for (const b of bars.value) barLenByIdx.set(b.idx, b.len)
  for (const el of root.querySelectorAll('.bar')) {
    const idx = Number(el.dataset.idx)
    barByIdx.set(idx, { el, grid: el.querySelector('.grid') })
    const groups = new Map()
    for (const f of el.querySelectorAll('.fret')) {
      const st = f.dataset.bstart
      if (st == null) continue
      if (!groups.has(st)) groups.set(st, { start: parseFloat(st), els: [] })
      groups.get(st).els.push(f)
    }
    beatsByBar.set(idx, [...groups.values()].sort((a, b) => a.start - b.start))
  }
  for (const lane of root.querySelectorAll('.linelyrics')) {
    const arr = []
    for (const s of lane.querySelectorAll('.syl')) {
      s.classList.remove('sung')
      arr.push({ el: s, bar: Number(s.dataset.bar), frac: parseFloat(s.dataset.frac || '0'), sung: false })
    }
    sylsByLine.push(arr)
  }
  measureGeom()
  const idx = place()
  paintKaraoke(idx, true)
  curLine = lineOf(idx) // seed so the first trackLine() doesn't yank the view
  paintLoop()
}
// Cache every bar's grid box RELATIVE to the root (scroll-invariant: both boxes
// move together, so the difference is stable while the page scrolls). The cursor
// then positions with pure arithmetic — no per-frame getBoundingClientRect, which
// forced a synchronous layout reflow every frame and made the cursor stutter.
// Recomputed only when the layout can actually change (content / resize).
function measureGeom() {
  barGeom = new Map()
  const root = rootEl.value
  if (!root) return
  const rr = root.getBoundingClientRect()
  for (const [idx, entry] of barByIdx) {
    if (!entry.grid) continue
    const gr = entry.grid.getBoundingClientRect()
    barGeom.set(idx, { x: gr.left - rr.left, y: gr.top - rr.top, w: gr.width, h: gr.height })
  }
}
// Place the cursor at play-order bar `idx`, fraction `f` through it. Cheap: one
// map lookup + a composited transform (no layout read/write).
function positionCursor(idx, f) {
  const c = cursorEl.value
  if (!c) return
  const g = barGeom.get(idx)
  if (!g) { c.style.display = 'none'; return }
  const frac = f < 0 ? 0 : f > 1 ? 1 : f
  c.style.display = 'block'
  c.style.height = g.h + 'px'
  c.style.transform = `translate(${g.x + frac * g.w}px, ${g.y}px)`
  paintNotes(idx, frac)
}
// Light the fret numbers of the beat the cursor is currently on: the last beat
// whose onset has been reached. Diff-guarded by "bar:start" so the class toggle
// (and its transform) only touches the DOM when the active beat changes.
function paintNotes(idx, frac) {
  const groups = beatsByBar.get(idx)
  const len = barLenByIdx.get(idx) || 4
  const q = frac * len
  let active = null
  if (groups) for (const g of groups) { if (g.start <= q + 1e-6) active = g; else break }
  const key = active ? idx + ':' + active.start : ''
  if (key === lastNoteKey) return
  lastNoteKey = key
  for (const el of litEls) el.classList.remove('on')
  litEls = active ? active.els : []
  for (const el of litEls) el.classList.add('on')
}
// shade the bars inside the loop region (imperative: rare change, no re-render)
function paintLoop() {
  const lr = props.loopRange
  for (const [idx, entry] of barByIdx) {
    const on = lr != null && idx >= lr.a && idx <= lr.b
    entry.el.classList.toggle('inloop', on)
  }
}
// diff-based karaoke: only touch classList when a syllable's state changes.
// Colour a bar's syllables all at once when the cursor REACHES that bar (at its
// start), not progressively across it: the words are de-overlapped so their
// on-screen order no longer matches musical onsets, and a late in-bar onset made
// the highlight land near the end of the measure instead of the beginning.
function paintLine(arr, cur, on) {
  for (const s of arr) {
    const want = on && s.bar <= cur
    if (want !== s.sung) { s.el.classList.toggle('sung', want); s.sung = want }
  }
}
function paintKaraoke(cur, all = false) {
  if (cur !== lastActive) { lastActive = cur; all = true }
  const on = props.playing
  if (all) {
    for (const arr of sylsByLine) paintLine(arr, cur, on)
  } else {
    const li = lineOf(cur)
    if (sylsByLine[li]) paintLine(sylsByLine[li], cur, on)
  }
}
// Cursor is driven by its OWN rAF while playing, reading the live position
// straight from the audio clock via posFn() every frame — no reactive value on
// the hot path, no per-frame re-render. posFn() returns a fractional play-order
// index; floor is the bar, remainder the fraction through it. When paused, the
// watchers below settle it once.
let cursorRaf = null
let curLine = -1 // active line, for scroll-on-line-change (imperative, no prop)
// Live fractional position: posFn() during play/pause, else the paused settleIdx.
function livePos() { return props.posFn ? props.posFn() : Math.max(0, props.settleIdx) }
// Place the cursor from the live position; returns the integer bar for karaoke/scroll.
function place() {
  const fi = livePos()
  const idx = Math.floor(fi + 1e-6)
  positionCursor(idx, fi - idx)
  return idx
}
// Scroll when the active line changes. A jump of two or more lines is deliberate
// navigation (section label, bar click) — follow it even when auto-scroll is off.
function trackLine(idx) {
  const nl = lineOf(idx)
  if (nl === curLine) return
  const prev = curLine
  curLine = nl
  if (prev < 0) return // first placement: don't yank the view
  if (!props.autoscroll && Math.abs(nl - prev) < 2) return
  nextTick(() => { const e = barByIdx.get(idx); if (e) e.el.scrollIntoView({ block: 'start', behavior: 'smooth' }) })
}
function cursorTick() {
  if (!props.playing) { cursorRaf = null; return }
  const idx = place()
  paintKaraoke(idx)
  trackLine(idx)
  cursorRaf = requestAnimationFrame(cursorTick)
}
watch(() => props.playing, (p) => {
  paintKaraoke(Math.floor(livePos() + 1e-6), true)
  if (p) { if (!cursorRaf) cursorRaf = requestAnimationFrame(cursorTick) }
  else { const idx = place(); paintKaraoke(idx); trackLine(idx) } // settle at the stop point
})
// While paused, a seek / bar click still moves the cursor + karaoke + scroll;
// while playing the rAF owns them and settleIdx is frozen, so this stays quiet.
watch(() => props.settleIdx, () => {
  if (props.playing || props.settleIdx < 0) return
  const idx = place()
  paintKaraoke(idx)
  trackLine(idx)
})
watch(() => props.loopRange, () => paintLoop(), { deep: true })
// re-collect when the rendered content actually changes (track/song switch)
watch([lines, lineLyrics], () => nextTick(collectDom))
let geomRO = null
onMounted(() => nextTick(() => {
  collectDom()
  // If we were switched into tab view WHILE already playing, the `playing`
  // watcher never fired (no false->true transition on this fresh mount), so the
  // cursor rAF wouldn't start and the cursor would sit frozen. Kick it here.
  if (props.playing && !cursorRaf) cursorRaf = requestAnimationFrame(cursorTick)
  // Re-measure on any layout change of the tab (window resize, font swap, wrap):
  // the cached geometry would otherwise go stale and misplace the cursor.
  if (rootEl.value && 'ResizeObserver' in window) {
    geomRO = new ResizeObserver(() => { measureGeom(); place() })
    geomRO.observe(rootEl.value)
  }
}))
onUnmounted(() => {
  if (cursorRaf) cancelAnimationFrame(cursorRaf)
  if (geomRO) geomRO.disconnect()
})
// Scroll-on-line-change is handled imperatively by trackLine() (from the cursor
// rAF while playing, and from the settleIdx watcher while paused) so no reactive
// prop drives it. The active line is pinned to the TOP of the viewport
// (block: 'start'); .bar carries a scroll-margin-top so it lands just below the
// sticky app header instead of under it.
// Pointer interaction on the staff: a plain click seeks to the exact spot
// (bar + fraction); a drag across bars selects a loop region. Bars carry
// data-idx, so we resolve the bar under the pointer from the event target.
let dragAnchor = -1  // play-order idx where a drag started (-1 = none)
function barIdxAt(e) {
  const el = e.target.closest ? e.target.closest('.bar') : null
  return el ? Number(el.dataset.idx) : -1
}
function onStaffDown(e) {
  if (e.button !== 0) return
  dragAnchor = barIdxAt(e)
}
function onStaffMove(e) {
  if (dragAnchor < 0) return
  const i = barIdxAt(e)
  if (i >= 0 && i !== dragAnchor) emit('loop', dragAnchor, i) // live update while dragging
}
function onStaffUp(e) {
  if (dragAnchor < 0) return
  const i = barIdxAt(e)
  const bar = barByIdx.get(dragAnchor)
  if (i === dragAnchor && bar) { // no drag -> seek to the clicked fraction
    const r = bar.el.getBoundingClientRect()
    const frac = r.width > 0 ? Math.max(0, Math.min(0.999, (e.clientX - r.left) / r.width)) : 0
    emit('seek', dragAnchor, frac)
  } else if (i >= 0) {
    emit('loop', dragAnchor, i)
  }
  dragAnchor = -1
}

// --- lyric collision avoidance --------------------------------------------- //
// Syllables are absolutely placed by their musical onset; when onsets are close
// their (nowrap) boxes overlap. This pass keeps the onset position but nudges any
// syllable right so it never overlaps the previous one. Onset positions are static
// per bar, so it runs on mount + on width changes (ResizeObserver) — NOT per frame.
const LYR_GAP = 4 // min px between adjacent syllable boxes
function fitLyrics(el) {
  const W = el.clientWidth || 1
  const kids = [...el.children]
  if (!kids.length) return
  // Forward pass: keep each syllable at its musical onset, but push it right so
  // it never overlaps the previous one. Order is preserved; onsets only drift
  // right, which is fine — approximate placement beats overlapping text.
  let prevRight = -Infinity
  for (const k of kids) {
    const pct = parseFloat(k.dataset.left || '0')
    let leftPx = (pct / 100) * W
    if (leftPx < prevRight + LYR_GAP) leftPx = prevRight + LYR_GAP
    k.style.left = leftPx + 'px'
    prevRight = leftPx + k.offsetWidth
  }
  // If the run spilled past the line end, slide the WHOLE run left by the
  // overflow (never below 0) — this shifts without re-introducing overlaps, so
  // the last word tucks back inside the line.
  const last = kids[kids.length - 1]
  const overflow = (parseFloat(last.style.left) + last.offsetWidth) - W
  if (overflow > 0) {
    const firstLeft = parseFloat(kids[0].style.left)
    const shift = Math.min(overflow, firstLeft) // don't push the first past 0
    if (shift > 0) for (const k of kids) k.style.left = (parseFloat(k.style.left) - shift) + 'px'
  }
}
const vLyricfit = {
  mounted(el) {
    fitLyrics(el)
    // Re-fit once the web font swaps in: glyph widths change after load, and a
    // stale (fallback-font) measurement under-spaces the syllables so they
    // overlap. The ResizeObserver misses this — the lane's box doesn't resize.
    if (document.fonts && document.fonts.ready) document.fonts.ready.then(() => fitLyrics(el))
    const ro = new ResizeObserver(() => fitLyrics(el)); ro.observe(el); el.__ro = ro
  },
  // Re-fit after every patch: fitLyrics owns `left` (no reactive binding
  // restores it), so a re-render that leaves the px positions untouched is fine,
  // but one that reorders/replaces syllables needs a fresh pass. It's idempotent
  // and the lane patches rarely (only on a track/song switch).
  updated(el) { fitLyrics(el) },
  unmounted(el) { if (el.__ro) el.__ro.disconnect() },
}
</script>

<template>
  <div class="tabview" v-if="tracks.length" ref="rootEl">
    <!-- single playback cursor for the whole tab, moved imperatively -->
    <i class="cursor" ref="cursorEl" style="display: none" />
    <div class="line" v-for="(ln, li) in lines" :key="li">
      <div class="staff" :style="{ '--strings': staffStrings }"
        @pointerdown="onStaffDown" @pointermove="onStaffMove" @pointerup="onStaffUp" @pointerleave="onStaffUp">
        <div
          v-for="(bar, bxi) in ln" :key="bar.idx"
          class="bar" :data-idx="bar.idx"
          :title="'Bar ' + (bar.idx + 1)"
        >
          <!-- structure lane: a tag (Intro / Verse / Chorus / Solo…) on a section's
               first bar. Always rendered (fixed height) so bars stay aligned. -->
          <div v-if="hasSections" class="seclane"><span v-if="sectionsByBar[bar.idx]" class="section-tag"
            :style="sectionColorByBar[bar.idx] ? { '--c': sectionColorByBar[bar.idx] } : null">{{ sectionsByBar[bar.idx] }}</span></div>
          <!-- chord name(s) for this bar, placed by onset -->
          <div class="chords">
            <span v-for="(c, ci) in (chordsByBar[bar.idx] || [])" :key="ci"
              class="chord" :style="{ left: (c.frac * 100) + '%', color: c.color || 'var(--accent)' }"
              @mouseenter="emit('chord-enter', $event, c)" @mouseleave="emit('chord-leave')">{{ c.name }}</span>
          </div>
          <div class="grid">
            <!-- measure number tucked at the top-left of each bar -->
            <span class="barnum">{{ bar.idx + 1 }}</span>
            <!-- faint beat-subdivision gridlines (one per quarter within the bar) -->
            <i v-for="(bl, k) in beatLines(bar)" :key="'bl' + k" class="beatline" :style="{ left: bl + '%' }" />
            <i v-for="r in staffStrings" :key="r" class="sline" :style="{ top: ((r - 0.5) / staffStrings * 100) + '%' }" />
            <!-- string-name labels in the left gutter of the line's first bar,
                 inside the grid so they share the exact line coordinates -->
            <template v-if="bxi === 0">
              <b v-for="(lbl, r) in stringLabels" :key="'sl' + r"
                class="slabel" :style="{ top: ((r + 0.5) / staffStrings * 100) + '%' }">{{ lbl }}</b>
            </template>
            <template v-for="layer in bar.layers" :key="layer.ti">
              <template v-for="(beat, bi) in layer.beats" :key="bi">
                <span
                  v-for="(n, ni) in beat.notes" :key="ni"
                  class="fret" :class="{ tied: n.tie, dead: n.dead, wide: n.fret >= 10 }"
                  :data-bstart="beat.start"
                  :style="{ left: beatLeft(bar, beat) + '%', top: stringTop(n.string) + '%',
                            '--dc': noteDegColor(bar, layer, beat, n) }"
                  :title="isStack(layer, beat) ? null : noteTitle(bar, layer, beat, n)"
                  @mouseenter="onNoteEnter($event, bar, layer, beat, n)" @mouseleave="emit('chord-leave')"
                >{{ fretLabel(n) }}</span>
              </template>
            </template>
          </div>
          <!-- rhythm lane (memoised per bar): stem + beams/flags per note, a dot
               for dotted values, a hollow head for half and whole notes, the
               matching rest glyph where nothing is struck, "3" over triplets -->
          <div class="rhythm">
            <template v-for="(st, si) in rhythmByBar[bar.idx].stems" :key="si">
              <b v-if="st.rest" class="rest" :style="{ left: st.x + '%' }">{{ st.glyph }}</b>
              <template v-else>
                <i v-if="st.stem" class="stem" :style="{ left: st.x + '%' }" />
                <i v-if="st.head" class="head" :style="{ left: st.x + '%' }" />
                <i v-if="st.dot" class="augdot" :style="{ left: st.x + '%' }" />
                <i v-for="f in st.flags" :key="'f' + f" class="flag" :style="{ left: st.x + '%', bottom: (4 + (f - 1) * 5) + 'px' }" />
              </template>
            </template>
            <i v-for="(bm, bi) in rhythmByBar[bar.idx].beams" :key="'b' + bi" class="beam"
              :style="{ left: bm.x0 + '%', width: (bm.x1 - bm.x0) + '%', bottom: (4 + bm.l * 5) + 'px' }" />
            <template v-for="(tp, ti) in rhythmByBar[bar.idx].tuplets" :key="'t' + ti">
              <i v-if="tp.bracket" class="tupbracket" :style="{ left: tp.x0 + '%', width: (tp.x1 - tp.x0) + '%' }" />
              <b class="tup" :style="{ left: tp.x + '%' }">{{ tp.n }}</b>
            </template>
          </div>
        </div>
      </div>
      <!-- lyric lane for the whole line: onset-placed words, de-overlapped by
           v-lyricfit across bar boundaries; karaoke colours via paintKaraoke.
           NOTE: `left` is owned entirely by fitLyrics (written in px). It must NOT
           be a reactive :style binding — Vue would re-apply the raw onset % on any
           re-render, reverting the de-overlap so close syllables pile up again. -->
      <div class="linelyrics" v-if="lineLyrics[li].length" v-lyricfit>
        <span v-for="(ly, yi) in lineLyrics[li]" :key="yi" class="syl"
          :data-left="ly.left" :data-bar="ly.bar" :data-frac="ly.frac.toFixed(4)">{{ ly.text }}</span>
      </div>
    </div>
  </div>
  <p v-else class="muted">No track selected.</p>
</template>

<style scoped>
.tabview { display: flex; flex-direction: column; gap: 26px; padding: 8px 0; position: relative; }
/* left padding = gutter for the string-name labels (which live inside the first
   bar's grid at left:-26px, so they share the lines' exact coordinates). Wide
   enough that a note dot on the first beat (centred ON the barline, so it juts
   10px into the gutter) doesn't cover the label. */
.staff { display: flex; align-items: flex-start; padding-left: 28px; }
/* chord lane above each bar */
/* structure lane: fixed height on every bar so the staffs stay aligned; only a
   section's first bar shows a coloured tag (Intro / Verse / Chorus / Solo…). */
.seclane { position: relative; height: 17px; }
.section-tag { display: inline-block; font-size: 11px; font-weight: 700; line-height: 1.2;
  padding: 0 6px; border-radius: 3px; white-space: nowrap; letter-spacing: .2px;
  --c: var(--accent); /* overridden per section for color-coded parts */
  color: var(--c); background: color-mix(in srgb, var(--c) 14%, transparent);
  border: 1px solid color-mix(in srgb, var(--c) 40%, transparent); }
.chords { position: relative; height: 16px; }
.chord { position: absolute; top: 0; transform: translateX(-1px); font-size: 12px; font-weight: 700;
  white-space: nowrap; cursor: help; }
.slabel { position: absolute; left: -26px; width: 14px; text-align: right; transform: translateY(-50%);
  font-size: 11px; font-weight: 600; line-height: 1; color: var(--muted); }
.bar { flex: 1; cursor: pointer; scroll-margin-top: calc(var(--header-h, 63px) + 12px); }
.bar:last-child .grid { border-right: 1px solid var(--border); }
.bar.inloop .grid { background: color-mix(in srgb, var(--accent) 12%, transparent); }
/* the fret grid (string lines). 24px/string: the notes are 20px dots, so the
   staff needs more room per string than bare numbers did. */
.grid { position: relative; height: calc(var(--strings) * 24px); border-left: 1px solid var(--border); }
/* String lines: 1px, NO translateY. The row centres land on whole pixels (24px
   per string), so a 1px line shifted by -50% straddled two device pixels and each
   got half the colour — which is what made the staff vanish at anything but 100%
   zoom. Drawn from the centre down instead: one crisp pixel, half a pixel below
   the dot centres, which nobody can see. Keep it crisp if this ever grows.
   Weight is then pure taste: 65% of --muted reads as a string rather than a
   rule, and stays legible now that it is not being halved. */
.sline { position: absolute; left: 0; right: 0; height: 1px;
  background: color-mix(in srgb, var(--muted) 65%, transparent); }
/* faint vertical beat-subdivision lines (one per quarter) to read the rhythm */
.beatline { position: absolute; top: 0; bottom: 0; width: 1px; background: var(--border); opacity: 0.45; }
/* measure number tucked above the top-left of each bar */
.barnum { position: absolute; left: 2px; top: -14px; font-size: 10px; font-weight: 600;
  color: var(--muted); font-variant-numeric: tabular-nums; pointer-events: none; }
/* Each note is a filled circle coloured by its scale degree (--dc), with the
   fret number inside. Fixed 20px round on every note: two-digit frets tighten
   the type (.wide) rather than stretching the dot into a pill. */
.fret { position: absolute; transform: translate(-50%, -50%); width: 18px; height: 18px;
  border-radius: 50%; display: grid; place-items: center; z-index: 2;
  font-size: 12px; font-weight: 700; line-height: 1; font-variant-numeric: tabular-nums;
  background: var(--dc, var(--muted)); color: var(--dot-ink);
  transition: outline-color .07s ease; }
/* dots sit ABOVE the cursor (z-index 2 vs 1): the line slides behind the notes
   instead of slicing through the number you are reading. */
.fret.wide { font-size: 10px; letter-spacing: -0.5px; }
/* Notes that are not struck read as hollow: a ringed dot with a tinted fill
   instead of a solid one. Tied (held) notes keep their degree colour — that is
   what the old "(3)" spelling carried; dead (muted) notes go grey with an 'x'.
   The tint (not full transparency) keeps the string line from crossing the
   middle of the dot. */
.fret.tied, .fret.dead { border: 2px solid var(--dc); color: var(--dc);
  background: color-mix(in srgb, var(--dc) 20%, var(--bg)); }
/* the beat currently under the cursor: the dot's colour slot is taken by the
   degree, so it is ringed in the theme foreground instead of recoloured. */
.fret.on { outline: 2px solid var(--fg); outline-offset: 1px; }
/* playback cursor: a 2px vertical line with a soft glow. Degree I's dots are
   red too now, but they are round and static — the glowing moving line reads
   apart from them. */
.cursor { position: absolute; top: 0; left: 0; width: 2px; background: #ff2f2f;
  box-shadow: 0 0 7px rgba(255, 47, 47, 0.65); border-radius: 2px;
  pointer-events: none; will-change: transform; z-index: 1; }
/* Dedicated rhythm lane under the grid: stems hang down, beams join groups,
   and the written value of each beat is spelt out — dot, hollow head, rest
   glyph, triplet bracket+number. Bigger and higher-contrast (--fg, not --muted)
   than the old lane so the shapes read without leaning on the legend every
   time; 34px tall clears the taller stems and leaves the bracket room at top. */
.rhythm { position: relative; height: 34px; }
.stem { position: absolute; bottom: 4px; width: 2px; height: 20px; background: var(--fg); transform: translateX(-50%); }
.beam { position: absolute; height: 3px; background: var(--fg); border-radius: 1px; }
/* a curved corner reads as a flag far better than the old rotated sliver did */
.flag { position: absolute; width: 9px; height: 7px; border-radius: 0 0 0 7px; background: var(--fg); }
/* half / whole note: hollow head at the foot of the stem (a whole has no stem) */
.head { position: absolute; bottom: 0; width: 9px; height: 7px; border: 1.5px solid var(--fg);
  border-radius: 50%; transform: translateX(-50%); }
/* augmentation dot, just right of the stem */
.augdot { position: absolute; bottom: 4px; margin-left: 4px; width: 4px; height: 4px;
  border-radius: 50%; background: var(--fg); }
/* rest: the value's own glyph, coloured apart from the stems so a silent beat
   doesn't just read as another faded note */
.rest { position: absolute; bottom: -2px; font-size: 18px; line-height: 1; font-weight: 400;
  color: var(--accent); transform: translateX(-50%); }
/* triplet bracket: a short overline across the grouped notes, "3" centred above
   it; a lone triplet note (nothing to bracket) gets just the number */
.tupbracket { position: absolute; top: 0; height: 8px; border-top: 1.5px solid var(--muted); }
.tup { position: absolute; top: -2px; font-size: 10px; font-weight: 700; line-height: 1;
  color: var(--muted); background: var(--bg); padding: 0 2px; transform: translateX(-50%); }
/* lyric lane spanning the whole line: onset-placed words, de-overlapped by
   fitLyrics across bar boundaries (28px = the staff's string-label gutter) */
.linelyrics { position: relative; height: 20px; margin: 3px 0 0 28px; overflow: hidden; }
.syl { position: absolute; top: 0; transform: translateX(-1px); font-size: 14px; color: var(--fg); white-space: nowrap; transition: color .12s ease; }
.syl.sung { color: var(--accent); font-weight: 600; }

/* phone: a 4-bar line squished into ~380px is unreadable. Give each bar a fixed
   width and let the line scroll horizontally instead of shrinking the frets.
   Lyrics are hidden here (they'd desync from the scrolled staff — read them in
   chords mode). */
@media (max-width: 640px) {
  .line { overflow-x: auto; overflow-y: hidden; -webkit-overflow-scrolling: touch; }
  .staff { width: max-content; }
  .bar { flex: 0 0 168px; }
  .linelyrics { display: none; }
}
</style>
