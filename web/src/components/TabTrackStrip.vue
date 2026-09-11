<script setup>
// The tab's track picker strip: a toggle pill per track (coloured like its notes
// on the staff), the non-standard tuning warning, load status, and how to read
// the tab. SongSheet docks it above the transport when the song is the player's,
// and under the "Play this song" bar when the song is only being read.
defineProps({
  tracks: { type: Array, required: true },
  selected: { type: Array, required: true }, // indices into tracks
  colorOf: { type: Function, required: true }, // track index -> colour
  tuningNotice: { type: String, default: '' }, // "" = standard tuning
  loading: Boolean,
  error: { type: String, default: '' },
})
const emit = defineEmits(['toggle'])

// Colour key for the tab legend: what each --deg-N paints, as the interval it
// marks in the chord under the note (b3 shares 3's colour, b7 shares 7's), named
// on hover with the intervals that share the colour (see SEMI_TO_DEG in music.js).
const DEG_KEY = [
  { label: 'R', name: 'Root / tonic' },
  { label: '2', name: 'Second (b2, 2)' },
  { label: '3', name: 'Third (minor b3, major 3)' },
  { label: '4', name: 'Fourth (4, #4)' },
  { label: '5', name: 'Fifth' },
  { label: '6', name: 'Sixth (b6, 6)' },
  { label: '7', name: 'Seventh (b7, 7)' },
]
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
    <!-- how to read the tab, pushed to the right of the track tags: first the
         colour key (what each degree of the chord is painted), then the symbol
         key (struck / held / muted) -->
    <span class="tablegend muted small">
      <span class="degkey" title="Colour of a note = what it plays against the chord under it">
        <b v-for="(d, di) in DEG_KEY" :key="di" class="lgd" :style="{ '--c': 'var(--deg-' + di + ')' }" :title="d.name">{{ d.label }}</b>
      </span>
      <span><b class="lgf">3</b> played</span>
      <span><b class="lgf tied">3</b> tied</span>
      <span><b class="lgf dead">x</b> dead</span>
    </span>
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
/* tab reading key: right-aligned in the strip, one chip per symbol */
.tablegend { display: inline-flex; align-items: center; gap: 12px; margin-left: auto; }
.tablegend > span { display: inline-flex; align-items: center; gap: 5px; }
/* the chips mirror the staff: a filled degree-coloured circle with the fret
   inside (the sample uses degree I's colour) */
.tablegend .lgf { font-style: normal; width: 18px; height: 18px; border-radius: 50%;
  display: inline-grid; place-items: center; font-size: 11px; font-weight: 700; line-height: 1;
  background: var(--deg-0); color: var(--dot-ink); font-variant-numeric: tabular-nums; }
/* colour key: one small dot per degree colour, labelled with its interval */
.tablegend .degkey { display: inline-flex; align-items: center; gap: 3px; }
.tablegend .lgd { width: 16px; height: 16px; border-radius: 50%; font-style: normal;
  display: inline-grid; place-items: center; font-size: 9px; font-weight: 700; line-height: 1;
  background: var(--c); color: var(--dot-ink); }
/* not struck: hollow ring, like the staff */
.tablegend .lgf.tied { background: color-mix(in srgb, var(--deg-0) 20%, var(--bg));
  border: 2px solid var(--deg-0); color: var(--deg-0); }
.tablegend .lgf.dead { background: color-mix(in srgb, var(--muted) 20%, var(--bg));
  border: 2px solid var(--muted); color: var(--muted); }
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
