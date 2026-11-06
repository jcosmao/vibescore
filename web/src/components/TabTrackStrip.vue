<script setup>
// The tab's track picker strip: a toggle pill per track (coloured like its notes
// on the staff), the non-standard tuning warning, load status, and two
// collapsible legends (note colour/state, rhythm notation) — kept out of the
// strip's permanent chips and opened on demand so the row stays short. SongSheet
// docks it above the transport when the song is the player's, and under the
// "Play this song" bar when the song is only being read.
import { ref, computed, nextTick } from 'vue'
import { GLYPH } from '../notation.js'
defineProps({
  tracks: { type: Array, required: true },
  selected: { type: Array, required: true }, // indices into tracks
  colorOf: { type: Function, required: true }, // track index -> colour
  tuningNotice: { type: String, default: '' }, // "" = standard tuning
  loading: Boolean,
  error: { type: String, default: '' },
})
const emit = defineEmits(['toggle'])

// Colour key for the note legend: what each --deg-N paints, as the interval it
// marks in the chord under the note (m3 shares M3's colour, m7 shares M7's), named
// on hover with the intervals that share the colour (see SEMI_TO_DEG in music.js).
const DEG_KEY = [
  { label: 'T', name: 'Tonique' },
  { label: '2', name: 'Seconde (m2, M2)' },
  { label: '3', name: 'Tierce (mineure m3, majeure M3)' },
  { label: '4', name: 'Quarte (4, #4)' },
  { label: '5', name: 'Quinte' },
  { label: '6', name: 'Sixte (m6, M6)' },
  { label: '7', name: 'Septieme (m7, M7)' },
]

// Rhythm legend rows, drawn with the same Bravura glyphs as the tab's lane:
// value in quarters (v), dotted, flag count via the value.
const RHYTHM_KEY = [
  { name: 'Ronde', len: '4 temps', v: 4 },
  { name: 'Blanche', len: '2 temps', v: 2 },
  { name: 'Noire', len: '1 temps', v: 1 },
  { name: 'Croche', len: '1/2 temps', v: 0.5 },
  { name: 'Double-croche', len: '1/4 temps', v: 0.25 },
  { name: 'Note pointee', len: 'x1.5', v: 1, dot: true },
]
const REST_KEY = [
  { name: 'Pause', v: 4 }, { name: 'Demi-pause', v: 2 }, { name: 'Soupir', v: 1 },
  { name: 'Demi-soupir', v: 0.5 }, { name: 'Quart de soupir', v: 0.25 },
]
// technique marks drawn over the tab, as written there
const FX_KEY = [
  { mark: 'h / p', name: 'hammer-on / pull-off (arc)' },
  { mark: '/', name: 'slide (trait, arc si lie)' },
  { mark: 'full', name: 'bend (fleche, ¼ ½ full 1½) et relache' },
  { mark: '~~~', name: 'vibrato (ample si large)' },
  { mark: 'P.M.', name: 'palm mute' },
  { mark: 'let ring', name: 'laisser sonner' },
  { mark: 'N.H.', name: 'harmonique (note en losange ; A.H., P.H.)' },
  { mark: 'T', name: 'tapping' },
  { mark: GLYPH.accent + ' ' + GLYPH.marcato + ' ' + GLYPH.staccato, name: 'accent, accent fort, staccato', mus: true },
]

// which legend panel is open: '' | 'notes' | 'rhythm' — only one at a time.
// The panel itself is teleported to <body> (see template) because the strip
// lives inside .transport, which has `overflow-y: auto` for its own (tall)
// mixer panel — that clips any absolutely-positioned child that pokes out of
// its box, including a legend opening upward. Teleporting escapes that; the
// position is then computed by hand from the button row's own rect.
const openPanel = ref('')
const legendsEl = ref(null)
const panelPos = ref({ right: 0, bottom: 0 })
// Clamped so a narrow viewport (phone, or the button sitting near the left
// edge) never pushes the 260px panel's left edge off-screen.
const PANEL_W = 260
function updatePanelPos() {
  if (!legendsEl.value) return
  const r = legendsEl.value.getBoundingClientRect()
  // clientWidth, not innerWidth: a position:fixed element's `right` is measured
  // against the viewport MINUS the scrollbar, but innerWidth includes it — the
  // gap (~15px) was enough to push the panel's left edge past the screen edge.
  const vw = document.documentElement.clientWidth
  const right = Math.max(8, Math.min(vw - r.right, vw - PANEL_W - 8))
  panelPos.value = { right, bottom: window.innerHeight - r.top + 8 }
}
// opens upward: never taller than the room between the button row and the
// sticky app header, so its top stays on screen (it scrolls inside instead)
const panelStyle = computed(() => ({
  right: panelPos.value.right + 'px',
  bottom: panelPos.value.bottom + 'px',
  maxHeight: `min(70vh, calc(100vh - ${panelPos.value.bottom}px - var(--header-h, 63px) - 8px))`,
}))
function togglePanel(name) {
  const next = openPanel.value === name ? '' : name
  openPanel.value = next
  if (next) nextTick(updatePanelPos)
}
</script>

<template>
  <div class="secstrip">
    <span class="muted small">Tracks</span>
    <button
      v-for="(t, i) in tracks" :key="i"
      class="tag" :class="{ on: selected.includes(i) }"
      :style="{ '--c': colorOf(i) }"
      @click="emit('toggle', i)" :title="t.isBass ? 'Bass' : 'Guitar'"
    ><i class="dot" /> {{ t.name }}</button>
    <span v-if="tuningNotice" class="tabwarn" :title="'Les cases de cette tablature supposent un accordage ' + tuningNotice + ', pas le standard.'">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
        <path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0Z" />
        <line x1="12" y1="9" x2="12" y2="13" /><line x1="12" y1="17" x2="12.01" y2="17" />
      </svg>accordage {{ tuningNotice }}
    </span>
    <span v-if="loading" class="muted small">loading...</span>
    <span v-if="error" class="muted small taberr">{{ error }}</span>
    <!-- how to read the tab, collapsed behind two buttons pushed to the right of
         the strip: colour/state of a note, and rhythm notation. Only one panel
         open at a time. -->
    <span class="legends" ref="legendsEl">
      <button class="lgbtn" :class="{ open: openPanel === 'notes' }" @click="togglePanel('notes')">Notes <i class="chev">▾</i></button>
      <button class="lgbtn" :class="{ open: openPanel === 'rhythm' }" @click="togglePanel('rhythm')">♩ Rythme <i class="chev">▾</i></button>
    </span>

    <!-- Teleported to <body> (nested here, not a sibling of .secstrip, so this
         template keeps a SINGLE root — a fragment root stops Vue forwarding
         SongSheet's .secstrip styling onto this div, which silently dropped
         its background/blur/flex layout entirely): .transport (the fixed bar
         this strip docks into) clips overflow for its own tall mixer panel,
         which was hiding these when they opened upward. Positioned by hand
         from the button row's rect (updatePanelPos) since a teleported node
         has no CSS link back to its trigger. -->
    <Teleport to="body">
    <div v-if="openPanel === 'notes'" class="legendpanel" :style="panelStyle">
      <h4>Couleur = degre de l'accord</h4>
      <div class="lgrow" v-for="(d, di) in DEG_KEY" :key="di">
        <b class="lgd" :style="{ '--c': 'var(--deg-' + di + ')' }">{{ d.label }}</b><span>{{ d.name }}</span>
      </div>
      <div class="lgsep" />
      <h4>Etat de la note</h4>
      <div class="lgrow"><b class="lgf">3</b><span>jouee</span></div>
      <div class="lgrow"><b class="lgf tied">3</b><span>tenue</span></div>
      <div class="lgrow"><b class="lgf dead">x</b><span>morte</span></div>
      <div class="lgrow"><b class="lgf harm">5</b><span>harmonique</span></div>
      <div class="lgsep" />
      <h4>Techniques</h4>
      <div class="lgrow" v-for="(f, fi) in FX_KEY" :key="fi"><b class="lgm" :class="{ mus: f.mus }">{{ f.mark }}</b><span>{{ f.name }}</span></div>
    </div>

    <div v-if="openPanel === 'rhythm'" class="legendpanel" :style="panelStyle">
      <h4>Valeurs</h4>
      <div class="lgrow" v-for="r in RHYTHM_KEY" :key="r.name">
        <svg class="ric" viewBox="0 0 30 34">
          <text class="mus" x="11.5" y="28">{{ GLYPH.head[r.v >= 4 ? 4 : r.v >= 2 ? 2 : 1] }}</text>
          <rect v-if="r.v < 4" class="ink" x="17.3" y="7" width="1.3" height="20" />
          <text v-if="r.v < 1" class="mus" x="17.3" y="7">{{ GLYPH.flag[r.v] }}</text>
          <text v-if="r.dot" class="mus" x="21.5" y="28">{{ GLYPH.dot }}</text>
        </svg>
        <span>{{ r.name }}</span><b>{{ r.len }}</b>
      </div>
      <div class="lgrow">
        <svg class="ric" viewBox="0 0 30 34">
          <text class="mus tup" x="15" y="6" text-anchor="middle">{{ GLYPH.tuplet3 }}</text>
          <text v-for="k in 3" :key="k" class="mus" :x="(k - 1) * 10 + 1" y="28">{{ GLYPH.head[1] }}</text>
          <rect v-for="k in 3" :key="'s' + k" class="ink" :x="(k - 1) * 10 + 6.8" y="9" width="1.3" height="18" />
          <rect class="ink" x="6.8" y="9" width="21.3" height="3" />
        </svg>
        <span>Triolet</span><b>3 / 2 temps</b>
      </div>
      <div class="lgsep" />
      <h4>Silences</h4>
      <div class="lgrow" v-for="r in REST_KEY" :key="r.name">
        <svg class="ric" viewBox="0 0 30 34">
          <text class="mus rest" x="15" :y="r.v >= 4 ? 15 : r.v >= 2 ? 23 : 21" text-anchor="middle">{{ GLYPH.rest[r.v] }}</text>
        </svg>
        <span>{{ r.name }}</span>
      </div>
    </div>
    </Teleport>
  </div>
</template>

<style scoped>
/* the strip itself (.secstrip: padding, blurred card ground) is styled by
   SongSheet, which shares it with the metronome row */
.tag { display: inline-flex; align-items: center; gap: 5px; padding: 3px 9px; font-size: 12px;
  border: 1px solid var(--border); border-radius: 12px; cursor: pointer; background: var(--card); color: var(--muted); }
.tag.on { color: var(--fg); border-color: var(--c); background: color-mix(in srgb, var(--c) 14%, var(--card)); }
.tag .dot { width: 9px; height: 9px; border-radius: 50%; background: var(--c); opacity: 0.5; }
.tag.on .dot { opacity: 1; }
.taberr { color: var(--danger); }
/* legend toggles: right-aligned in the strip, each opens its own panel below it */
.legends { display: inline-flex; align-items: center; gap: 6px; margin-left: auto; }
.lgbtn { display: inline-flex; align-items: center; gap: 4px; padding: 3px 9px; font-size: 12px;
  border: 1px solid var(--border); border-radius: 12px; cursor: pointer; background: var(--card); color: var(--muted); }
.lgbtn.open { color: var(--accent); border-color: var(--accent); }
.lgbtn .chev { font-size: 9px; transition: transform 0.15s ease; }
.lgbtn.open .chev { transform: rotate(180deg); }
/* Teleported to <body> (see template) so .transport's own overflow clip (it
   needs overflow-y:auto for its tall mixer panel) can't hide this. `right`/
   `bottom` come from the inline style, computed from the button row's rect. */
.legendpanel { position: fixed; width: 260px; max-width: 80vw;
  max-height: 70vh; overflow-y: auto;
  background: var(--card); border: 1px solid var(--border); border-radius: 10px;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.35); padding: 10px 12px; z-index: 40; text-align: left; }
.legendpanel h4 { margin: 0 0 6px; font-size: 10px; text-transform: uppercase; letter-spacing: 0.04em;
  color: var(--muted); font-weight: 700; }
.legendpanel .lgrow { display: flex; align-items: center; gap: 8px; padding: 3px 0; font-size: 12px; color: var(--fg); }
.legendpanel .lgrow > b:last-child, .legendpanel .lgrow > span + b { margin-left: auto; color: var(--muted); font-weight: 600; font-size: 11px; }
.legendpanel .lgsep { height: 1px; background: var(--border); margin: 8px 0; }
/* colour key: one small dot per degree colour, labelled with its interval */
.lgd { width: 16px; height: 16px; border-radius: 50%; font-style: normal; flex: none;
  display: inline-grid; place-items: center; font-size: 9px; font-weight: 700; line-height: 1;
  background: var(--c); color: var(--dot-ink); }
/* note-state chips mirror the staff: a filled degree-coloured circle with the
   fret inside (the sample uses degree I's colour) */
.lgf { font-style: normal; width: 18px; height: 18px; border-radius: 50%; flex: none;
  display: inline-grid; place-items: center; font-size: 11px; font-weight: 700; line-height: 1;
  background: var(--deg-0); color: var(--dot-ink); font-variant-numeric: tabular-nums; }
.lgf.tied { background: color-mix(in srgb, var(--deg-0) 20%, var(--bg));
  border: 2px solid var(--deg-0); color: var(--deg-0); }
.lgf.dead { background: color-mix(in srgb, var(--muted) 20%, var(--bg));
  border: 2px solid var(--muted); color: var(--muted); }
/* rhythm-symbol icon: the tab lane's Bravura glyphs at legend scale */
.ric { width: 30px; height: 34px; flex: none; overflow: visible; }
.ric .mus { font-family: 'Bravura'; font-size: 24px; fill: var(--fg); }
.ric .mus.rest { fill: var(--accent); }
.ric .mus.tup { font-size: 14px; fill: var(--muted); }
.ric .ink { fill: var(--fg); }
/* harmonic: the staff's diamond */
.lgf.harm { border-radius: 0; width: 20px; height: 20px; clip-path: polygon(50% 0, 100% 50%, 50% 100%, 0 50%); }
/* technique mark, written as on the tab */
.lgm { min-width: 52px; flex: none; font: italic 600 11px system-ui, sans-serif; color: var(--fg); }
.lgm.mus { font-family: 'Bravura'; font-style: normal; font-size: 20px; line-height: 1; }
/* non-standard tuning: icon + tinted text, deliberately NOT a pill (the track
   toggles right next to it are pills, and a bordered chip would read as one
   more track to click) */
.tabwarn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
  color: #b45309;
}
.tabwarn svg { width: 13px; height: 13px; flex: none; }
:root[data-theme="dark"] .tabwarn { color: #fbbf24; }
@media (prefers-color-scheme: dark) {
  :root:not([data-theme="light"]) .tabwarn { color: #fbbf24; }
}
</style>
