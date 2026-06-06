<script setup>
import { computed } from 'vue'

// Port of chordSVG() from viewer.html. frets runs low->high string;
// null/undefined = muted, 0 = open, n = fret n.
const props = defineProps({
  name: String,
  frets: { type: Array, default: null },
  baseFret: { type: Number, default: 0 },
  color: { type: String, default: null },
})

const W = 16, H = 18, padX = 18, padY = 16, nf = 5

const geom = computed(() => {
  const frets = props.frets
  if (!frets) return null
  const n = frets.length
  const fretted = frets.filter((f) => f && f > 0)
  const hasOpen = frets.some((f) => f === 0)
  const maxF = Math.max(0, ...fretted)
  const minF = fretted.length ? Math.min(...fretted) : 1
  let start = 1
  if (props.baseFret > 1) start = props.baseFret        // explicit (override)
  else if (maxF > nf) start = minF                      // chord up the neck
  else if (!hasOpen && minF > 1) start = minF           // movable shape, no open strings
  const width = padX * 2 + (n - 1) * W
  const height = padY + nf * H + 6

  const hLines = []
  for (let f = 0; f <= nf; f++) hLines.push(padY + f * H)
  const vLines = []
  for (let i = 0; i < n; i++) vLines.push(padX + i * W)

  const markers = []
  for (let i = 0; i < n; i++) {
    const f = frets[i]
    const x = padX + i * W
    if (f === null || f === undefined || f < 0) {
      markers.push({ kind: 'mute', x })
    } else if (f === 0) {
      markers.push({ kind: 'open', x })
    } else {
      const rel = f - start + 1
      markers.push({ kind: 'dot', x, y: padY + (rel - 0.5) * H })
    }
  }
  return { n, width, height, start, hLines, vLines, markers, gridRight: padX + (n - 1) * W }
})
</script>

<template>
  <div class="chord" :style="color ? { borderColor: color } : null">
    <div class="nm" :style="color ? { color } : null">{{ name }}</div>
    <div v-if="!geom" class="muted">—</div>
    <svg v-else :width="geom.width" :height="geom.height">
      <rect v-if="geom.start === 1" :x="padX" :y="padY" :width="geom.gridRight - padX" height="3" fill="currentColor" />
      <text v-else :x="padX - 4" :y="padY + H * 0.72" fill="currentColor" font-size="9" text-anchor="end">{{ geom.start }}fr</text>
      <line v-for="(y, i) in geom.hLines" :key="'h' + i" :x1="padX" :y1="y" :x2="geom.gridRight" :y2="y" stroke="#555" />
      <line v-for="(x, i) in geom.vLines" :key="'v' + i" :x1="x" :y1="padY" :x2="x" :y2="padY + nf * H" stroke="#555" />
      <template v-for="(m, i) in geom.markers" :key="'m' + i">
        <text v-if="m.kind === 'mute'" :x="m.x" :y="padY - 4" fill="#e25555" font-size="11" text-anchor="middle">×</text>
        <text v-else-if="m.kind === 'open'" :x="m.x" :y="padY - 4" fill="#7bbf6a" font-size="11" text-anchor="middle">○</text>
        <circle v-else :cx="m.x" :cy="m.y" r="5.5" fill="#e0a020" />
      </template>
    </svg>
  </div>
</template>
