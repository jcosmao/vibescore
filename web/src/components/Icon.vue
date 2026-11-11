<script setup>
// Small inline icons replacing Unicode glyphs whose look depended on the system font.
defineProps({ name: { type: String, required: true }, filled: Boolean })
</script>

<template>
  <svg class="icon" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2"
    stroke-linecap="round" stroke-linejoin="round">
    <polygon v-if="name === 'star'" :fill="filled ? 'currentColor' : 'none'"
      points="12 2.5 15 8.6 21.6 9.5 16.8 14.2 18 20.8 12 17.6 6 20.8 7.2 14.2 2.4 9.5 9 8.6" />
    <template v-else-if="name === 'warn'">
      <path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0Z" />
      <line x1="12" y1="9" x2="12" y2="13" /><line x1="12" y1="17" x2="12.01" y2="17" />
    </template>
    <polyline v-else-if="name === 'check'" stroke-width="2.6" points="4 12.5 9.5 18 20 6.5" />
    <template v-else-if="name === 'note'">
      <path d="M9 18V5l12-2v13" /><circle cx="6" cy="18" r="3" /><circle cx="18" cy="16" r="3" />
    </template>
  </svg>
</template>

<style>
.icon { width: 1em; height: 1em; vertical-align: -0.125em; flex: none; }
</style>
