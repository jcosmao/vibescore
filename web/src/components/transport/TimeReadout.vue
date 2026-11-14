<script setup>
// The dark monospace transport readout box. Content is slotted so each view fills
// it (song: bar.beat + elapsed/total; player bar: elapsed/total). `big` = the song's
// larger masterrow size.
defineProps({ big: Boolean })
</script>

<template>
  <span class="ptime" :class="{ big }"><slot /></span>
</template>

<style scoped>
.ptime {
  display: inline-flex; align-items: baseline; gap: 8px; white-space: nowrap;
  font-family: var(--font-timecode);
  font-variant-numeric: tabular-nums;
  padding: 4px 10px; border-radius: 6px;
  background: var(--lcd-bg); border: 1px solid var(--lcd-edge);
  box-shadow: inset 0 1px 3px var(--shade-4);
  color: var(--lcd-fg);
}
.ptime.big { font-size: 18px; padding: 6px 14px; }
/* slotted spans the song fills in */
.ptime :slotted(.tc-bar) { font-weight: 700; color: var(--on-fill); }
.ptime :slotted(.tc-beat) { font-weight: 400; color: var(--lcd-dim); font-size: 0.85em; }
.ptime :slotted(.tc-bar)::before { content: "▌"; opacity: 0.4; margin-right: 3px; }
.ptime :slotted(.tc-dur) { color: var(--lcd-dim); }
</style>
