<script setup>
// Metronome volume + per-beat click pattern (off → click → accent). v-model:vol;
// `clicks` is the per-beat mode array, `cycle(i)` advances beat i.
defineProps({ vol: Number, clicks: { type: Array, default: () => [] } })
defineEmits(['update:vol', 'cycle'])
</script>

<template>
  <div class="metset">
    <label class="mvol" title="Metronome volume">
      <input type="range" min="-40" max="24" step="1" :value="vol" @input="$emit('update:vol', Number($event.target.value))" />
      <span class="db">{{ vol }} dB</span>
    </label>
    <span class="beatrow" title="Click a beat: off → click → accent">
      <button v-for="(m, i) in clicks" :key="i" class="beat" :class="'m' + m"
        @click="$emit('cycle', i)" :title="['off', 'click', 'accent'][m]">{{ i + 1 }}</button>
    </span>
  </div>
</template>

<style scoped>
.metset { display: flex; align-items: center; gap: 14px; flex-wrap: wrap; color: var(--muted); font-size: 12px; }
.mvol { display: inline-flex; align-items: center; gap: 8px; }
.mvol input { width: 100px; }
/* fixed width: "-40 dB" vs "0 dB" must not reflow the bottom-anchored tempo menu */
.mvol .db { font-variant-numeric: tabular-nums; min-width: 6ch; text-align: right; }
.beatrow { display: flex; gap: 5px; flex-wrap: wrap; }
.beat {
  width: 28px; height: 28px; padding: 0; font-size: 12px; font-variant-numeric: tabular-nums;
  border: 1px solid var(--border); background: var(--bg); color: var(--muted); border-radius: 6px; cursor: pointer;
}
.beat.m0 { opacity: .4; }
.beat.m1 { color: var(--fg); border-color: var(--fg); }
.beat.m2 { color: var(--accent); border-color: var(--accent); font-weight: 700; }
</style>
