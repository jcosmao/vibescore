<script setup>
// Compact tempo stepper: [−] bpm [+] (↺). v-model:tempo; `base` shows the reset
// button (hidden at base). Clamps to [min, max].
const props = defineProps({
  tempo: Number,
  base: Number,
  min: { type: Number, default: 20 },
  max: { type: Number, default: 300 },
})
const emit = defineEmits(['update:tempo'])
function set(v) { emit('update:tempo', Math.max(props.min, Math.min(props.max, Math.round(v) || props.min))) }
</script>

<template>
  <span class="tempo" title="Tempo (bpm)">
    <button class="tstep" @click="set((tempo || 0) - 1)">−</button>
    <input type="number" :min="min" :max="max" :value="tempo" @input="set(Number($event.target.value))" />
    <button class="tstep" @click="set((tempo || 0) + 1)">+</button>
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
.tempo .treset { background: transparent; border: none; color: var(--muted); cursor: pointer; padding: 2px; font-size: 14px; }
.tempo .treset:hover { color: var(--fg); }
</style>
