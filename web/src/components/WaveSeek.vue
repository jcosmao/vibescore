<script setup>
// WaveSeek — SoundCloud-style seek bar: the song's waveform as vertical bars
// (peak buckets computed in usePlayback), played part in accent, with a small
// mirrored reflection under the baseline. Click / drag anywhere to seek.
import { ref, watch, onMounted, onUnmounted } from 'vue'

const props = defineProps({
  peaks: { type: Array, required: true }, // 0..1 peak per bucket, song-timeline order
  cur: { type: Number, default: 0 },
  dur: { type: Number, default: 0 },
  disabled: { type: Boolean, default: false },
})
const emit = defineEmits(['seek'])

const wrap = ref(null)
const cv = ref(null)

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
  const progX = props.dur > 0 ? (props.cur / props.dur) * w : 0
  const pk = props.peaks
  for (let i = 0; i < n; i++) {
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
}
watch(() => [props.cur, props.dur, props.peaks, props.disabled], draw, { deep: false })

function seekAt(e) {
  if (props.disabled || !(props.dur > 0) || !wrap.value) return
  const r = wrap.value.getBoundingClientRect()
  const f = Math.max(0, Math.min(1, (e.clientX - r.left) / r.width))
  emit('seek', f * props.dur)
}
let dragging = false
function onDown(e) {
  if (props.disabled) return
  dragging = true
  try { wrap.value.setPointerCapture(e.pointerId) } catch { /* ignore */ }
  seekAt(e)
}
function onMove(e) { if (dragging) seekAt(e) }
function onUp(e) {
  dragging = false
  try { wrap.value.releasePointerCapture(e.pointerId) } catch { /* ignore */ }
}

let ro = null
onMounted(() => {
  ro = new ResizeObserver(draw)
  if (wrap.value) ro.observe(wrap.value)
  draw()
})
onUnmounted(() => { if (ro) ro.disconnect() })
</script>

<template>
  <div ref="wrap" class="waveseek" :class="{ disabled }" title="Seek"
    @pointerdown="onDown" @pointermove="onMove" @pointerup="onUp" @pointercancel="onUp">
    <canvas ref="cv"></canvas>
  </div>
</template>

<style scoped>
.waveseek { height: 34px; cursor: pointer; touch-action: none; user-select: none; }
.waveseek.disabled { cursor: default; }
.waveseek canvas { display: block; width: 100%; height: 100%; }
</style>
