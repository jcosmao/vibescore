<script setup>
// SyncEditor — Audacity-style waveform of a backing stem with
// the song's whole known structure overlaid: bar lines, beats, section names
// and chords, all placed by the sync map (offset / tempo / markers). Dragging a
// bar line writes that bar's marker (building the tempo map visually);
// shift-dragging slides the whole grid (the offset).
//
// The FIRST bar line is draggable like any other: it writes a marker on bar 1,
// which anchors the song's start on its own. Sliding the whole grid (shift-drag)
// also moves the start, but it drags every bar already lined up with it — so
// pinning where the music actually begins had no way to leave the rest alone.
//
// Edits are a local DRAFT: the grid you drag lives in this component and only
// touches the song's sync map when Save is pressed (Cancel reverts to the
// saved map). The map is global to the song, so on Save the MIDI playback and
// the MP3 channel overrides re-align to the same grid.
import { ref, watch, computed, onMounted, onUnmounted, nextTick } from 'vue'
import { monoData, drawWaveform } from '../spectro.js'

const props = defineProps({
  tracks: { type: Array, required: true },        // backing stems [{id, name}]
  getBuffer: { type: Function, required: true },  // tid -> AudioBuffer | null
  ensureBuffers: { type: Function, required: true },
  flatBars: { type: Array, required: true },      // [{absBar, section, chords, sig}]
  markers: { type: Object, required: true },      // absBar -> grid time (audio + offset)
  offset: { type: Number, required: true },
  start: { type: Number, default: null }, // explicit playback-entry point (raw audio s); null = bar-1 default
  trackBpm: { type: Number, required: true },     // grid tempo (bar spacing between anchors)
  beatsPerBar: { type: Number, required: true },
  audioPos: { type: Number, default: 0 },          // playhead on the audio timeline
  playing: { type: Boolean, default: false },
  editable: { type: Boolean, default: true },
  fmtTime: { type: Function, required: true },
  colorFor: { type: Function, default: () => 'var(--accent)' }, // stem name -> pill color
})
const emit = defineEmits(['seek', 'save'])

const wrap = ref(null)      // sizing container
const specCv = ref(null)    // waveform/spectrogram layer
const gridCv = ref(null)    // grid/labels/playhead layer

const selTid = ref(null)    // which stem is displayed
const trackSel = computed(() => props.tracks.find((t) => t && t.id === selTid.value) || props.tracks[0] || null)
watch(() => props.tracks.map((t) => t.id).join(','), () => {
  if (!props.tracks.some((t) => t.id === selTid.value)) selTid.value = props.tracks[0] ? props.tracks[0].id : null
}, { immediate: true })

// --- draft sync map --------------------------------------------------------
// Local copy of markers + offset; every drag edits the draft. Save emits it to
// the parent (which owns persistence + playback re-sync), Cancel re-seeds.
const draftMarkers = ref({})
const draftOffset = ref(0)
const draftStart = ref(null)
const dirty = ref(false)
function seedDraft() {
  draftMarkers.value = { ...props.markers }
  draftOffset.value = props.offset
  draftStart.value = props.start
  dirty.value = false
}
// follow outside edits (⏺ buttons, offset field) as long as we have no draft
watch(() => [JSON.stringify(props.markers), props.offset, props.start], () => { if (!dirty.value) seedDraft() }, { immediate: true })
function save() {
  emit('save', { markers: { ...draftMarkers.value }, offset: draftOffset.value, start: draftStart.value })
  dirty.value = false
}
function cancel() { seedDraft(); drawGrid() }
// null = ghost at the implicit bar-1 time (idxToTime(0)); dragging (even the
// ghost) pins an explicit value. Raw AUDIO-domain seconds (unlike markers,
// which are grid-domain = audio + offset) — matches how backing.js consumes
// `pb.start` directly as a buffer offset.
function effectiveStart() { return draftStart.value != null ? draftStart.value : idxToTime(0) }

// Draft grid mapping — same piecewise-linear model as usePlayback's
// indexToTime: markers are anchors in the GRID domain (audio time + offset),
// bar 1 pinned at 0 unless a marker overrides it, constant tempo elsewhere.
function idxOfBar(absBar) { return props.flatBars.findIndex((b) => b.absBar === absBar) }
// the END anchor is keyed one past the last bar; its grid index is fb.length
const endBar = computed(() => {
  const fb = props.flatBars
  return fb.length ? fb[fb.length - 1].absBar + 1 : -1
})
function barOfIdx(i) {
  return i < props.flatBars.length ? props.flatBars[i].absBar : endBar.value
}
function anchorIdxOf(bar) {
  const i = idxOfBar(bar)
  if (i >= 0) return i
  if (bar === endBar.value) return props.flatBars.length
  return -1
}
function anchors() {
  const m = draftMarkers.value
  const a = []
  let hasBar0 = false
  for (const bar of Object.keys(m)) {
    const i = anchorIdxOf(Number(bar))
    if (i >= 0) { a.push({ time: m[bar], idx: i }); if (i === 0) hasBar0 = true }
  }
  if (!hasBar0) a.push({ time: 0, idx: 0 })
  a.sort((x, y) => x.idx - y.idx)
  return a
}
// effective tempo over the whole mapped grid (start -> END line): total
// quarter-note beats against the audio time they span, live on the draft.
const mapBpm = computed(() => {
  const fb = props.flatBars
  if (!fb.length) return 0
  // touch the draft so the readout follows edits
  void draftMarkers.value
  void draftOffset.value
  let quarters = 0
  for (const b of fb) {
    const p = String(b.sig || '4/4').split('/').map(Number)
    quarters += (p[0] > 0 ? p[0] : 4) * (4 / (p[1] > 0 ? p[1] : 4))
  }
  const span = idxToTime(fb.length) - idxToTime(0)
  if (!(span > 1)) return 0
  return quarters / (span / 60)
})
// cumulative quarter-note beats up to grid index i (sig-aware), for per-
// segment tempo readouts
function quartersAt() {
  const fb = props.flatBars
  const q = new Array(fb.length + 1)
  q[0] = 0
  for (let i = 0; i < fb.length; i++) {
    const p = String(fb[i].sig || '4/4').split('/').map(Number)
    q[i + 1] = q[i] + (p[0] > 0 ? p[0] : 4) * (4 / (p[1] > 0 ? p[1] : 4))
  }
  return q
}
// tempo of each anchored segment: [{ idx, bpm }] — the bpm that applies FROM
// this anchor's line to the next one.
function segmentBpms() {
  const a = anchors()
  if (a.length < 2) return []
  const q = quartersAt()
  const out = []
  for (let i = 0; i < a.length - 1; i++) {
    const s = a[i]
    const e = a[i + 1]
    const beats = (q[Math.min(e.idx, q.length - 1)] || 0) - (q[Math.min(s.idx, q.length - 1)] || 0)
    const span = e.time - s.time
    if (beats > 0 && span > 0.1) out.push({ idx: s.idx, bpm: beats / (span / 60) })
  }
  return out
}
function barDur() { return (60 / Math.max(1, props.trackBpm)) * Math.max(1, props.beatsPerBar) }
function idxToTime(idx) {
  const a = anchors()
  const bd = barDur()
  let raw
  if (idx <= a[0].idx) raw = a[0].time - (a[0].idx - idx) * bd
  else {
    raw = a[a.length - 1].time + (idx - a[a.length - 1].idx) * bd
    for (let i = 0; i < a.length - 1; i++) {
      if (idx <= a[i + 1].idx) {
        const s = a[i]
        const e = a[i + 1]
        raw = s.time + ((idx - s.idx) / Math.max(0.0001, e.idx - s.idx)) * (e.time - s.time)
        break
      }
    }
  }
  return raw - draftOffset.value
}

// view window: t0 = left edge (audio seconds), pps = pixels per second
const t0 = ref(0)
const pps = ref(0)          // 0 until sized (then fit whole track)
const busy = ref(false)
let dur = 0                 // displayed buffer duration
let mono = null             // cached mixdown of the displayed buffer
let monoRate = 44100
let monoTid = null

const BANDS = 34            // label strip height (sections + chords) above the audio view
function cssW() { return wrap.value ? wrap.value.clientWidth : 0 }
function specH() { return Math.max(40, (wrap.value ? wrap.value.clientHeight : 200) - BANDS) }
function xOf(t) { return (t - t0.value) * pps.value }
function tOf(x) { return t0.value + x / pps.value }

async function loadTrack() {
  const t = trackSel.value
  if (!t) return
  busy.value = true
  try {
    let buf = props.getBuffer(t.id)
    if (!buf) { await props.ensureBuffers(); buf = props.getBuffer(t.id) }
    if (trackSel.value !== t) return // a newer loadTrack() superseded this one
    if (!buf) return
    if (monoTid !== t.id) {
      mono = monoData(buf)
      monoRate = buf.sampleRate
      monoTid = t.id
    }
    dur = buf.duration
    if (!pps.value && cssW()) { t0.value = 0; pps.value = cssW() / dur }
    requestRender()
    drawGrid()
  } finally {
    if (trackSel.value === t) busy.value = false
  }
}
watch(trackSel, () => { monoTid = null; loadTrack() })

// --- audio layer: rendered for [rT0, rT1] into the canvas, re-rendered
// (debounced) when the view leaves that window or the zoom changes. -----------
let rT0 = 0, rT1 = 0, rPps = 0
let renderTimer = null
function requestRender(delay = 120) {
  clearTimeout(renderTimer)
  renderTimer = setTimeout(doRender, delay)
}
function doRender() {
  const cv = specCv.value
  if (!cv || !mono || !pps.value || !cssW()) return
  const w = cssW()
  const view = w / pps.value
  // render one viewport of margin each side, capped at ~3600 columns
  const margin = Math.min(view, Math.max(0, 3600 / pps.value - view) / 2)
  rT0 = Math.max(0, t0.value - margin)
  rT1 = Math.min(dur, t0.value + view + margin)
  rPps = pps.value
  const width = Math.max(1, Math.round((rT1 - rT0) * pps.value))
  const height = specH()
  cv.width = width
  cv.height = height
  positionSpec()
  drawWaveform(cv.getContext('2d'), mono, monoRate, { t0: rT0, t1: rT1, width, height })
  busy.value = false
}
// the audio canvas is wider than the viewport: slide it via CSS so panning is
// free (no re-render) until the view leaves the rendered window.
function positionSpec() {
  const cv = specCv.value
  if (!cv) return
  cv.style.top = BANDS + 'px'
  if (rPps !== pps.value) { // zoom changed: stretch the stale image while re-rendering
    const scale = pps.value / (rPps || pps.value)
    cv.style.width = cv.width * scale + 'px'
  } else cv.style.width = cv.width + 'px'
  cv.style.left = xOf(rT0) + 'px'
}
function viewChanged() {
  positionSpec()
  drawGrid()
  const view = cssW() / pps.value
  if (rPps !== pps.value || t0.value < rT0 - 0.02 || t0.value + view > rT1 + 0.02) requestRender()
}

// --- grid / labels / playhead layer ------------------------------------------
function parseSig(s) {
  const p = String(s || '4/4').split('/').map(Number)
  return [p[0] > 0 ? p[0] : 4, p[1] > 0 ? p[1] : 4]
}
function cssVar(name, fb) {
  const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim()
  return v || fb
}
function drawGrid() {
  const cv = gridCv.value
  if (!cv || !wrap.value || !pps.value) return
  const dpr = window.devicePixelRatio || 1
  const w = cssW()
  const h = wrap.value.clientHeight
  if (cv.width !== Math.round(w * dpr) || cv.height !== Math.round(h * dpr)) {
    cv.width = Math.round(w * dpr)
    cv.height = Math.round(h * dpr)
  }
  const ctx = cv.getContext('2d')
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  ctx.clearRect(0, 0, w, h)
  const accent = cssVar('--accent', '#e0a020')
  const muted = cssVar('--muted', '#8b909a')
  const fg = cssVar('--fg', '#e7e7e7')
  // label strip background (so text reads over any theme)
  ctx.fillStyle = 'rgba(0,0,0,0.25)'
  ctx.fillRect(0, 0, w, BANDS)
  const fb = props.flatBars
  const tEnd = t0.value + w / pps.value
  ctx.textBaseline = 'middle'
  for (let i = 0; i < fb.length; i++) {
    const bt = idxToTime(i)
    const btNext = idxToTime(i + 1)
    if (btNext < t0.value || bt > tEnd) continue
    const x = xOf(bt)
    const bw = (btNext - bt) * pps.value
    const marked = draftMarkers.value[fb[i].absBar] != null
    // bar line: stronger when it starts a section or holds a marker
    ctx.strokeStyle = marked ? accent : fb[i].section ? fg : muted
    ctx.globalAlpha = marked ? 0.95 : fb[i].section ? 0.7 : 0.4
    ctx.lineWidth = marked || fb[i].section ? 1.5 : 1
    ctx.beginPath(); ctx.moveTo(x, fb[i].section || marked ? 0 : BANDS); ctx.lineTo(x, h); ctx.stroke()
    if (marked) { // drag handle
      ctx.fillStyle = accent
      ctx.beginPath(); ctx.moveTo(x - 5, BANDS); ctx.lineTo(x + 5, BANDS); ctx.lineTo(x, BANDS + 7); ctx.closePath(); ctx.fill()
    }
    ctx.globalAlpha = 1
    // beat ticks (skip when bars get narrow)
    if (bw > 26) {
      const [num] = parseSig(fb[i].sig)
      ctx.strokeStyle = muted
      ctx.globalAlpha = 0.25
      ctx.lineWidth = 1
      for (let b = 1; b < num; b++) {
        const bx = x + (bw * b) / num
        ctx.beginPath(); ctx.moveTo(bx, BANDS); ctx.lineTo(bx, h); ctx.stroke()
      }
      ctx.globalAlpha = 1
    }
    // top band: section name; second band: chords + bar number
    ctx.font = '600 11px system-ui, sans-serif'
    if (fb[i].section) { ctx.fillStyle = accent; ctx.fillText(fb[i].section, x + 4, 9) }
    if (bw > 34) {
      ctx.font = '10px system-ui, sans-serif'
      ctx.fillStyle = muted
      ctx.fillText(String(fb[i].absBar), x + 3, BANDS - 8)
      const ch = fb[i].chords || []
      ctx.fillStyle = fg
      const seen = new Set()
      for (let c = 0; c < ch.length; c++) {
        const nm = ch[c] && ch[c].name
        if (!nm) continue
        const cx = x + (bw * c) / ch.length + (c ? 2 : 14)
        if (seen.has(Math.round(cx / 8))) continue // avoid label pileup
        seen.add(Math.round(cx / 8))
        ctx.fillText(nm, cx, 24)
      }
    }
  }
  // per-segment tempo readout at every anchor line (marker or implicit start):
  // the bpm that applies from this line to the next anchor
  ctx.font = '600 10px system-ui, sans-serif'
  for (const s of segmentBpms()) {
    const x = xOf(idxToTime(s.idx))
    if (x < -40 || x > w + 40) continue
    ctx.fillStyle = accent
    ctx.globalAlpha = 0.9
    ctx.fillText(s.bpm.toFixed(1), x + 4, BANDS + 15)
    ctx.globalAlpha = 1
  }
  // END line: the song's end anchor, draggable like a bar line
  {
    const xe = xOf(idxToTime(fb.length))
    if (xe >= -20 && xe <= w + 20) {
      const marked = draftMarkers.value[endBar.value] != null
      ctx.strokeStyle = marked ? accent : fg
      ctx.globalAlpha = marked ? 0.95 : 0.6
      ctx.lineWidth = 2
      ctx.beginPath(); ctx.moveTo(xe, 0); ctx.lineTo(xe, h); ctx.stroke()
      ctx.globalAlpha = 1
      ctx.fillStyle = marked ? accent : fg
      ctx.font = '600 10px system-ui, sans-serif'
      ctx.fillText('END', xe + 4, 9)
      if (marked) {
        ctx.beginPath(); ctx.moveTo(xe - 5, BANDS); ctx.lineTo(xe + 5, BANDS); ctx.lineTo(xe, BANDS + 7); ctx.closePath(); ctx.fill()
      }
    }
  }
  // start marker: where playback begins (decoupled from the grid). Ghost
  // (faint, dashed) at the implicit bar-1 time until dragged; solid once an
  // explicit value is pinned. Its handle lives at the BOTTOM edge (bar-line
  // handles are at the top, by BANDS) so the two draggable affordances don't
  // overlap when the start marker sits exactly on bar 1.
  {
    const st = effectiveStart()
    const xs = xOf(st)
    if (xs >= -20 && xs <= w + 20) {
      const explicit = draftStart.value != null
      ctx.strokeStyle = '#40c070'
      ctx.globalAlpha = explicit ? 0.95 : 0.35
      ctx.lineWidth = 2
      ctx.setLineDash(explicit ? [] : [4, 3])
      ctx.beginPath(); ctx.moveTo(xs, 0); ctx.lineTo(xs, h); ctx.stroke()
      ctx.setLineDash([])
      ctx.globalAlpha = 1
      ctx.fillStyle = '#40c070'
      ctx.globalAlpha = explicit ? 1 : 0.5
      ctx.font = '600 10px system-ui, sans-serif'
      ctx.fillText('START', xs + 4, h - 20)
      // draggable flag: always drawn (dimmer while a ghost) so there's a
      // visible handle to grab even before the marker is explicitly pinned.
      ctx.beginPath(); ctx.moveTo(xs - 5, h); ctx.lineTo(xs + 5, h); ctx.lineTo(xs, h - 7); ctx.closePath(); ctx.fill()
      ctx.globalAlpha = 1
    }
  }
  // playhead
  const px = xOf(props.audioPos)
  if (px >= 0 && px <= w) {
    ctx.strokeStyle = '#e05555'
    ctx.lineWidth = 1.5
    ctx.beginPath(); ctx.moveTo(px, 0); ctx.lineTo(px, h); ctx.stroke()
  }
  // time ruler along the bottom (every ~80px, rounded to a nice step)
  const step = niceStep(80 / pps.value)
  ctx.fillStyle = muted
  ctx.font = '10px system-ui, sans-serif'
  for (let t = Math.ceil(t0.value / step) * step; t < tEnd; t += step) {
    const x = xOf(t)
    ctx.globalAlpha = 0.8
    ctx.fillText(props.fmtTime(t), x + 2, h - 8)
    ctx.globalAlpha = 1
  }
}
function niceStep(raw) {
  const steps = [0.1, 0.2, 0.5, 1, 2, 5, 10, 15, 30, 60, 120]
  for (const s of steps) if (s >= raw) return s
  return 300
}

// --- interaction ---------------------------------------------------------- //
// hit-test: nearest bar line within maxD px (6 = draggable line, wider for the
// click-to-pin / right-click-to-remove gestures)
function barLineAt(x, maxD = 6) {
  const fb = props.flatBars
  let best = null
  let bestD = maxD + 1
  for (let i = 0; i <= fb.length; i++) { // fb.length = the END line
    const d = Math.abs(xOf(idxToTime(i)) - x)
    if (d < bestD) { bestD = d; best = i }
  }
  return best
}
// hit-test the start marker's handle: bottom band only (bar-line handles are
// top-band), so the two never fight for the same click when they coincide.
function startMarkerAt(x, y, maxD = 8) {
  const h = wrap.value ? wrap.value.clientHeight : 0
  return y > h - 18 && Math.abs(xOf(effectiveStart()) - x) <= maxD
}
// pin the bar nearest to audio-time t AT t: this is how the tempo map gains
// per-bar resolution — click a transient, its bar's grid line snaps to it.
function pinNearestBar(x) {
  const i = barLineAt(x, 1e9) // nearest, unlimited distance
  if (i == null) return
  const bar = barOfIdx(i)
  draftMarkers.value = { ...draftMarkers.value, [bar]: +(tOf(x) + draftOffset.value).toFixed(3) }
  dirty.value = true
  drawGrid()
}
function removeMarkerAt(x) {
  const i = barLineAt(x, 12)
  if (i == null) return
  const bar = barOfIdx(i)
  if (draftMarkers.value[bar] == null) return
  const m = { ...draftMarkers.value }
  delete m[bar]
  draftMarkers.value = m
  dirty.value = true
  drawGrid()
}
const hoverCursor = ref('crosshair')
let drag = null // { mode: 'bar'|'pan'|'offset', ... }
function evtX(e) { return e.clientX - wrap.value.getBoundingClientRect().left }
function evtY(e) { return e.clientY - wrap.value.getBoundingClientRect().top }
function onDown(e) {
  if (!pps.value || e.button === 2) return // right button = contextmenu (remove)
  const x = evtX(e)
  const y = evtY(e)
  e.preventDefault()
  if (props.editable && startMarkerAt(x, y)) {
    drag = { mode: 'start', moved: false }
  } else if (e.shiftKey && props.editable) {
    drag = { mode: 'offset', x0: x, off0: draftOffset.value, moved: false }
  } else {
    const i = props.editable ? barLineAt(x) : null
    if (i != null) { // any bar line, the first one included: see below
      drag = { mode: 'bar', idx: i, moved: false }
    } else {
      drag = { mode: 'pan', x0: x, t00: t0.value, moved: false }
    }
  }
  window.addEventListener('mousemove', onMove)
  window.addEventListener('mouseup', onUp)
}
function onMove(e) {
  if (!drag) { // hover feedback only
    const onStart = props.editable && startMarkerAt(evtX(e), evtY(e))
    const i = barLineAt(evtX(e))
    hoverCursor.value = onStart || (props.editable && i != null) ? 'col-resize' : 'crosshair'
    return
  }
  const x = evtX(e)
  if (drag.mode === 'pan') {
    const nt = drag.t00 - (x - drag.x0) / pps.value
    if (Math.abs(x - drag.x0) > 3) drag.moved = true
    t0.value = Math.max(-2, Math.min(dur - cssW() / pps.value + 2, nt))
    viewChanged()
  } else if (drag.mode === 'bar') {
    drag.moved = true
    // marker value lives in the GRID domain (audio time + offset)
    const bar = barOfIdx(drag.idx)
    draftMarkers.value = { ...draftMarkers.value, [bar]: +(tOf(x) + draftOffset.value).toFixed(3) }
    dirty.value = true
    drawGrid()
  } else if (drag.mode === 'offset') {
    drag.moved = true
    // moving the grid right by Δ audio-seconds = offset decreases by Δ
    draftOffset.value = +(drag.off0 - (x - drag.x0) / pps.value).toFixed(3)
    dirty.value = true
    drawGrid()
  } else if (drag.mode === 'start') {
    drag.moved = true
    draftStart.value = Math.max(0, +tOf(x).toFixed(3))
    dirty.value = true
    drawGrid()
  }
}
function onUp(e) {
  const d = drag
  drag = null
  window.removeEventListener('mousemove', onMove)
  window.removeEventListener('mouseup', onUp)
  if (!d || d.moved || d.mode !== 'pan') return
  // plain click: on the label strip / time ruler -> seek; on the audio body ->
  // pin the nearest bar at the clicked time (per-bar tempo-map resolution).
  const y = evtY(e)
  const h = wrap.value ? wrap.value.clientHeight : 0
  if (props.editable && y > BANDS && y < h - 16) pinNearestBar(evtX(e))
  else emit('seek', Math.max(0, Math.min(dur, tOf(evtX(e)))))
}
// right-click: remove the marker of the nearest bar line (if it has one)
function onCtxMenu(e) {
  e.preventDefault()
  if (!props.editable) return
  if (startMarkerAt(evtX(e), evtY(e))) { draftStart.value = null; dirty.value = true; drawGrid(); return }
  removeMarkerAt(evtX(e))
}
function onWheel(e) {
  if (!pps.value) return
  e.preventDefault()
  // horizontal scroll (trackpad / shift+wheel) PANS the view; vertical zooms.
  if (Math.abs(e.deltaX) > Math.abs(e.deltaY)) {
    t0.value = Math.max(-2, Math.min(dur - cssW() / pps.value + 2, t0.value + e.deltaX / pps.value))
    viewChanged()
    return
  }
  const x = evtX(e)
  const tAt = tOf(x)
  const factor = e.deltaY < 0 ? 1.25 : 0.8
  const minPps = cssW() / Math.max(1, dur)
  pps.value = Math.max(minPps, Math.min(400, pps.value * factor))
  t0.value = Math.max(-2, tAt - x / pps.value)
  viewChanged()
}
function fitView() {
  if (!dur || !cssW()) return
  t0.value = 0
  pps.value = cssW() / dur
  viewChanged()
}

// keep the playhead visible while playing; redraw the overlay on any change
let rafId = null
function tick() {
  if (props.playing) {
    const x = xOf(props.audioPos)
    const w = cssW()
    if (x > w * 0.85) { t0.value = props.audioPos - w * 0.15 / pps.value; viewChanged() }
    else if (x < 0) { t0.value = Math.max(-2, props.audioPos - w * 0.1 / pps.value); viewChanged() }
    else drawGrid()
  }
  rafId = requestAnimationFrame(tick)
}
watch([draftMarkers, draftOffset, draftStart, () => props.audioPos, () => props.flatBars], () => drawGrid())

let ro = null
onMounted(async () => {
  await nextTick()
  ro = new ResizeObserver(() => { drawGrid(); requestRender() })
  if (wrap.value) ro.observe(wrap.value)
  loadTrack()
  rafId = requestAnimationFrame(tick)
})
onUnmounted(() => {
  if (rafId) cancelAnimationFrame(rafId)
  if (ro) ro.disconnect()
  clearTimeout(renderTimer)
  window.removeEventListener('mousemove', onMove)
  window.removeEventListener('mouseup', onUp)
})
</script>

<template>
  <div class="syncedit">
    <div class="se-bar">
      <!-- track picker: one colored tag per stem (same colors as the mixer pills) -->
      <span class="se-tracks" v-if="tracks.length > 1">
        <button v-for="t in tracks" :key="t.id" class="se-ttag"
          :class="{ on: trackSel && trackSel.id === t.id }"
          :style="{ '--c': colorFor(t.name) }"
          @click="selTid = t.id">{{ t.name }}</button>
      </span>
      <span class="se-info">
        <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
          <circle cx="12" cy="12" r="9" /><line x1="12" y1="11" x2="12" y2="16.5" /><circle cx="12" cy="7.8" r="0.6" fill="currentColor" />
        </svg>
        <span class="se-tip">
          <b>Grid editing</b>
          <span><i>click</i> pin the nearest bar at the clicked time</span>
          <span><i>right-click</i> remove that bar's marker</span>
          <span><i>drag a bar line</i> fine-adjust it (the first one included: it pins the song's start alone)</span>
          <span><i>drag the END line</i> pin where the song really ends</span>
          <span><i>drag the START flag (bottom)</i> pin where playback begins</span>
          <span><i>right-click the START flag</i> clear it (back to bar 1)</span>
          <span><i>shift-drag</i> slide the whole grid (offset)</span>
          <span><i>wheel</i> zoom</span>
          <span><i>drag</i> pan</span>
          <span><i>click labels / ruler</i> seek playback</span>
          <span><i>Save</i> applies the draft</span>
          <span><i>Cancel</i> reverts</span>
        </span>
      </span>
      <span class="se-spacer"></span>
      <!-- effective tempo of the mapped grid (start -> END anchor), draft-live -->
      <span v-if="mapBpm > 0" class="se-bpm" title="Average tempo recomputed from the tempo map (start to END)">
        map ≈ <b>{{ mapBpm.toFixed(1) }}</b> bpm</span>
      <span v-if="busy" class="muted small">rendering…</span>
      <button class="se-btn" @click="fitView" title="Fit the whole track">fit</button>
      <template v-if="editable">
        <button class="se-btn" :disabled="!dirty" @click="cancel" title="Discard the draft grid">Cancel</button>
        <button class="se-btn se-save" :class="{ dirty }" :disabled="!dirty" @click="save"
          title="Apply the edited grid to the song (bars, metronome, MIDI warp, overrides)">Save</button>
      </template>
    </div>
    <div ref="wrap" class="se-wrap" :style="{ cursor: hoverCursor }"
      @mousedown="onDown" @mousemove="onMove" @contextmenu="onCtxMenu" @wheel="onWheel">
      <canvas ref="specCv" class="se-spec" aria-hidden="true"></canvas>
      <canvas ref="gridCv" class="se-grid" aria-label="Sync grid: bar lines over the audio"></canvas>
    </div>
    <div v-if="dirty" class="muted small">Draft grid, not applied to playback until <b>Save</b>.</div>
  </div>
</template>

<style scoped>
.syncedit { display: flex; flex-direction: column; gap: 4px; width: 100%; }
.se-bar { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.se-spacer { flex: 1; }
/* stem tags (colors match the mixer pills) */
.se-tracks { display: inline-flex; gap: 6px; flex-wrap: wrap; }
.se-ttag {
  padding: 2px 10px; font-size: 12px; cursor: pointer; border-radius: 12px;
  color: var(--muted); background: var(--card); border: 1px solid var(--border);
}
.se-ttag.on { color: var(--on-fill); background: var(--c); border-color: var(--c); }
.se-ttag:hover:not(.on) { border-color: var(--c); color: var(--fg); }
.se-btn { background: var(--card); color: var(--fg); border: 1px solid var(--border); border-radius: 4px; padding: 2px 8px; cursor: pointer; }
.se-btn:hover:not(:disabled) { border-color: var(--accent); }
.se-btn:disabled { opacity: 0.45; cursor: not-allowed; }
.se-btn.on { border-color: var(--accent); color: var(--accent); }
.se-bpm { font-size: 12px; color: var(--muted); }
.se-bpm b { color: var(--accent); font-variant-numeric: tabular-nums; }
.se-save.dirty { border-color: var(--accent); color: var(--accent); font-weight: 600; }
/* gesture legend: an ⓘ icon whose hover opens a styled tooltip card */
.se-info { position: relative; display: inline-flex; color: var(--muted); cursor: help; }
.se-info svg { width: 15px; height: 15px; }
.se-info:hover { color: var(--accent); }
.se-tip {
  display: none; position: absolute; top: calc(100% + 6px); left: -8px; z-index: 30;
  width: max-content; max-width: 320px; padding: 8px 12px;
  background: var(--card); color: var(--fg); border: 1px solid var(--border);
  border-radius: 8px; box-shadow: 0 4px 18px var(--shade-2);
  font-size: 12px; line-height: 1.5;
}
.se-info:hover .se-tip { display: flex; flex-direction: column; gap: 1px; }
.se-tip b { color: var(--accent); margin-bottom: 2px; }
.se-tip i { font-style: normal; color: var(--accent); }
.se-wrap {
  position: relative; width: 100%; height: 220px; overflow: hidden;
  background: var(--well); border: 1px solid var(--border); border-radius: 6px;
  user-select: none; touch-action: none;
}
.se-spec { position: absolute; top: 0; left: 0; height: calc(100% - 34px); image-rendering: auto; }
.se-grid { position: absolute; inset: 0; width: 100%; height: 100%; }
</style>
