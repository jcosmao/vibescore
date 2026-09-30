<script setup>
// The tab's track picker strip: a toggle pill per track (coloured like its notes
// on the staff), the non-standard tuning warning, load status, and two
// collapsible legends (note colour/state, rhythm notation) — kept out of the
// strip's permanent chips and opened on demand so the row stays short. SongSheet
// docks it above the transport when the song is the player's, and under the
// "Play this song" bar when the song is only being read.
import { ref, nextTick } from 'vue'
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
    <div v-if="openPanel === 'notes'" class="legendpanel" :style="{ right: panelPos.right + 'px', bottom: panelPos.bottom + 'px' }">
      <h4>Couleur = degre de l'accord</h4>
      <div class="lgrow" v-for="(d, di) in DEG_KEY" :key="di">
        <b class="lgd" :style="{ '--c': 'var(--deg-' + di + ')' }">{{ d.label }}</b><span>{{ d.name }}</span>
      </div>
      <div class="lgsep" />
      <h4>Etat de la note</h4>
      <div class="lgrow"><b class="lgf">3</b><span>jouee</span></div>
      <div class="lgrow"><b class="lgf tied">3</b><span>tenue</span></div>
      <div class="lgrow"><b class="lgf dead">x</b><span>morte</span></div>
    </div>

    <div v-if="openPanel === 'rhythm'" class="legendpanel" :style="{ right: panelPos.right + 'px', bottom: panelPos.bottom + 'px' }">
      <h4>Valeurs</h4>
      <div class="lgrow"><i class="ric"><i class="head hollow" /></i><span>Ronde</span><b>4 temps</b></div>
      <div class="lgrow"><i class="ric"><i class="stem" /><i class="head hollow" /></i><span>Blanche</span><b>2 temps</b></div>
      <div class="lgrow"><i class="ric"><i class="stem" /><i class="head" /></i><span>Noire</span><b>1 temps</b></div>
      <div class="lgrow"><i class="ric"><i class="stem" /><i class="head" /><i class="flag" style="bottom:9px" /></i><span>Croche</span><b>1/2 temps</b></div>
      <div class="lgrow"><i class="ric"><i class="stem" /><i class="head" /><i class="flag" style="bottom:9px" /><i class="flag" style="bottom:4px" /></i><span>Double-croche</span><b>1/4 temps</b></div>
      <div class="lgrow"><i class="ric"><i class="stem" /><i class="head" /><i class="augdot" /></i><span>Note pointee</span><b>x1.5</b></div>
      <div class="lgrow"><i class="ric"><i class="beam3" /><i class="stem3" style="left:5px" /><i class="stem3" style="left:15px" /><i class="stem3" style="left:25px" /><b class="tup3">3</b></i><span>Triolet</span><b>3 / 2 temps</b></div>
      <div class="lgsep" />
      <h4>Silences</h4>
      <div class="lgrow"><i class="ric"><b class="rglyph">𝄽</b></i><span>Silence (croche 𝄾, double 𝄿)</span></div>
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
.taberr { color: #e2555a; }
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
/* rhythm-symbol icon box: same shapes as TabView's rhythm lane, at legend scale */
.ric { position: relative; width: 30px; height: 22px; flex: none; }
.ric .stem { position: absolute; bottom: 2px; left: 10px; width: 2px; height: 16px; background: var(--fg); }
.ric .head { position: absolute; bottom: 0; left: 10px; width: 9px; height: 7px; border-radius: 50%;
  transform: translateX(-50%); background: var(--fg); }
.ric .head.hollow { background: transparent; border: 1.5px solid var(--fg); }
.ric .flag { position: absolute; left: 11px; width: 9px; height: 7px; border-radius: 0 0 0 7px; background: var(--fg); }
.ric .augdot { position: absolute; bottom: 4px; left: 16px; width: 3px; height: 3px; border-radius: 50%; background: var(--fg); }
.ric .beam3 { position: absolute; bottom: 12px; left: 2px; width: 24px; height: 3px; background: var(--fg); border-radius: 1px; }
.ric .stem3 { position: absolute; bottom: 2px; width: 2px; height: 12px; background: var(--fg); }
.ric .tup3 { position: absolute; top: -2px; left: 10px; font-size: 9px; font-weight: 700; color: var(--muted); }
.ric .rglyph { position: absolute; bottom: 0; left: 10px; font-size: 16px; font-style: normal;
  color: var(--fg); transform: translateX(-50%); }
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
