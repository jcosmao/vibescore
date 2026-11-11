<script setup>
// Ghost icon button with an optional `on` state — metronome, loop, count-in,
// autoscroll, gear… The SVG is passed as the default slot. `round` gives the
// 36px circular variant used for the song's back/stop transport buttons.
defineProps({ on: Boolean, disabled: Boolean, title: String, round: Boolean })
defineEmits(['click'])
</script>

<template>
  <button class="ico" :class="{ on, round }" :disabled="disabled" :title="title" @click="$emit('click', $event)">
    <slot />
  </button>
</template>

<style scoped>
.ico {
  display: inline-flex; align-items: center; justify-content: center;
  padding: 5px; color: var(--muted);
  background: transparent; border: 1px solid transparent; border-radius: 7px;
  cursor: pointer; transition: background .12s, border-color .12s, color .12s;
}
.ico:hover:not(:disabled) { color: var(--fg); background: var(--border); }
.ico.on { color: var(--fg); }
.ico:disabled { opacity: .4; cursor: not-allowed; }
.ico :slotted(svg) { width: 18px; height: 18px; display: block; }
.ico.round { width: 36px; height: 36px; padding: 0; border-radius: 50%; border: 1px solid var(--border); }
</style>
