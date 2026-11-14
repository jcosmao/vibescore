<script setup>
// Big round play / pause button, shared by the song sheet and the player bar.
defineProps({ playing: Boolean, busy: Boolean, title: String })
defineEmits(['click'])
</script>

<template>
  <button class="play" :class="{ loading: busy }" :title="title" @click="$emit('click')">
    <svg aria-hidden="true" v-if="busy" class="spinner" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round">
      <path d="M12 3a9 9 0 1 0 9 9" />
    </svg>
    <svg aria-hidden="true" v-else-if="playing" viewBox="0 0 24 24" fill="currentColor">
      <rect x="6.5" y="5" width="4" height="14" rx="1" /><rect x="13.5" y="5" width="4" height="14" rx="1" />
    </svg>
    <svg aria-hidden="true" v-else viewBox="0 0 24 24" fill="currentColor">
      <polygon points="8.5 5 19 12 8.5 19" />
    </svg>
  </button>
</template>

<style scoped>
.play {
  width: 48px; height: 48px; min-width: 48px; padding: 0; border-radius: 50%;
  display: inline-flex; align-items: center; justify-content: center;
  background: var(--accent); color: var(--on-accent); font-weight: 600; border: none; cursor: pointer;
  transition: filter .12s;
}
.play:hover:not(:disabled) { filter: brightness(1.08); }
.play.loading { cursor: progress; }
.play svg { width: 22px; height: 22px; display: block; }
.play .spinner { animation: spin .8s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
</style>
