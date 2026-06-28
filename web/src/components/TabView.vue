<script setup>
// Graphical tablature with a playback cursor (UG-style). Renders the selected
// fretted track as wrapped staves (barsPerLine measures per line); fret numbers
// are positioned within each bar by musical time, and a vertical cursor glides
// across the current bar driven by the playback head (currentBarIdx + frac).
import { ref, computed, watch, nextTick } from 'vue'

const props = defineProps({
  tab: { type: Object, required: true },          // { tracks: [...] }
  trackIndex: { type: Number, default: 0 },
  currentBarIdx: { type: Number, default: 0 },    // play-order bar index (== tab beat .bar)
  playheadFrac: { type: Number, default: 0 },     // 0..1 within the current bar
  playing: { type: Boolean, default: false },
  autoscroll: { type: Boolean, default: true },
  barsPerLine: { type: Number, default: 4 },
})
const emit = defineEmits(['seek']) // emits a play-order bar index

const track = computed(() => props.tab.tracks[props.trackIndex] || null)
const numStrings = computed(() => (track.value ? track.value.tuning.length : 6))

// Note-name letters for the string labels (left of each staff). GP string index 0
// is the highest-pitched string (top line); tuning is listed low->high, so the top
// label is the last tuning entry.
const NOTE = ['C', 'C#', 'D', 'D#', 'E', 'F', 'F#', 'G', 'G#', 'A', 'A#', 'B']
function noteName(midi) { return NOTE[((midi % 12) + 12) % 12] }
const stringLabels = computed(() => {
  const t = track.value
  if (!t) return []
  // row r (top..bottom) == GP string r == tuning[len-1-r]
  return t.tuning.map((_, r) => noteName(t.tuning[t.tuning.length - 1 - r]))
})

// Dense list of bars (fill gaps where the track is silent) so bar indices line up
// with the playback timeline. Each bar: { idx, len (quarters), beats }.
const bars = computed(() => {
  const t = track.value
  if (!t) return []
  let maxBar = -1
  for (const b of t.beats) if (b.bar > maxBar) maxBar = b.bar
  const out = []
  for (let i = 0; i <= maxBar; i++) out.push({ idx: i, len: 0, beats: [] })
  for (const b of t.beats) {
    const bar = out[b.bar]
    bar.beats.push(b)
    bar.len = Math.max(bar.len, b.start + b.dur)
  }
  for (const bar of out) if (bar.len <= 0) bar.len = 4 // empty bar -> assume 4/4 for layout
  return out
})

// Wrap bars into lines of barsPerLine.
const lines = computed(() => {
  const out = []
  const bs = bars.value
  for (let i = 0; i < bs.length; i += props.barsPerLine) out.push(bs.slice(i, i + props.barsPerLine))
  return out
})

// Fret label for a note ('x' for a dead/muted note).
function fretLabel(n) { return n.dead ? 'x' : String(n.fret) }
// Horizontal position (%) of a beat within its bar, by musical time.
function beatLeft(bar, beat) { return Math.min(98, (beat.start / bar.len) * 100) }

// --- cursor + autoscroll ---------------------------------------------------- //
const activeBarEl = ref(null)
function setActive(el, idx) { if (idx === props.currentBarIdx) activeBarEl.value = el }
watch(() => props.currentBarIdx, () => {
  if (!props.autoscroll || !props.playing) return
  nextTick(() => {
    if (activeBarEl.value) activeBarEl.value.scrollIntoView({ block: 'center', behavior: 'smooth' })
  })
})
</script>

<template>
  <div class="tabview" v-if="track">
    <div class="line" v-for="(ln, li) in lines" :key="li">
      <div class="staff" :style="{ '--strings': numStrings }">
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
          <!-- string lines -->
          <i v-for="r in numStrings" :key="r" class="sline" :style="{ top: ((r - 0.5) / numStrings * 100) + '%' }" />
          <!-- notes -->
          <template v-for="(beat, bi) in bar.beats" :key="bi">
            <span
              v-for="(n, ni) in beat.notes" :key="ni"
              class="fret" :class="{ tied: n.tie, dead: n.dead }"
              :style="{ left: beatLeft(bar, beat) + '%', top: ((n.string + 0.5) / numStrings * 100) + '%' }"
            >{{ fretLabel(n) }}</span>
          </template>
          <!-- playback cursor -->
          <i v-if="bar.idx === currentBarIdx" class="cursor" :style="{ left: (playheadFrac * 100) + '%' }" />
        </div>
      </div>
    </div>
  </div>
  <p v-else class="muted">No tablature for this track.</p>
</template>

<style scoped>
.tabview { display: flex; flex-direction: column; gap: 22px; padding: 8px 0; }
.line { width: 100%; }
.staff { display: flex; align-items: stretch; }
.tuning { display: flex; flex-direction: column; justify-content: space-between; padding: 6px 6px 6px 0;
  font-size: 11px; color: var(--muted); width: 16px; text-align: right; }
.tuning b { font-weight: 600; line-height: 1; }
.bar { position: relative; flex: 1; min-height: calc(var(--strings) * 16px); border-left: 1px solid var(--border);
  cursor: pointer; }
.bar:last-child { border-right: 1px solid var(--border); }
.bar.active { background: color-mix(in srgb, var(--accent) 8%, transparent); }
.sline { position: absolute; left: 0; right: 0; height: 1px; background: var(--border); transform: translateY(-50%); }
.fret { position: absolute; transform: translate(-50%, -50%); font-size: 12px; font-variant-numeric: tabular-nums;
  background: var(--bg); padding: 0 2px; color: var(--text); line-height: 1; }
.fret.tied { opacity: 0.5; }
.fret.dead { color: var(--muted); }
.cursor { position: absolute; top: 0; bottom: 0; width: 2px; background: var(--accent); transform: translateX(-1px);
  pointer-events: none; box-shadow: 0 0 4px var(--accent); }
</style>
