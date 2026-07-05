<script setup>
// SyncEditor — Audacity-style spectrogram of a backing stem with the song's
// whole known structure overlaid: bar lines, beats, section names and chords,
// all placed by the sync map (offset / tempo / markers). Dragging a bar line
// writes that bar's marker (building the tempo map visually); shift-dragging
// slides the whole grid (the offset). The map is global to the song, so the
// MIDI playback and the MP3 channel overrides follow the same grid.
import { ref, watch, computed, onMounted, onUnmounted, nextTick } from 'vue'
import { monoData, renderSpectrogram } from '../spectro.js'

const props = defineProps({
  tracks: { type: Array, required: true },        // backing stems [{id, name}]
  getBuffer: { type: Function, required: true },  // tid -> AudioBuffer | null
  ensureBuffers: { type: Function, required: true },
  flatBars: { type: Array, required: true },      // [{absBar, section, chords, sig}]
  markers: { type: Object, required: true },      // absBar -> grid time (audio + offset)
  offset: { type: Number, required: true },
  indexToTime: { type: Function, required: true }, // fractional bar idx -> audio s
  timeToIndex: { type: Function, required: true },
  audioPos: { type: Number, default: 0 },          // playhead on the audio timeline
  playing: { type: Boolean, default: false },
  editable: { type: Boolean, default: true },
  fmtTime: { type: Function, required: true },
})
const emit = defineEmits(['seek', 'set-marker', 'clear-marker', 'set-offset'])

const wrap = ref(null)      // sizing container
const specCv = ref(null)    // spectrogram layer
const gridCv = ref(null)    // grid/labels/playhead layer

const selTid = ref(null)    // which stem is displayed
const trackSel = computed(() => props.tracks.find((t) => t && t.id === selTid.value) || props.tracks[0] || null)
watch(() => props.tracks.map((t) => t.id).join(','), () => {
  if (!props.tracks.some((t) => t.id === selTid.value)) selTid.value = props.tracks[0] ? props.tracks[0].id : null
}, { immediate: true })

// view window: t0 = left edge (audio seconds), pps = pixels per second
const t0 = ref(0)
const pps = ref(0)          // 0 until sized (then fit whole track)
const busy = ref(false)
let dur = 0                 // displayed buffer duration
let mono = null             // cached mixdown of the displayed buffer
let monoRate = 44100
let monoTid = null

const BANDS = 34            // label strip height (sections + chords) above the spectro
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
    busy.value = false
  }
}
watch(trackSel, () => { monoTid = null; loadTrack() })

// --- spectrogram layer: rendered for [rT0, rT1] into the canvas, re-rendered
// (debounced) when the view leaves that window or the zoom changes. -----------
let rT0 = 0, rT1 = 0, rPps = 0
let renderTimer = null
function requestRender(delay = 120) {
  clearTimeout(renderTimer)
  renderTimer = setTimeout(doRender, delay)
}
let renderGen = 0
async function doRender() {
  const cv = specCv.value
  if (!cv || !mono || !pps.value || !cssW()) return
  const gen = ++renderGen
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
  // render in slices so a wide window never freezes the UI; a newer render
  // (gen bump) cancels the stale one mid-way.
  const ctx = cv.getContext('2d')
  const slice = 320
  busy.value = true
  for (let x = 0; x < width; x += slice) {
    const sw = Math.min(slice, width - x)
    const s0 = rT0 + (x / width) * (rT1 - rT0)
    const s1 = rT0 + ((x + sw) / width) * (rT1 - rT0)
    const img = renderSpectrogram(mono, monoRate, { t0: s0, t1: s1, width: sw, height })
    if (gen !== renderGen) return
    ctx.putImageData(img, x, 0)
    await new Promise((r) => setTimeout(r, 0))
    if (gen !== renderGen) return
  }
  busy.value = false
}
// the spectro canvas is wider than the viewport: slide it via CSS so panning is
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
    const bt = props.indexToTime(i)
    const btNext = props.indexToTime(i + 1)
    if (btNext < t0.value || bt > tEnd) continue
    const x = xOf(bt)
    const bw = (btNext - bt) * pps.value
    const marked = props.markers[fb[i].absBar] != null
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
// hit-test: nearest bar line within 6px -> that bar is draggable
function barLineAt(x) {
  const fb = props.flatBars
  let best = null
  let bestD = 7
  for (let i = 0; i < fb.length; i++) {
    const d = Math.abs(xOf(props.indexToTime(i)) - x)
    if (d < bestD) { bestD = d; best = i }
  }
  return best
}
const hoverCursor = ref('crosshair')
let drag = null // { mode: 'bar'|'pan'|'offset', ... }
function evtX(e) { return e.clientX - wrap.value.getBoundingClientRect().left }
function onDown(e) {
  if (!pps.value) return
  const x = evtX(e)
  e.preventDefault()
  if (e.shiftKey && props.editable) {
    drag = { mode: 'offset', x0: x, off0: props.offset, moved: false }
  } else {
    const i = props.editable ? barLineAt(x) : null
    if (i != null && i > 0) { // bar 0 is pinned by the offset, not a marker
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
    const i = barLineAt(evtX(e))
    hoverCursor.value = props.editable && i != null && i > 0 ? 'col-resize' : 'crosshair'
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
    const tAudio = tOf(x)
    emit('set-marker', props.flatBars[drag.idx].absBar, tAudio + props.offset)
  } else if (drag.mode === 'offset') {
    drag.moved = true
    // moving the grid right by Δ audio-seconds = offset decreases by Δ
    emit('set-offset', drag.off0 - (x - drag.x0) / pps.value)
  }
}
function onUp(e) {
  const d = drag
  drag = null
  window.removeEventListener('mousemove', onMove)
  window.removeEventListener('mouseup', onUp)
  if (d && !d.moved && d.mode === 'pan') emit('seek', Math.max(0, Math.min(dur, tOf(evtX(e)))))
}
function onDblClick(e) {
  if (!props.editable) return
  const i = barLineAt(evtX(e))
  if (i != null && props.markers[props.flatBars[i].absBar] != null) {
    emit('clear-marker', props.flatBars[i].absBar)
  }
}
function onWheel(e) {
  if (!pps.value) return
  e.preventDefault()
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
watch([() => props.markers && JSON.stringify(props.markers), () => props.offset, () => props.audioPos, () => props.flatBars], () => drawGrid())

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
      <select v-if="tracks.length > 1" class="se-track" :value="trackSel && trackSel.id" @change="selTid = Number($event.target.value)">
        <option v-for="t in tracks" :key="t.id" :value="t.id">{{ t.name }}</option>
      </select>
      <span class="muted small">drag bar line = marker · shift-drag = offset · dbl-click = clear · wheel = zoom · click = seek</span>
      <span class="se-spacer"></span>
      <button class="se-fit" @click="fitView" title="Fit the whole track">fit</button>
      <span v-if="busy" class="muted small">rendering…</span>
    </div>
    <div ref="wrap" class="se-wrap" :style="{ cursor: hoverCursor }"
      @mousedown="onDown" @mousemove="onMove" @dblclick="onDblClick" @wheel="onWheel">
      <canvas ref="specCv" class="se-spec"></canvas>
      <canvas ref="gridCv" class="se-grid"></canvas>
    </div>
  </div>
</template>

<style scoped>
.syncedit { display: flex; flex-direction: column; gap: 4px; width: 100%; }
.se-bar { display: flex; align-items: center; gap: 10px; }
.se-spacer { flex: 1; }
.se-track { background: var(--card); color: var(--fg); border: 1px solid var(--border); border-radius: 4px; padding: 2px 6px; }
.se-fit { background: var(--card); color: var(--fg); border: 1px solid var(--border); border-radius: 4px; padding: 2px 8px; cursor: pointer; }
.se-fit:hover { border-color: var(--accent); }
.se-wrap {
  position: relative; width: 100%; height: 220px; overflow: hidden;
  background: #06060a; border: 1px solid var(--border); border-radius: 6px;
  user-select: none; touch-action: none;
}
.se-spec { position: absolute; top: 0; left: 0; height: calc(100% - 34px); image-rendering: auto; }
.se-grid { position: absolute; inset: 0; width: 100%; height: 100%; }
</style>
