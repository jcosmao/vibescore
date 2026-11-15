<script setup>
// Compact tempo stepper: [−] bpm [+] (↺). v-model:tempo; `base` shows the reset
// button (hidden at base). Clamps to [min, max]. The Tap button emits `tap`
// with the tapped bpm once the taps stop: applying it on every tap would
// restart the backing stems (speed change) under the user's own tapping.
import { ref } from 'vue'

const props = defineProps({
  tempo: Number,
  base: Number,
  min: { type: Number, default: 20 },
  max: { type: Number, default: 300 },
})
const emit = defineEmits(['update:tempo', 'tap'])
function set(v) { emit('update:tempo', Math.max(props.min, Math.min(props.max, Math.round(v) || props.min))) }

const tapBpm = ref(0)
let taps = []
let applyTimer = null
function tap() {
  const now = performance.now()
  if (taps.length && now - taps[taps.length - 1] > 2000) taps = []
  taps.push(now)
  if (taps.length > 8) taps.shift()
  clearTimeout(applyTimer)
  if (taps.length < 2) return
  const bpm = 60000 * (taps.length - 1) / (now - taps[0])
  tapBpm.value = Math.round(bpm)
  applyTimer = setTimeout(() => { emit('tap', bpm); tapBpm.value = 0; taps = [] }, 1500)
}
</script>

<template>
  <span class="tempo" title="Tempo (bpm)">
    <button class="tstep" @click="set((tempo || 0) - 1)">−</button>
    <input type="number" :min="min" :max="max" :value="tempo" @input="set(Number($event.target.value))" />
    <button class="tstep" @click="set((tempo || 0) + 1)">+</button>
    <button class="ttap" @pointerdown.prevent="tap" title="Tap the beat; applied when you stop tapping">{{ tapBpm ? tapBpm : 'Tap' }}</button>
    <button class="treset" v-if="base != null && tempo !== base" @click="emit('update:tempo', base)" :title="`Reset to ${base} bpm`">↺</button>
  </span>
</template>

<style scoped>
.tempo { display: inline-flex; align-items: center; gap: 4px; color: var(--fg); }
.tempo input {
  width: 46px; text-align: center; background: var(--bg); color: var(--fg);
  border: 1px solid var(--border); border-radius: 6px; padding: 3px 4px;
  font-variant-numeric: tabular-nums; -moz-appearance: textfield;
}
.tempo input::-webkit-outer-spin-button,
.tempo input::-webkit-inner-spin-button { -webkit-appearance: none; margin: 0; }
.tempo .tstep {
  width: 24px; height: 24px; padding: 0; border-radius: 6px;
  border: 1px solid var(--border); background: var(--bg); color: var(--fg);
  font-size: 16px; line-height: 1; cursor: pointer;
}
.tempo .tstep:hover { background: var(--border); }
.tempo .ttap {
  min-width: 40px; height: 24px; padding: 0 6px; border-radius: 6px;
  border: 1px solid var(--border); background: var(--bg); color: var(--fg);
  font-size: 12px; font-variant-numeric: tabular-nums; cursor: pointer;
}
.tempo .ttap:hover { background: var(--border); }
.tempo .treset { background: transparent; border: none; color: var(--muted); cursor: pointer; padding: 2px; font-size: 14px; }
.tempo .treset:hover { color: var(--fg); }
</style>
