<script setup>
// One in-flight upload: spinner, optional "2/3" batch position, file name, then
// the percentage sent, then "processing..." while the server works on it.
// Shared by the song sheet (backing tracks, soundfont downloads on MIDI play)
// and the soundfont admin views.
defineProps({
  name: { type: String, required: true },
  pct: { type: Number, default: 0 },
  phase: { type: String, default: 'upload' }, // 'upload' | 'process'
  idx: { type: Number, default: 0 },
  count: { type: Number, default: 0 },
  status: { type: String, default: '' }, // replaces the percent / processing text
})
</script>

<template>
  <span class="upchip" :title="name">
    <span class="upspin" />
    <span v-if="count > 1" class="upn">{{ idx }}/{{ count }}</span>
    <span class="upname">{{ name }}</span>
    <span class="upst">{{ status || (phase === 'upload' ? pct + '%' : 'processing...') }}</span>
  </span>
</template>

<style scoped>
.upchip {
  display: inline-flex; align-items: center; gap: 6px; min-width: 0; max-width: 260px;
  padding: 3px 9px; border: 1px solid var(--accent); border-radius: 7px;
  font-size: 12px; color: var(--fg); font-variant-numeric: tabular-nums;
}
.upname { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
.upn, .upst { flex: none; color: var(--muted); }
.upspin {
  flex: none; width: 10px; height: 10px; border-radius: 50%;
  border: 2px solid var(--accent); border-right-color: transparent;
  animation: upspin .8s linear infinite;
}
@keyframes upspin { to { transform: rotate(360deg); } }
</style>
