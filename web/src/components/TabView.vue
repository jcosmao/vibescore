<script setup>
// Graphical tablature with a playback cursor (UG-style). Renders one or more
// selected fretted tracks overlaid on a shared staff: fret numbers placed within
// each bar by musical time as circles coloured by their interval in the chord
// sounding under them, a rhythm lane in engraved notes (Bravura), the playing
// techniques GP stores (arcs, slides, bends, vibrato, P.M. ...), and a vertical
// cursor that glides
// across the current bar driven by the playback head. GP string index 0 is the
// LOWEST string (drawn at the bottom).
import { ref, computed, watch, nextTick, onMounted, onUnmounted } from 'vue'
import { chordToneDegreeIndex, chordToneLabel } from '../music.js'
import { GLYPH, noteValue, beamsOf, headOf } from '../notation.js'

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
// seek:(barIdx, frac) · loop:(idxA, idxB) · chord-click: click a chord name to
// show its diagram (the parent owns the teleported popover) ·
// voicing-click: click a note of a stack to show the shape actually played there
const emit = defineEmits(['seek', 'loop', 'chord-click', 'voicing-click'])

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
function onNoteClick(ev, bar, layer, beat, n) {
  const v = beatVoicing(bar, layer, beat)
  if (v) emit('voicing-click', ev, { ...v, note: noteTitle(bar, layer, beat, n) })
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

// --- rhythm lane --------------------------------------------------------- //
// Real notes from the Bravura music font (SMuFL): a head on a notional line,
// the stem going up, beams at the stem tips next to the tab. Sizes follow the
// SMuFL engraving defaults at a 6px staff space: beams half a space thick and a
// quarter space apart. SVG with % x (bar-relative onset) and px y; px offsets
// from the onset go in a translate.
const SP = 6
const HW = 1.18 * SP          // notehead width
const SW = 1.3                // stem width
const BT = SP * 0.5           // beam thickness
const BG = SP * 0.25          // gap between beams
const STUB = SP * 1.3         // partial beam of a lone 16th inside a group
const R_LINE = 36             // notehead baseline in the 46px lane
const R_TOP = 15              // stem tips / top beam
const STEM_OFF = HW / 2 - SW  // stem's left edge from the onset (head centred on it)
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
  const beats = bar.layers[0] ? bar.layers[0].beats.filter((b) => !b.grace) : []
  const stems = beats.map((b) => {
    const nv = noteValue(b.dur)
    return {
      x: beatLeft(bar, b), rest: b.rest, v: nv.v, dot: nv.dot, tup: nv.tup,
      beams: beamsOf(nv.v), head: headOf(nv.v), stem: nv.v < 4, flag: '',
      glyph: b.rest ? (GLYPH.rest[nv.v] || GLYPH.rest[1]) : '',
      // whole rest hangs from the line, half rest sits on it
      restDy: nv.v >= 4 ? -SP : nv.v >= 2 ? 2 : 0,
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
      if (cur && cur.q === q && cur.tup === st.tup) cur.idx.push(i)
      else { cur = { q, tup: st.tup, idx: [i] }; groups.push(cur) }
    } else cur = null
  })
  // Per beam level, a beam joins two neighbours that both carry it; a note alone
  // at that level (the 16th after a dotted eighth) gets a short stub pointing at
  // its partner instead of the level running across the whole group.
  const beams = []
  const stubs = []
  for (const g of groups) {
    if (g.idx.length < 2) continue
    const lv = Math.max(...g.idx.map((i) => stems[i].beams))
    for (let l = 0; l < lv; l++) {
      const y = R_TOP + l * (BT + BG)
      g.idx.forEach((i, k) => {
        const a = stems[i]
        if (a.beams <= l) return
        const nx = k + 1 < g.idx.length ? stems[g.idx[k + 1]] : null
        const pv = k > 0 ? stems[g.idx[k - 1]] : null
        if (nx && nx.beams > l) beams.push({ x0: a.x, x1: nx.x, y })
        else if (!(pv && pv.beams > l)) stubs.push({ x: a.x, y, dx: k === 0 ? STEM_OFF : STEM_OFF + SW - STUB })
      })
    }
  }
  // lone short notes carry flags
  const grouped = new Set(groups.filter((g) => g.idx.length > 1).flatMap((g) => g.idx))
  stems.forEach((s, i) => { if (s.beams > 0 && !grouped.has(i)) s.flag = GLYPH.flag[s.v] || GLYPH.flag[0.125] })
  // one "3" per triplet group, centred over its stems; a triplet too long to be
  // beamed (quarter, half) gets its own
  const tuplets = groups.filter((g) => g.tup === 3)
    .map((g) => ({ x: (stems[g.idx[0]].x + stems[g.idx[g.idx.length - 1]].x) / 2 }))
  stems.forEach((st) => { if (st.tup === 3 && st.beams === 0 && !st.rest) tuplets.push({ x: st.x }) })
  return { stems, beams, stubs, tuplets }
}

// --- playing techniques ---------------------------------------------------- //
// Drawn from the PRIMARY track (the one the rhythm lane reads), in an SVG laid
// over each bar's grid: arcs, slides and vibrato on the strings; bends,
// articulations, harmonic / tap labels and the P.M. / let ring spans in a lane
// above the staff, shown only on lines that need it. Bars of a line share its
// width equally, so a mark reaching into the next bar just runs past 100%.
const ROW = 24      // px per string (matches .grid)
const FX_LANE = 40  // the effects lane above the staff
const FX_LABEL = 10 // lane rows (text baselines): labels / bend amounts
const FX_ART = 23   //   articulations
const FX_SPAN = 34  //   P.M. / let ring
const HARM_LABEL = { natural: 'N.H.', artificial: 'A.H.', pinch: 'P.H.', semi: 'S.H.', feedback: 'Fdbk.', tap: 'T.H.' }
const QUARTER = { 0.25: '¼', 0.5: '½', 0.75: '¾' }
// bend amount in hundredths of a tone -> "¼", "½", "full", "1½"
function bendLabel(v) {
  const q = Math.round(v / 25) / 4
  if (q === 1) return 'full'
  const w = Math.floor(q)
  return (w ? String(w) : '') + (QUARTER[q - w] || '')
}
function stringY(s) { return (staffStrings.value - 1 - s + 0.5) * ROW }
function playedBeats(barIdx) {
  const bar = bars.value[barIdx]
  return bar && bar.layers[0] ? bar.layers[0].beats.filter((b) => !b.grace) : []
}
// x of a beat of bar k, in % of bar `from`: the next bar starts at 100% when it
// sits on the same line; across a line break the mark stops at the barline.
function xFrom(from, k, beat) {
  if (k === from) return beatLeft(bars.value[k], beat)
  return lineOf(k) === lineOf(from) ? 100 + beatLeft(bars.value[k], beat) : 100
}
// the next struck note on string s after beat bi of bar barIdx (this bar or the next)
function nextOnString(barIdx, bi, s) {
  for (let k = barIdx; k <= barIdx + 1; k++) {
    const bt = playedBeats(k)
    for (let j = k === barIdx ? bi + 1 : 0; j < bt.length; j++) {
      const n = (bt[j].notes || []).find((m) => m.string === s)
      if (n) return { n, x: xFrom(barIdx, k, bt[j]) }
    }
  }
  return null
}
function nextBeat(barIdx, bi) {
  const bt = playedBeats(barIdx)
  if (bi + 1 < bt.length) return { b: bt[bi + 1], x: beatLeft(bars.value[barIdx], bt[bi + 1]) }
  const nb = playedBeats(barIdx + 1)
  return nb.length ? { b: nb[0], x: xFrom(barIdx, barIdx + 1, nb[0]) } : null
}
const topNote = (b) => (b.notes || []).reduce((t, n) => (!t || n.string > t.string ? n : t), null)
const hasFlag = (b, key) => !!b && (b.notes || []).some((n) => n[key])
function barFx(bar) {
  const out = { arcs: [], slides: [], ends: [], bends: [], vibs: [], marks: [], spans: [], graces: [], lane: false }
  const layer = bar.layers[0]
  if (!layer) return out
  const played = playedBeats(bar.idx)
  for (const b of layer.beats) {
    if (!b.grace) continue
    const x = beatLeft(bar, b)
    for (const n of b.notes || []) out.graces.push({ x, y: stringY(n.string) })
  }
  played.forEach((b, bi) => {
    const x = beatLeft(bar, b)
    const end = Math.min(100, ((b.start + b.dur) / bar.len) * 100)
    const ns = b.notes || []
    let slurred = false
    for (const n of ns) {
      const y = stringY(n.string)
      if (n.hopo || (n.slide & 3)) {
        const nx = nextOnString(bar.idx, bi, n.string)
        if (nx) {
          const label = n.hopo ? (nx.n.fret > n.fret ? 'h' : nx.n.fret < n.fret ? 'p' : '') : ''
          if (n.hopo || (n.slide & 2)) { out.arcs.push({ x1: x, x2: nx.x, y, label }); slurred = true }
          if (n.slide & 3) out.slides.push({ x1: x, x2: nx.x, y, d: nx.n.fret >= n.fret ? 5 : -5 })
        }
      }
      for (const k of [4, 8, 16, 32]) if (n.slide & k) out.ends.push({ x, y, k })
      if (n.bend) {
        const peak = Math.max(n.bend.origin, n.bend.middle, n.bend.dest)
        if (peak > 0) {
          out.bends.push({ x, y, label: bendLabel(peak), pre: n.bend.origin >= peak, release: n.bend.dest < peak })
          out.lane = true
        }
      }
      if (n.vibrato) out.vibs.push({ x1: x, x2: Math.max(x + 4, end), y, wide: n.vibrato === 'wide' })
    }
    // a phrasing slur (beat legato) between the top notes, unless h/p already drew one
    if (b.legato && !slurred) {
      const nx = nextBeat(bar.idx, bi)
      const t1 = topNote(b)
      const t2 = nx && topNote(nx.b)
      if (t1 && t2) out.arcs.push({ x1: x, x2: nx.x, y: Math.min(stringY(t1.string), stringY(t2.string)), label: '' })
    }
    const acc = ns.reduce((a, n) => a | (n.accent || 0), 0)
    const art = acc & 4 ? GLYPH.marcato : acc & 8 ? GLYPH.accent : acc & 1 ? GLYPH.staccato : ''
    const harm = ns.find((n) => n.harmonic)
    const txt = [harm ? (HARM_LABEL[harm.harmonic] || 'Harm.') : '', ns.some((n) => n.tapped) ? 'T' : ''].filter(Boolean).join(' ')
    if (art || txt) { out.marks.push({ x, art, txt }); out.lane = true }
  })
  // P.M. / let ring: runs of consecutive beats carrying the flag. The label only
  // where the run starts, the closing tick only where it ends; a run that goes on
  // into the next bar runs to the barline.
  for (const [key, label] of [['palmMute', 'P.M.'], ['letRing', 'let ring']]) {
    const prevBar = playedBeats(bar.idx - 1)
    let run = null
    played.forEach((b, bi) => {
      if (hasFlag(b, key)) {
        if (!run) run = { x1: beatLeft(bar, b), label: (bi > 0 ? hasFlag(played[bi - 1], key) : hasFlag(prevBar[prevBar.length - 1], key)) ? '' : label, open: false }
        run.x2 = Math.min(100, ((b.start + b.dur) / bar.len) * 100)
        if (bi === played.length - 1 && hasFlag(playedBeats(bar.idx + 1)[0], key)) { run.x2 = 100; run.open = true }
      } else if (run) { out.spans.push(run); run = null }
    })
    if (run) out.spans.push(run)
  }
  if (out.spans.length) out.lane = true
  return out
}
const fxByBar = computed(() => bars.value.map((bar) => barFx(bar)))
// lines that carry the effects lane (every bar of the line gets it, aligned)
const lineLane = computed(() => lines.value.map((ln) => ln.some((bar) => fxByBar.value[bar.idx].lane)))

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
    <svg class="defs" aria-hidden="true">
      <pattern id="tvVibS" width="6" height="6" patternUnits="userSpaceOnUse"><path class="vibp" d="M0,3 Q1.5,0 3,3 T6,3" /></pattern>
      <pattern id="tvVibW" width="8" height="8" patternUnits="userSpaceOnUse"><path class="vibp wide" d="M0,4 Q2,-0.5 4,4 T8,4" /></pattern>
    </svg>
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
              @click="emit('chord-click', $event, c)">{{ c.name }}</span>
          </div>
          <!-- effects lane spacer: bends, articulations, P.M. / let ring (drawn by
               the .fx overlay below); present on every bar of a line that needs it -->
          <div v-if="lineLane[li]" class="fxlane" />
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
                  class="fret" :class="{ tied: n.tie, dead: n.dead, wide: n.fret >= 10, harm: n.harmonic, grace: beat.grace }"
                  :data-bstart="beat.start"
                  :style="{ left: beat.grace ? `calc(${beatLeft(bar, beat)}% - 15px)` : beatLeft(bar, beat) + '%', top: stringTop(n.string) + '%',
                            '--dc': noteDegColor(bar, layer, beat, n) }"
                  :title="isStack(layer, beat) ? null : noteTitle(bar, layer, beat, n)"
                  @click="onNoteClick($event, bar, layer, beat, n)"
                >{{ fretLabel(n) }}</span>
              </template>
            </template>
            <!-- playing techniques (memoised per bar), over the grid and the
                 effects lane above it; % x, px y from the lane top -->
            <svg aria-hidden="true" class="fx" :style="{ top: -(lineLane[li] ? FX_LANE : 0) + 'px', height: `calc(100% + ${lineLane[li] ? FX_LANE : 0}px)` }">
              <g :transform="`translate(0 ${lineLane[li] ? FX_LANE : 0})`">
                <template v-for="(a, ai) in fxByBar[bar.idx].arcs" :key="'a' + ai">
                  <svg aria-hidden="true" :x="a.x1 + '%'" :width="Math.max(0.1, a.x2 - a.x1) + '%'" :y="a.y - 21" height="12"
                    viewBox="0 0 100 12" preserveAspectRatio="none" overflow="visible">
                    <path d="M0,12 Q50,-4 100,12" class="fxs" vector-effect="non-scaling-stroke" />
                  </svg>
                  <text v-if="a.label" class="fxt" :x="(a.x1 + a.x2) / 2 + '%'" :y="a.y - 19" text-anchor="middle">{{ a.label }}</text>
                </template>
                <line v-for="(sl, si) in fxByBar[bar.idx].slides" :key="'s' + si" class="fxs"
                  :x1="sl.x1 + '%'" :x2="sl.x2 + '%'" :y1="sl.y + sl.d" :y2="sl.y - sl.d" />
                <svg aria-hidden="true" v-for="(e, ei) in fxByBar[bar.idx].ends" :key="'e' + ei" :x="e.x + '%'" overflow="visible">
                  <line class="fxs" :x1="e.k >= 16 ? -22 : 11" :x2="e.k >= 16 ? -11 : 22"
                    :y1="e.y + ({ 16: 8, 32: -8, 4: 3, 8: -3 })[e.k]" :y2="e.y + ({ 16: 3, 32: -3, 4: 8, 8: -8 })[e.k]" />
                </svg>
                <svg aria-hidden="true" v-for="(g, gi) in fxByBar[bar.idx].graces" :key="'g' + gi" :x="g.x + '%'" overflow="visible">
                  <path class="fxs" :d="`M-15,${g.y - 7} Q-8,${g.y - 15} -2,${g.y - 10}`" />
                </svg>
                <!-- vibrato: from just right of the dot to the note's end -->
                <svg aria-hidden="true" v-for="(v, vi) in fxByBar[bar.idx].vibs" :key="'v' + vi" :x="v.x1 + '%'"
                  :width="(v.x2 - v.x1) + '%'" :y="v.y - (v.wide ? 17 : 15)" :height="v.wide ? 8 : 6" overflow="hidden">
                  <rect x="12" width="100%" height="100%" :fill="v.wide ? 'url(#tvVibW)' : 'url(#tvVibS)'" />
                </svg>
                <svg aria-hidden="true" v-for="(bd, bi) in fxByBar[bar.idx].bends" :key="'b' + bi" :x="bd.x + '%'" overflow="visible">
                  <template v-if="bd.pre">
                    <path class="fxs" :d="`M14,${bd.y - 10} V${-FX_LANE + FX_LABEL + 7}`" />
                    <path class="ink" :d="`M10.5,${-FX_LANE + FX_LABEL + 8} L14,${-FX_LANE + FX_LABEL + 3} L17.5,${-FX_LANE + FX_LABEL + 8} Z`" />
                    <text class="fxt" x="14" :y="-FX_LANE + FX_LABEL" text-anchor="middle">{{ bd.label }}</text>
                  </template>
                  <template v-else>
                    <path class="fxs" :d="`M9,${bd.y} Q18,${bd.y} 18,${-FX_LANE + FX_LABEL + 7}`" />
                    <path class="ink" :d="`M14.5,${-FX_LANE + FX_LABEL + 8} L18,${-FX_LANE + FX_LABEL + 3} L21.5,${-FX_LANE + FX_LABEL + 8} Z`" />
                    <text class="fxt" x="18" :y="-FX_LANE + FX_LABEL" text-anchor="middle">{{ bd.label }}</text>
                  </template>
                  <template v-if="bd.release">
                    <path class="fxs" :d="`M${bd.pre ? 16 : 20},${-FX_LANE + FX_LABEL + 6} Q32,${-FX_LANE + FX_LABEL + 6} 32,${bd.y - 9}`" />
                    <path class="ink" :d="`M28.5,${bd.y - 10} L32,${bd.y - 5} L35.5,${bd.y - 10} Z`" />
                  </template>
                </svg>
                <template v-for="(m, mi) in fxByBar[bar.idx].marks" :key="'m' + mi">
                  <text v-if="m.txt" class="fxt" :x="m.x + '%'" :y="-FX_LANE + FX_LABEL" text-anchor="middle">{{ m.txt }}</text>
                  <text v-if="m.art" class="mus" :x="m.x + '%'" :y="-FX_LANE + FX_ART" text-anchor="middle">{{ m.art }}</text>
                </template>
                <template v-for="(sp, spi) in fxByBar[bar.idx].spans" :key="'p' + spi">
                  <text v-if="sp.label" class="fxt" :x="sp.x1 + '%'" :y="-FX_LANE + FX_SPAN + 3.5" :transform="'translate(-6 0)'">{{ sp.label }}</text>
                  <svg aria-hidden="true" :x="sp.x1 + '%'" :width="Math.max(0.1, sp.x2 - sp.x1) + '%'" overflow="visible">
                    <line class="fxd" :x1="sp.label ? sp.label.length * 5.6 + 2 : 0" x2="100%" :y1="-FX_LANE + FX_SPAN" :y2="-FX_LANE + FX_SPAN" />
                  </svg>
                  <line v-if="!sp.open" class="fxs thin" :x1="sp.x2 + '%'" :x2="sp.x2 + '%'" :y1="-FX_LANE + FX_SPAN - 4" :y2="-FX_LANE + FX_SPAN + 4" />
                </template>
              </g>
            </svg>
          </div>
          <!-- rhythm lane (memoised per bar): Bravura heads, stems up, beams at the
               stem tips, flags, dots, rests and "3" over triplets -->
          <svg aria-hidden="true" class="rhythm">
            <template v-for="(st, si) in rhythmByBar[bar.idx].stems" :key="si">
              <text v-if="st.rest" class="mus rest" :x="st.x + '%'" :y="R_LINE + st.restDy" text-anchor="middle">{{ st.glyph }}</text>
              <template v-else>
                <text class="mus" :x="st.x + '%'" :y="R_LINE" :transform="`translate(${-HW / 2} 0)`">{{ st.head }}</text>
                <text v-if="st.dot" class="mus" :x="st.x + '%'" :y="R_LINE" :transform="`translate(${HW / 2 + 2.7} 0)`">{{ GLYPH.dot }}</text>
                <rect v-if="st.stem" class="ink" :x="st.x + '%'" :y="R_TOP" :width="SW" :height="R_LINE - 1 - R_TOP" :transform="`translate(${STEM_OFF} 0)`" />
                <text v-if="st.flag" class="mus" :x="st.x + '%'" :y="R_TOP" :transform="`translate(${STEM_OFF} 0)`">{{ st.flag }}</text>
              </template>
            </template>
            <svg aria-hidden="true" v-for="(bm, bmi) in rhythmByBar[bar.idx].beams" :key="'b' + bmi" :x="bm.x0 + '%'" :width="(bm.x1 - bm.x0) + '%'" overflow="visible">
              <rect class="ink" :x="STEM_OFF" :y="bm.y" width="100%" :height="BT" />
              <rect class="ink" x="100%" :y="bm.y" :width="SW" :height="BT" :transform="`translate(${STEM_OFF} 0)`" />
            </svg>
            <rect v-for="(sb, sbi) in rhythmByBar[bar.idx].stubs" :key="'s' + sbi" class="ink"
              :x="sb.x + '%'" :y="sb.y" :width="STUB" :height="BT" :transform="`translate(${sb.dx} 0)`" />
            <text v-for="(tp, ti) in rhythmByBar[bar.idx].tuplets" :key="'t' + ti" class="mus tup"
              :x="tp.x + '%'" :y="R_TOP - 3" text-anchor="middle" :transform="`translate(${STEM_OFF + SW / 2} 0)`">{{ GLYPH.tuplet3 }}</text>
          </svg>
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
  white-space: nowrap; cursor: pointer; }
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
/* harmonic: a diamond instead of a circle */
.fret.harm { width: 22px; height: 22px; border-radius: 0;
  clip-path: polygon(50% 0, 100% 50%, 50% 100%, 0 50%); }
/* grace note: a small dot just before the note it ornaments */
.fret.grace { width: 12px; height: 12px; font-size: 8.5px; }
/* playback cursor: a 2px vertical line with a soft glow. Degree I's dots are
   red too now, but they are round and static — the glowing moving line reads
   apart from them. */
.cursor { position: absolute; top: 0; left: 0; width: 2px; background: var(--playing);
  box-shadow: 0 0 7px color-mix(in srgb, var(--playing) 65%, transparent); border-radius: 2px;
  pointer-events: none; will-change: transform; z-index: 1; }
/* Rhythm lane under the grid: Bravura glyphs (SMuFL) at a 6px staff space,
   drawn as SVG (see rhythm()). Rests keep the accent colour so a silent beat
   doesn't read as another note. */
.rhythm { display: block; width: 100%; height: 46px; overflow: visible; }
.mus { font-family: var(--font-music); font-size: 24px; fill: var(--fg); }
.mus.rest { fill: var(--accent); }
.mus.tup { font-size: 17px; fill: var(--muted); }
.ink { fill: var(--fg); }
/* playing techniques overlay: under the note dots (z 1 vs 2), never clickable */
.fxlane { height: 40px; }
.fx { position: absolute; left: 0; width: 100%; overflow: visible; pointer-events: none; z-index: 1; }
.fxs { fill: none; stroke: var(--fg); stroke-width: 1.4; stroke-linecap: round; stroke-linejoin: round; }
.fxs.thin { stroke-width: 1; }
.fxd { stroke: var(--fg); stroke-width: 1; stroke-dasharray: 3 3; opacity: .8; }
/* labels (h / p, bend amounts, P.M., N.H., T): a halo in the page colour so a
   string line running behind them doesn't strike through */
.fxt { fill: var(--fg); font: italic 600 10.5px system-ui, sans-serif;
  paint-order: stroke; stroke: var(--bg); stroke-width: 3px; stroke-linejoin: round; }
.vibp { fill: none; stroke: var(--fg); stroke-width: 1.3; }
.vibp.wide { stroke-width: 1.6; }
.defs { position: absolute; width: 0; height: 0; overflow: hidden; }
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
