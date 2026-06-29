<script setup>
// Graphical tablature with a playback cursor (UG-style). Renders one or more
// selected fretted tracks overlaid on a shared staff: fret numbers placed within
// each bar by musical time and coloured per track, a light rhythm row, and a
// vertical cursor that glides across the current bar driven by the playback head.
// GP string index 0 is the LOWEST string (drawn at the bottom).
import { ref, computed, watch, nextTick } from 'vue'

const props = defineProps({
  tracks: { type: Array, default: () => [] }, // selected track objects (with .color)
  currentBarIdx: { type: Number, default: 0 },
  playheadFrac: { type: Number, default: 0 },
  playing: { type: Boolean, default: false },
  autoscroll: { type: Boolean, default: true },
  barsPerLine: { type: Number, default: 4 },
})
const emit = defineEmits(['seek']) // play-order bar index

// Shared staff height = the widest track (6 for guitar, 4 for bass-only).
const staffStrings = computed(() =>
  props.tracks.reduce((m, t) => Math.max(m, t.tuning.length), 0) || 6)

const NOTE = ['C', 'C#', 'D', 'D#', 'E', 'F', 'F#', 'G', 'G#', 'A', 'A#', 'B']
function noteName(midi) { return NOTE[((midi % 12) + 12) % 12] }
// Labels top->bottom = highest string first; use the widest track's tuning.
const stringLabels = computed(() => {
  const t = props.tracks.reduce((a, b) => (b.tuning.length > (a ? a.tuning.length : 0) ? b : a), null)
  const tun = t ? t.tuning : []
  return Array.from({ length: staffStrings.value }, (_, r) =>
    tun.length ? noteName(tun[tun.length - 1 - r]) : '')
})

// Total bar count across all selected tracks.
const barCount = computed(() => {
  let max = -1
  for (const t of props.tracks) for (const b of t.beats) if (b.bar > max) max = b.bar
  return max + 1
})

// Per-bar layout: length (quarters) + one layer of beats per track (with colour).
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
    out.forEach((bar, i) => bar.layers.push({ ti, color: trackColor(ti), beats: byBar[i] }))
  })
  for (const bar of out) if (bar.len <= 0) bar.len = 4
  return out
})

// Distinct colour per track: GP colour when present, else a palette fallback.
const PALETTE = ['#e2555a', '#3b82f6', '#10b981', '#f59e0b', '#a855f7', '#ec4899']
function trackColor(ti) {
  const t = props.tracks[ti]
  return (t && t.color) || PALETTE[ti % PALETTE.length]
}

const lines = computed(() => {
  const out = []
  for (let i = 0; i < bars.value.length; i += props.barsPerLine) out.push(bars.value.slice(i, i + props.barsPerLine))
  return out
})

function fretLabel(n) { return n.dead ? 'x' : String(n.fret) }
function beatLeft(bar, beat) { return Math.min(98, (beat.start / bar.len) * 100) }
// Row (top%) for a string index (0 = lowest, bottom).
function stringTop(s) { return ((staffStrings.value - 1 - s) + 0.5) / staffStrings.value * 100 }

// Rhythm flags for a beat duration (quarters): 0 for quarter+, 1 eighth, 2 16th…
function rhythmFlags(dur) {
  if (dur >= 1) return 0
  return Math.max(1, Math.round(Math.log2(1 / dur)))
}
function isLong(dur) { return dur >= 2 } // half/whole -> hollow stem head
// Rhythm row reads the first (primary) track's beats.
function rhythmBeats(bar) {
  const layer = bar.layers[0]
  return layer ? layer.beats : []
}

// --- cursor + autoscroll ---------------------------------------------------- //
const activeBarEl = ref(null)
function setActive(el, idx) { if (idx === props.currentBarIdx) activeBarEl.value = el }
watch(() => props.currentBarIdx, () => {
  if (!props.autoscroll) return
  nextTick(() => {
    if (activeBarEl.value) activeBarEl.value.scrollIntoView({ block: 'center', behavior: 'smooth' })
  })
})
</script>

<template>
  <div class="tabview" v-if="tracks.length">
    <div class="line" v-for="(ln, li) in lines" :key="li">
      <div class="staff" :style="{ '--strings': staffStrings }">
        <span class="tuning">
          <b v-for="(lbl, r) in stringLabels" :key="r">{{ lbl }}</b>
        </span>
        <div
          v-for="bar in ln" :key="bar.idx"
          class="bar" :class="{ active: bar.idx === currentBarIdx }"
          :ref="(el) => setActive(el, bar.idx)"
          @click="emit('seek', bar.idx)"
          :title="'Bar ' + (bar.idx + 1)"
        >
          <i v-for="r in staffStrings" :key="r" class="sline" :style="{ top: ((r - 0.5) / staffStrings * 100) + '%' }" />
          <!-- notes, one layer per selected track (coloured) -->
          <template v-for="layer in bar.layers" :key="layer.ti">
            <template v-for="(beat, bi) in layer.beats" :key="bi">
              <span
                v-for="(n, ni) in beat.notes" :key="ni"
                class="fret" :class="{ tied: n.tie }"
                :style="{ left: beatLeft(bar, beat) + '%', top: stringTop(n.string) + '%', color: layer.color }"
              >{{ fretLabel(n) }}</span>
            </template>
          </template>
          <!-- light rhythm row (primary track) under the staff -->
          <span v-for="(beat, bi) in rhythmBeats(bar)" :key="'r' + bi" class="rstem"
            :class="{ hollow: isLong(beat.dur), rest: beat.rest }" :style="{ left: beatLeft(bar, beat) + '%' }">
            <i v-for="f in rhythmFlags(beat.dur)" :key="f" class="rflag" :style="{ top: (f - 1) * 3 + 'px' }" />
          </span>
          <i v-if="bar.idx === currentBarIdx" class="cursor" :style="{ left: (playheadFrac * 100) + '%' }" />
        </div>
      </div>
    </div>
  </div>
  <p v-else class="muted">No track selected.</p>
</template>

<style scoped>
.tabview { display: flex; flex-direction: column; gap: 30px; padding: 8px 0; }
.staff { display: flex; align-items: stretch; }
.tuning { display: flex; flex-direction: column; justify-content: space-between; padding: 6px 6px 22px 0;
  font-size: 11px; color: var(--muted); width: 16px; text-align: right; }
.tuning b { font-weight: 600; line-height: 1; }
/* extra bottom padding on each bar reserves room for the rhythm row */
.bar { position: relative; flex: 1; min-height: calc(var(--strings) * 16px); padding-bottom: 16px;
  border-left: 1px solid var(--border); cursor: pointer; }
.bar:last-child { border-right: 1px solid var(--border); }
.bar.active { background: color-mix(in srgb, var(--accent) 8%, transparent); }
.sline { position: absolute; left: 0; right: 0; height: 1px; background: var(--border); transform: translateY(-50%); }
.fret { position: absolute; transform: translate(-50%, -50%); font-size: 12px; font-variant-numeric: tabular-nums;
  background: var(--bg); padding: 0 2px; line-height: 1; font-weight: 600; }
.fret.tied { opacity: 0.5; }
/* rhythm row: a stem hanging below the staff, with flags for short durations */
.rstem { position: absolute; bottom: 2px; width: 1px; height: 11px; background: var(--muted); transform: translateX(-50%); }
.rstem.hollow { opacity: 0.5; }
.rstem.rest { background: transparent; }
.rflag { position: absolute; left: 0; width: 5px; height: 1px; background: var(--muted); }
.cursor { position: absolute; top: 0; bottom: 0; width: 2px; background: var(--accent); transform: translateX(-1px);
  pointer-events: none; box-shadow: 0 0 4px var(--accent); }
</style>
