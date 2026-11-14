<script setup>
// A small rotary knob. Drag vertically to change the value; double-click resets
// to `default`. v-model bound. Used for the per-track MIDI filter/reverb/chorus.
const props = defineProps({
  modelValue: { type: Number, default: 0 },
  min: { type: Number, default: 0 },
  max: { type: Number, default: 127 },
  default: { type: Number, default: null },
  size: { type: Number, default: 26 },
  color: { type: String, default: 'var(--accent)' },
  title: { type: String, default: '' },
})
const emit = defineEmits(['update:modelValue'])
let startY = 0
let startVal = 0
let dragging = false
const frac = () => (props.modelValue - props.min) / ((props.max - props.min) || 1)
const angle = () => -135 + Math.max(0, Math.min(1, frac())) * 270
function onDown(e) {
  dragging = true
  startY = e.clientY
  startVal = props.modelValue
  e.target.setPointerCapture(e.pointerId)
  e.preventDefault()
}
function onMove(e) {
  if (!dragging) return
  const span = props.max - props.min
  let v = startVal + ((startY - e.clientY) / 150) * span
  v = Math.max(props.min, Math.min(props.max, v))
  emit('update:modelValue', v)
}
function onUp() { dragging = false }
function onDbl() { if (props.default != null) emit('update:modelValue', props.default) }
</script>

<template>
  <span class="knob" :style="{ width: size + 'px', height: size + 'px' }" :title="title"
    @pointerdown="onDown" @pointermove="onMove" @pointerup="onUp" @pointercancel="onUp" @dblclick="onDbl">
    <svg aria-hidden="true" :viewBox="`0 0 ${size} ${size}`">
      <circle :cx="size / 2" :cy="size / 2" :r="size / 2 - 2" fill="var(--bg)" stroke="var(--border)" />
      <line :x1="size / 2" :y1="size / 2" :x2="size / 2" :y2="3.5" :stroke="color" stroke-width="2"
        stroke-linecap="round" :transform="`rotate(${angle()} ${size / 2} ${size / 2})`" />
    </svg>
  </span>
</template>

<style scoped>
.knob { display: inline-block; cursor: ns-resize; touch-action: none; user-select: none; }
.knob svg { display: block; width: 100%; height: 100%; }
</style>
