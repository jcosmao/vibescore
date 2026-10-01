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
  font-family: 'Share Tech Mono', ui-monospace, "SF Mono", Menlo, Consolas, monospace;
  font-variant-numeric: tabular-nums;
  padding: 4px 10px; border-radius: 6px;
  background: #0b0c10; border: 1px solid #34383f;
  box-shadow: inset 0 1px 3px rgba(0, 0, 0, 0.6);
  color: #f2f3f5;
}
.ptime.big { font-size: 18px; padding: 6px 14px; }
/* slotted spans the song fills in */
.ptime :slotted(.tc-bar) { font-weight: 700; color: #fff; }
.ptime :slotted(.tc-beat) { font-weight: 400; color: #9aa0aa; font-size: 0.85em; }
.ptime :slotted(.tc-bar)::before { content: "▌"; opacity: 0.4; margin-right: 3px; }
.ptime :slotted(.tc-dur) { color: #8b909a; }
</style>
