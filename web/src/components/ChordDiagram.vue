<script setup>
import { computed } from 'vue'
import { chordToneDegreeIndex, chordToneLabel } from '../music.js'

// EADGBE — what the library fingerings assume, and the fallback when the song
// does not carry its own tuning.
const STANDARD = [40, 45, 50, 55, 59, 64]

// Port of chordSVG() from viewer.html. frets runs low->high string;
// null/undefined = muted, 0 = open, n = fret n.
const props = defineProps({
  name: String,
  frets: { type: Array, default: null },
  baseFret: { type: Number, default: 0 },
  color: { type: String, default: null },
  // String tuning (MIDI, lowest string first): with the chord name it turns a
  // pressed fret into an interval above the chord root, which colours the dot
  // and labels it (R / M3 / 5 / m7…) — the same reading the tablature uses.
  tuning: { type: Array, default: null }, // null/empty -> STANDARD (see toneOf)
})

// 20px per string (was 16x18) so a numbered r8 dot fits between the fret lines.
// padX is also the left gutter the starting-fret number is drawn in, clear of
// the low string's dot — 26px so a two-digit bold number ("12") still sits
// inside the SVG instead of being clipped.
const W = 20, H = 20, padX = 26, padY = 16, nf = 5
const R = 8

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
      markers.push({ kind: 'open', x, ...toneOf(i, 0) })
    } else {
      const rel = f - start + 1
      markers.push({ kind: 'dot', x, y: padY + (rel - 0.5) * H, ...toneOf(i, f) })
    }
  }
  return { n, width, height, start, hLines, vLines, markers, gridRight: padX + (n - 1) * W }
})

// What the note on string `i` at fret `f` is within this chord: its degree
// colour index and its interval label. deg -1 (unparseable chord name, or a
// tuning that does not cover the string) means a grey, unlabelled dot.
function toneOf(i, f) {
  const tun = props.tuning && props.tuning.length ? props.tuning : STANDARD
  if (i >= tun.length) return { deg: -1, label: '' }
  const midi = tun[i] + f
  return { deg: chordToneDegreeIndex(props.name, midi), label: chordToneLabel(props.name, midi) }
}
const degColor = (d) => (d >= 0 ? `var(--deg-${d})` : 'var(--muted)')
</script>

<template>
  <div class="chord" :style="color ? { borderColor: color } : null">
    <div class="nm" :style="color ? { color } : null">{{ name }}</div>
    <div v-if="!geom" class="muted">No diagram</div>
    <svg aria-hidden="true" v-else :width="geom.width" :height="geom.height">
      <rect v-if="geom.start === 1" :x="padX" :y="padY" :width="geom.gridRight - padX" height="3" fill="currentColor" />
      <!-- shape up the neck: the starting fret as a bare bold number -->
      <text v-else :x="padX - R - 3" :y="padY + H * 0.78" fill="currentColor" font-size="11"
        font-weight="700" text-anchor="end">{{ geom.start }}</text>
      <line v-for="(y, i) in geom.hLines" :key="'h' + i" :x1="padX" :y1="y" :x2="geom.gridRight" :y2="y" stroke="#555" />
      <line v-for="(x, i) in geom.vLines" :key="'v' + i" :x1="x" :y1="padY" :x2="x" :y2="padY + nf * H" stroke="#555" />
      <template v-for="(m, i) in geom.markers" :key="'m' + i">
        <!-- muted string: grey, since red now belongs to degree I -->
        <text v-if="m.kind === 'mute'" :x="m.x" :y="padY - 4" fill="var(--muted)" font-size="11" text-anchor="middle">×</text>
        <!-- open string: the nut circle takes the degree colour of the open note -->
        <text v-else-if="m.kind === 'open'" :x="m.x" :y="padY - 4" :fill="degColor(m.deg)" font-size="11" text-anchor="middle">○</text>
        <!-- pressed note: the tablature's dot — colour and label from the note's
             interval in the chord (R / M3 / 5 / m7…). Longer labels shrink so
             they stay inside the circle. -->
        <template v-else>
          <circle :cx="m.x" :cy="m.y" :r="R" :fill="degColor(m.deg)" />
          <text v-if="m.label" :x="m.x" :y="m.y + [3.6, 3, 2.5][m.label.length - 1]"
            fill="var(--dot-ink)" :font-size="[10.5, 8, 6.5][m.label.length - 1]"
            font-weight="700" text-anchor="middle">{{ m.label }}</text>
        </template>
      </template>
    </svg>
  </div>
</template>
