<script setup>
// WaveSeek — SoundCloud-style seek bar: the song's waveform as vertical bars
// (peak buckets computed in usePlayback), played part in accent, with a small
// mirrored reflection under the baseline. Click / drag anywhere to seek.
// A colored label strip above jumps to the song's sections in one click, and
// shift-dragging on the wave selects a time range (emitted for looping); the
// active loop is drawn as a translucent overlay.
import { ref, watch, nextTick, onMounted, onUnmounted } from 'vue'

const props = defineProps({
  peaks: { type: Array, default: () => [] }, // 0..1 peak per bucket; [] = no audio (flat progress bar)
  // Live position getter, read from our OWN rAF. Deliberately not a reactive
  // `cur` prop: the parent would have to read the clock to pass it, and the
  // parent is the whole song sheet — that made it re-render every frame. Same
  // reasoning as TabView's posFn.
  curFn: { type: Function, default: null },
  dur: { type: Number, default: 0 },
  disabled: { type: Boolean, default: false },
  marks: { type: Array, default: () => [] }, // [{ t, name, color, bar }] section starts
  loop: { type: Object, default: null },     // { a, b } seconds, or null
})
const emit = defineEmits(['seek', 'range', 'jump'])

const wrap = ref(null)
const cv = ref(null)
const dragRange = ref(null) // live shift-drag selection { a, b }
let curSec = 0 // last drawn playhead position, fed by the rAF below (not reactive)

function cssVar(name, fb) {
  const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim()
  return v || fb
}
function draw() {
  const c = cv.value
  if (!c || !wrap.value) return
  const dpr = window.devicePixelRatio || 1
  const w = wrap.value.clientWidth
  const h = wrap.value.clientHeight
  if (!w || !h) return
  if (c.width !== Math.round(w * dpr) || c.height !== Math.round(h * dpr)) {
    c.width = Math.round(w * dpr)
    c.height = Math.round(h * dpr)
  }
  const ctx = c.getContext('2d')
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  ctx.clearRect(0, 0, w, h)
  const accent = cssVar('--accent', '#e0a020')
  const rest = cssVar('--muted', '#8b909a')
  const barW = 2
  const step = 3 // bar + gap
  const n = Math.max(1, Math.floor(w / step))
  const base = Math.round(h * 0.72) // baseline: body above, reflection below
  const bodyH = base - 1
  const progX = props.dur > 0 ? (curSec / props.dur) * w : 0
  const pk = props.peaks
  if (!pk.length) {
    // no decoded audio (pure-MIDI song): flat rounded progress track, same
    // interactions (seek / sections / range loop) as the waveform.
    const y = base - 3
    ctx.fillStyle = rest
    ctx.globalAlpha = 0.35
    ctx.fillRect(0, y, w, 6)
    ctx.fillStyle = accent
    ctx.globalAlpha = props.disabled ? 0.35 : 1
    ctx.fillRect(0, y, Math.max(0, progX), 6)
    ctx.globalAlpha = 1
  }
  for (let i = 0; pk.length && i < n; i++) {
    // max over the source buckets this bar covers (resample without aliasing)
    const a = Math.floor((i / n) * pk.length)
    const b = Math.max(a + 1, Math.floor(((i + 1) / n) * pk.length))
    let p = 0
    for (let k = a; k < b && k < pk.length; k++) if (pk[k] > p) p = pk[k]
    const x = i * step
    const bh = Math.max(2, Math.round(p * bodyH))
    const played = x + barW / 2 <= progX
    ctx.fillStyle = props.disabled ? rest : played ? accent : rest
    ctx.globalAlpha = props.disabled ? 0.35 : played ? 1 : 0.55
    ctx.fillRect(x, base - bh, barW, bh)
    // reflection
    ctx.globalAlpha = props.disabled ? 0.15 : played ? 0.4 : 0.22
    ctx.fillRect(x, base + 1, barW, Math.max(1, Math.round(bh * 0.32)))
  }
  ctx.globalAlpha = 1
  // section boundaries as faint ticks on the wave itself
  for (const m of props.marks) {
    if (!(props.dur > 0)) break
    const x = (m.t / props.dur) * w
    ctx.fillStyle = m.color || rest
    ctx.globalAlpha = 0.55
    ctx.fillRect(x, 0, 1.5, h)
  }
  ctx.globalAlpha = 1
  // loop region (or the live shift-drag selection) overlay
  const rng = dragRange.value || props.loop
  if (rng && props.dur > 0) {
    const xa = (Math.min(rng.a, rng.b) / props.dur) * w
    const xb = (Math.max(rng.a, rng.b) / props.dur) * w
    ctx.fillStyle = accent
    ctx.globalAlpha = 0.14
    ctx.fillRect(xa, 0, xb - xa, h)
    ctx.globalAlpha = 0.85
    ctx.fillRect(xa, 0, 1.5, h)
    ctx.fillRect(xb - 1.5, 0, 1.5, h)
    ctx.globalAlpha = 1
  }
}
watch(() => [props.dur, props.peaks, props.disabled, props.loop, props.marks], draw, { deep: false })

// Playhead animation, driven here rather than by a reactive prop (see curFn).
// Redraws only when the position actually moved by a pixel's worth, so a paused
// or barely-advancing transport costs nothing.
let raf = null
let lastDrawn = -1
function tick() {
  raf = requestAnimationFrame(tick)
  if (!props.curFn) return
  const t = props.curFn() || 0
  const px = props.dur > 0 ? (t / props.dur) * (wrap.value ? wrap.value.clientWidth : 0) : 0
  if (Math.abs(px - lastDrawn) < 1) return
  lastDrawn = px
  curSec = t
  draw()
}
function startTick() { if (!raf) raf = requestAnimationFrame(tick) }
function stopTick() { if (raf) { cancelAnimationFrame(raf); raf = null } }
// Runs for as long as the bar is mounted, not just while playing: a seek made
// while stopped has to move the playhead too, and there is no reactive prop left
// to notice it. The idle cost is the early return above — the position has not
// moved, so nothing is drawn.

function tAt(e) {
  const r = wrap.value.getBoundingClientRect()
  const f = Math.max(0, Math.min(1, (e.clientX - r.left) / r.width))
  return f * props.dur
}
function seekAt(e) {
  if (props.disabled || !(props.dur > 0) || !wrap.value) return
  emit('seek', tAt(e))
}
let mode = null // 'seek' | 'range'
let rangeStart = 0
function onDown(e) {
  if (props.disabled || !(props.dur > 0)) return
  try { wrap.value.setPointerCapture(e.pointerId) } catch { /* ignore */ }
  if (e.shiftKey) { // shift-drag: select a range to loop
    mode = 'range'
    rangeStart = tAt(e)
    dragRange.value = { a: rangeStart, b: rangeStart }
    draw()
    return
  }
  mode = 'seek'
  seekAt(e)
}
function onMove(e) {
  if (mode === 'seek') seekAt(e)
  else if (mode === 'range') { dragRange.value = { a: rangeStart, b: tAt(e) }; draw() }
}
function onUp(e) {
  if (mode === 'range' && dragRange.value) {
    const a = Math.min(dragRange.value.a, dragRange.value.b)
    const b = Math.max(dragRange.value.a, dragRange.value.b)
    if (b - a > 0.3) emit('range', a, b)
    dragRange.value = null
    draw()
  }
  mode = null
  try { wrap.value.releasePointerCapture(e.pointerId) } catch { /* ignore */ }
}

// --- section label lanes: stagger overlapping labels onto up to 3 rows ------
const secsEl = ref(null)
const laneCount = ref(1)
const LANE_H = 17
function layoutSecs() {
  const el = secsEl.value
  if (!el || !el.clientWidth) return
  const rights = [] // rightmost pixel used per lane
  let maxLane = 0
  for (const k of el.children) {
    const left = (parseFloat(k.style.left) / 100) * el.clientWidth
    let lane = 0
    while (lane < 2 && rights[lane] != null && left < rights[lane] + 4) lane++
    rights[lane] = Math.max(rights[lane] != null ? rights[lane] : -1, left + k.offsetWidth)
    k.style.top = (lane * LANE_H) + 'px'
    if (lane > maxLane) maxLane = lane
  }
  laneCount.value = maxLane + 1
}
watch(() => [props.marks, props.dur], () => nextTick(layoutSecs))

let ro = null
onMounted(() => {
  ro = new ResizeObserver(() => { draw(); layoutSecs() })
  if (wrap.value) ro.observe(wrap.value)
  draw()
  startTick()
  nextTick(layoutSecs)
})
onUnmounted(() => { if (ro) ro.disconnect(); stopTick() })
</script>

<template>
  <div class="waveseek" :class="{ disabled }">
    <!-- section labels: one click jumps to the section; overlapping labels
         are staggered onto extra lanes (layoutSecs) -->
    <div class="ws-secs" v-if="marks.length && dur > 0" ref="secsEl"
      :style="{ height: (laneCount * 17) + 'px' }">
      <button v-for="(m, i) in marks" :key="i" class="ws-sec"
        :style="{ left: (m.t / dur * 100) + '%', '--c': m.color }"
        :title="(m.name || 'section') + ' — bar ' + m.bar + ' (shift-drag the wave to loop a range)'"
        @click.stop="emit('jump', m)">{{ m.name || '·' }}</button>
    </div>
    <div ref="wrap" class="ws-wave" title="Seek · shift-drag = loop range"
      @pointerdown="onDown" @pointermove="onMove" @pointerup="onUp" @pointercancel="onUp">
      <canvas ref="cv"></canvas>
    </div>
  </div>
</template>

<style scoped>
.waveseek { display: flex; flex-direction: column; user-select: none; }
.waveseek.disabled .ws-wave { cursor: default; }
.ws-secs { position: relative; height: 17px; margin-bottom: 2px; }
.ws-sec {
  position: absolute; top: 0; transform: none; max-width: 130px;
  padding: 1px 7px 2px; font-size: 10px; line-height: 1.2; white-space: nowrap;
  overflow: hidden; text-overflow: ellipsis; cursor: pointer;
  color: var(--c); background: color-mix(in srgb, var(--c) 16%, transparent);
  border: 1px solid color-mix(in srgb, var(--c) 45%, transparent);
  border-radius: 8px 8px 8px 0;
}
.ws-sec:hover { background: color-mix(in srgb, var(--c) 30%, transparent); }
.ws-wave { height: 40px; cursor: pointer; touch-action: none; }
.ws-wave canvas { display: block; width: 100%; height: 100%; }

/* phone: plain seek bar — the absolutely-positioned section labels both clutter
   the bar and can stick out past the right edge (widening the page layout,
   which makes mobile Chrome zoom the whole app out) */
@media (max-width: 640px) {
  .ws-secs { display: none; }
}
</style>
