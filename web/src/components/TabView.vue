<script setup>
// Graphical tablature with a playback cursor (UG-style). Renders one or more
// selected fretted tracks overlaid on a shared staff: fret numbers placed within
// each bar by musical time and coloured per track, a rhythm lane (stems + beams
// grouped per beat, like Ultimate Guitar), and a vertical cursor that glides
// across the current bar driven by the playback head. GP string index 0 is the
// LOWEST string (drawn at the bottom).
import { ref, computed, watch, nextTick } from 'vue'

const props = defineProps({
  tracks: { type: Array, default: () => [] }, // selected track objects (with .color)
  chordsByBar: { type: Array, default: () => [] }, // [barIdx] -> [{ name, frac, color }]
  sectionsByBar: { type: Array, default: () => [] }, // [barIdx] -> section name ("" = none)
  sectionColorByBar: { type: Array, default: () => [] }, // [barIdx] -> label color ("" = default)
  lyrics: { type: Array, default: () => [] }, // [{ bar, start, text }] sung syllables
  currentBarIdx: { type: Number, default: 0 },
  playheadFrac: { type: Number, default: 0 },
  playing: { type: Boolean, default: false },
  autoscroll: { type: Boolean, default: true },
  barsPerLine: { type: Number, default: 4 },
})
const emit = defineEmits(['seek']) // play-order bar index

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
    out.forEach((bar, i) => bar.layers.push({ ti, color: t.color, beats: byBar[i] }))
  })
  for (const bar of out) if (bar.len <= 0) bar.len = 4
  return out
})

const lines = computed(() => {
  const out = []
  for (let i = 0; i < bars.value.length; i += props.barsPerLine) out.push(bars.value.slice(i, i + props.barsPerLine))
  return out
})

function fretLabel(n) { return n.dead ? 'x' : String(n.fret) }
function beatLeft(bar, beat) { return Math.min(98, (beat.start / bar.len) * 100) }
function stringTop(s) { return ((staffStrings.value - 1 - s) + 0.5) / staffStrings.value * 100 }

// --- rhythm lane (UG-style): stems + beams grouped per beat ---------------- //
// Number of beams/flags for a duration in quarters (eighth=1, 16th=2, 32nd=3;
// quarter and longer = 0).
function beamCount(dur) {
  if (dur >= 1) return 0
  return Math.max(1, Math.round(Math.log2(0.5 / dur)) + 1)
}
// Build the rhythm for a bar from the PRIMARY (first) selected track: a stem per
// beat, plus beam groups (consecutive short notes within the same quarter beat).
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
  const stems = beats.map((b) => ({
    x: beatLeft(bar, b), beams: beamCount(b.dur), rest: b.rest, half: b.dur >= 2,
  }))
  const groups = []
  let cur = null
  beats.forEach((b, i) => {
    const q = Math.floor(b.start + 1e-6)
    const bc = beamCount(b.dur)
    if (bc > 0 && !b.rest) {
      if (cur && cur.q === q) { cur.idx.push(i); cur.level = Math.max(cur.level, bc) }
      else { cur = { q, idx: [i], level: bc }; groups.push(cur) }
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
  return { stems, beams }
}

const lineOf = (barIdx) => Math.floor(barIdx / props.barsPerLine)
// whether the song exposes any structure tags at all (else the lane is hidden)
const hasSections = computed(() => props.sectionsByBar.some(Boolean))

// --- cursor (imperative) + autoscroll -------------------------------------- //
// The cursor is positioned by directly setting its style each frame, so the (large)
// tab template never re-renders on playhead changes — that was the jank source.
const activeBarEl = ref(null)
const cursorEl = ref(null)
function setActive(el, idx) { if (idx === props.currentBarIdx) activeBarEl.value = el }
function setCursor(el) {
  cursorEl.value = el
  if (el) el.style.left = (props.playheadFrac * 100) + '%'
}
// karaoke on the lyric lanes: recolour imperatively per frame (like the
// cursor) so the big tab template never re-renders on the playhead. A word is
// sung once its bar is past, or its onset fraction is reached in the active bar.
const rootEl = ref(null)
function paintSyls(f) {
  if (!rootEl.value) return
  const cur = props.currentBarIdx
  const on = props.playing
  for (const s of rootEl.value.querySelectorAll('.linelyrics .syl')) {
    const b = Number(s.dataset.bar)
    s.classList.toggle('sung', on && (b < cur || (b === cur && parseFloat(s.dataset.frac || '0') <= f)))
  }
}
watch(() => props.playheadFrac, (f) => {
  if (cursorEl.value) cursorEl.value.style.left = (f * 100) + '%'
  paintSyls(f)
})
watch(() => props.playing, () => paintSyls(props.playheadFrac))
// Scroll only when the active line changes (not every bar/frame). A jump of
// two or more lines is a deliberate navigation (section label, bar click) —
// follow it even when auto-scroll is off.
watch(() => lineOf(props.currentBarIdx), (nl, ol) => {
  if (!props.autoscroll && Math.abs(nl - (ol || 0)) < 2) return
  nextTick(() => {
    if (activeBarEl.value) activeBarEl.value.scrollIntoView({ block: 'center', behavior: 'smooth' })
  })
})

// --- lyric collision avoidance --------------------------------------------- //
// Syllables are absolutely placed by their musical onset; when onsets are close
// their (nowrap) boxes overlap. This pass keeps the onset position but nudges any
// syllable right so it never overlaps the previous one. Onset positions are static
// per bar, so it runs on mount + on width changes (ResizeObserver) — NOT per frame.
function fitLyrics(el) {
  const W = el.clientWidth || 1
  const kids = [...el.children]
  let prevRight = -Infinity
  for (const k of kids) {
    const pct = parseFloat(k.dataset.left || '0')
    let leftPx = (pct / 100) * W
    if (leftPx < prevRight + 3) leftPx = prevRight + 3 // min 3px gap
    k.style.left = leftPx + 'px'
    prevRight = leftPx + k.offsetWidth
  }
  // clamp back INSIDE the bar (right-to-left): a syllable near the bar end must
  // not spill over the next bar's lane — bunch up against the bar edge instead.
  let nextLeft = W + 2
  for (let i = kids.length - 1; i >= 0; i--) {
    const k = kids[i]
    let left = parseFloat(k.style.left) || 0
    const kw = k.offsetWidth
    if (left + kw > nextLeft - 3) left = Math.max(0, nextLeft - 3 - kw)
    k.style.left = left + 'px'
    nextLeft = left
  }
}
const vLyricfit = {
  mounted(el) { el.__sig = el.textContent; fitLyrics(el); const ro = new ResizeObserver(() => fitLyrics(el)); ro.observe(el); el.__ro = ro },
  // the template re-renders every bar advance; only re-fit when the syllables
  // themselves changed (track/song switch), not on playback position.
  updated(el) { if (el.textContent !== el.__sig) { el.__sig = el.textContent; fitLyrics(el) } },
  unmounted(el) { if (el.__ro) el.__ro.disconnect() },
}
</script>

<template>
  <div class="tabview" v-if="tracks.length" ref="rootEl">
    <div class="line" v-for="(ln, li) in lines" :key="li">
      <div class="staff" :style="{ '--strings': staffStrings }">
        <div
          v-for="(bar, bxi) in ln" :key="bar.idx"
          class="bar" :class="{ active: bar.idx === currentBarIdx }"
          :ref="(el) => setActive(el, bar.idx)"
          @click="emit('seek', bar.idx)"
          :title="'Bar ' + (bar.idx + 1)"
        >
          <!-- structure lane: a tag (Intro / Verse / Chorus / Solo…) on a section's
               first bar. Always rendered (fixed height) so bars stay aligned. -->
          <div v-if="hasSections" class="seclane"><span v-if="sectionsByBar[bar.idx]" class="section-tag"
            :style="sectionColorByBar[bar.idx] ? { '--c': sectionColorByBar[bar.idx] } : null">{{ sectionsByBar[bar.idx] }}</span></div>
          <!-- chord name(s) for this bar, placed by onset -->
          <div class="chords">
            <span v-for="(c, ci) in (chordsByBar[bar.idx] || [])" :key="ci"
              class="chord" :style="{ left: (c.frac * 100) + '%', color: c.color || 'var(--accent)' }">{{ c.name }}</span>
          </div>
          <div class="grid">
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
                  class="fret" :class="{ tied: n.tie }"
                  :style="{ left: beatLeft(bar, beat) + '%', top: stringTop(n.string) + '%', color: layer.color }"
                >{{ fretLabel(n) }}</span>
              </template>
            </template>
            <i v-if="bar.idx === currentBarIdx" class="cursor" :ref="setCursor" />
          </div>
          <!-- rhythm lane (memoised per bar) -->
          <div class="rhythm">
            <template v-for="(st, si) in rhythmByBar[bar.idx].stems" :key="si">
              <i v-if="!st.rest" class="stem" :style="{ left: st.x + '%' }" />
              <i v-for="f in st.flags" :key="'f' + f" class="flag" :style="{ left: st.x + '%', bottom: (2 + (f - 1) * 3) + 'px' }" />
            </template>
            <i v-for="(bm, bi) in rhythmByBar[bar.idx].beams" :key="'b' + bi" class="beam"
              :style="{ left: bm.x0 + '%', width: (bm.x1 - bm.x0) + '%', bottom: (2 + bm.l * 3) + 'px' }" />
          </div>
        </div>
      </div>
      <!-- lyric lane for the whole line: onset-placed words, de-overlapped by
           v-lyricfit across bar boundaries; karaoke colours via paintSyls -->
      <div class="linelyrics" v-if="lineLyrics[li].length" v-lyricfit>
        <span v-for="(ly, yi) in lineLyrics[li]" :key="yi" class="syl"
          :data-left="ly.left" :data-bar="ly.bar" :data-frac="ly.frac.toFixed(4)"
          :style="{ left: ly.left + '%' }">{{ ly.text }}</span>
      </div>
    </div>
    <div class="tab-legend muted">
      <span><i class="lg-fret">3</i> played note</span>
      <span><i class="lg-fret tied">3</i> tied — held from the previous note, not restruck</span>
    </div>
  </div>
  <p v-else class="muted">No track selected.</p>
</template>

<style scoped>
.tabview { display: flex; flex-direction: column; gap: 26px; padding: 8px 0; }
/* left padding = gutter for the string-name labels (which live inside the first
   bar's grid at left:-16px, so they share the lines' exact coordinates) */
.staff { display: flex; align-items: flex-start; padding-left: 18px; }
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
  white-space: nowrap; }
.slabel { position: absolute; left: -16px; width: 14px; text-align: right; transform: translateY(-50%);
  font-size: 11px; font-weight: 600; line-height: 1; color: var(--muted); }
.bar { flex: 1; cursor: pointer; }
.bar:last-child .grid { border-right: 1px solid var(--border); }
.bar.active .grid { background: color-mix(in srgb, var(--accent) 8%, transparent); }
/* the fret grid (string lines) */
.grid { position: relative; height: calc(var(--strings) * 16px); border-left: 1px solid var(--border); }
.sline { position: absolute; left: 0; right: 0; height: 1px; background: var(--border); transform: translateY(-50%); }
.fret { position: absolute; transform: translate(-50%, -50%); font-size: 12px; font-variant-numeric: tabular-nums;
  background: var(--bg); padding: 0 2px; line-height: 1; font-weight: 600; }
.fret.tied { opacity: 0.5; }
/* legend under the staff explaining the tied-note shading */
.tab-legend { display: flex; flex-wrap: wrap; gap: 18px; font-size: 11px; padding: 4px 0 0 18px; align-items: center; }
.tab-legend span { display: inline-flex; align-items: center; gap: 6px; }
.lg-fret { font-style: normal; font-size: 12px; font-weight: 600; font-variant-numeric: tabular-nums;
  border: 1px solid var(--border); border-radius: 3px; padding: 0 4px; line-height: 1.3; color: var(--fg); }
.lg-fret.tied { opacity: 0.5; }
.cursor { position: absolute; top: 0; bottom: 0; width: 2px; background: var(--accent); transform: translateX(-1px);
  pointer-events: none; box-shadow: 0 0 4px var(--accent); will-change: left;
  /* bridge the discrete per-frame samples so motion looks continuous */
  transition: left 0.07s linear; }
/* dedicated rhythm lane under the grid: stems hang down, beams join groups */
.rhythm { position: relative; height: 18px; }
.stem { position: absolute; bottom: 2px; width: 1px; height: 14px; background: var(--muted); transform: translateX(-50%); }
.beam { position: absolute; height: 2px; background: var(--muted); }
.flag { position: absolute; width: 5px; height: 1px; background: var(--muted); transform: rotate(20deg); transform-origin: left; }
/* lyric lane spanning the whole line: onset-placed words, de-overlapped by
   fitLyrics across bar boundaries (18px = the staff's string-label gutter) */
.linelyrics { position: relative; height: 20px; margin: 3px 0 0 18px; overflow: hidden; }
.syl { position: absolute; top: 0; transform: translateX(-1px); font-size: 14px; color: var(--fg); white-space: nowrap; transition: color .12s ease; }
.syl.sung { color: var(--accent); font-weight: 600; }
</style>
