<script setup>
// The per-channel FX pedalboard (comp -> TS -> amp -> mod -> eq -> vol ->
// delay + reverb), extracted from the song sheet's MIDI mixer so the /create
// mixer shows the EXACT same board. Pure UI: `cfg` is the pedal config object
// (see PEDAL_DEF), every knob/toggle emits patch(stage, part) and the owner
// pushes the merged config to its player (setChannelPedal / setMidiPedal).
import Knob from './Knob.vue'
import { AMP_MODELS, AMP_MODEL_IDS } from '../ampSim.js'

defineProps({ cfg: { type: Object, required: true } })
const emit = defineEmits(['patch'])
function patch(stage, part) { emit('patch', stage, part) }
</script>

<template>
  <div class="fxpedals">
    <span class="fxpedal p-comp" :class="{ on: cfg.comp.on }">
      <button class="fxhead" @click="patch('comp', { on: !cfg.comp.on })" title="Compressor / sustainer">Comp</button>
      <span class="fxknobs">
        <span class="fxk"><Knob :model-value="cfg.comp.amount" @update:model-value="patch('comp', { amount: $event })"
          :min="0" :max="100" :default="50" color="var(--deg-3)" title="Comp — squash amount" /><b>Comp</b></span>
        <span class="fxk"><Knob :model-value="cfg.comp.sustain" @update:model-value="patch('comp', { sustain: $event })"
          :min="0" :max="100" :default="40" color="var(--deg-6)" title="Sustain — longer tail + lift" /><b>Sust</b></span>
      </span>
    </span>
    <span class="fxpedal p-tube" :class="{ on: cfg.tube.on }">
      <button class="fxhead" @click="patch('tube', { on: !cfg.tube.on })" title="Tube Screamer — mid-hump overdrive, lows stay clean">TS</button>
      <span class="fxknobs">
        <span class="fxk"><Knob :model-value="cfg.tube.drive" @update:model-value="patch('tube', { drive: $event })"
          :min="0" :max="100" :default="50" color="var(--deg-0)" title="Drive — overdrive amount" /><b>Drive</b></span>
        <span class="fxk"><Knob :model-value="cfg.tube.tone" @update:model-value="patch('tube', { tone: $event })"
          :min="0" :max="100" :default="60" color="var(--deg-2)" title="Tone — lowpass (left = darker)" /><b>Tone</b></span>
        <span class="fxk"><Knob :model-value="cfg.tube.level" @update:model-value="patch('tube', { level: $event })"
          :min="0" :max="100" :default="50" color="var(--deg-1)" title="Level — output volume (50 = unity)" /><b>Level</b></span>
      </span>
    </span>
    <span class="fxpedal p-drive" :class="{ on: cfg.drive.on }">
      <button class="fxhead" @click="patch('drive', { on: !cfg.drive.on })" title="Amp — preamp gain, tone stack and cabinet of the chosen amp">Amp</button>
      <select class="fxtsel" :value="cfg.drive.model || 'deluxe'" @change="patch('drive', { model: $event.target.value })" title="Amp model">
        <option v-for="id in AMP_MODEL_IDS" :key="id" :value="id">{{ AMP_MODELS[id].name }}</option>
      </select>
      <span class="fxknobs">
        <span class="fxk"><Knob :model-value="cfg.drive.drive" @update:model-value="patch('drive', { drive: $event })"
          :min="0" :max="100" :default="50" color="var(--deg-4)" title="Gain — preamp gain (clean to breakup)" /><b>Gain</b></span>
        <span class="fxk"><Knob :model-value="cfg.drive.tone" @update:model-value="patch('drive', { tone: $event })"
          :min="0" :max="100" :default="60" color="var(--deg-2)" title="Tone — treble (left = darker)" /><b>Tone</b></span>
        <span class="fxk"><Knob :model-value="cfg.drive.level" @update:model-value="patch('drive', { level: $event })"
          :min="0" :max="100" :default="50" color="var(--deg-1)" title="Level — output volume (50 = unity)" /><b>Level</b></span>
      </span>
    </span>
    <span class="fxpedal p-mod" :class="{ on: cfg.mod.on }">
      <button class="fxhead" @click="patch('mod', { on: !cfg.mod.on })" title="Modulation — chorus / tremolo / phaser">Mod</button>
      <select class="fxtsel" :value="cfg.mod.type" @change="patch('mod', { type: $event.target.value })" title="Modulation type">
        <option value="chorus">Chorus</option>
        <option value="tremolo">Tremolo</option>
        <option value="phaser">Phaser</option>
      </select>
      <span class="fxknobs">
        <span class="fxk"><Knob :model-value="cfg.mod.rate" @update:model-value="patch('mod', { rate: $event })"
          :min="0" :max="100" :default="40" color="var(--deg-5)" title="Rate — LFO speed 0.1 .. 8 Hz" /><b>Rate</b></span>
        <span class="fxk"><Knob :model-value="cfg.mod.depth" @update:model-value="patch('mod', { depth: $event })"
          :min="0" :max="100" :default="50" color="var(--deg-4)" title="Depth — modulation amount" /><b>Depth</b></span>
        <span class="fxk"><Knob :model-value="cfg.mod.mix" @update:model-value="patch('mod', { mix: $event })"
          :min="0" :max="100" :default="35" color="var(--deg-1)" title="Mix — wet level" /><b>Mix</b></span>
      </span>
    </span>
    <span class="fxpedal p-eq" :class="{ on: cfg.eq.on }">
      <button class="fxhead" @click="patch('eq', { on: !cfg.eq.on })" title="3-band EQ — bass / mid / treble">EQ</button>
      <span class="fxknobs">
        <span class="fxk"><Knob :model-value="cfg.eq.bass" @update:model-value="patch('eq', { bass: $event })"
          :min="0" :max="100" :default="50" color="var(--deg-0)" title="Bass — low shelf ±15 dB (50 = flat)" /><b>Bass</b></span>
        <span class="fxk"><Knob :model-value="cfg.eq.mid" @update:model-value="patch('eq', { mid: $event })"
          :min="0" :max="100" :default="50" color="var(--deg-2)" title="Mid — 1 kHz peak ±15 dB (50 = flat)" /><b>Mid</b></span>
        <span class="fxk"><Knob :model-value="cfg.eq.treble" @update:model-value="patch('eq', { treble: $event })"
          :min="0" :max="100" :default="50" color="var(--deg-3)" title="Treble — high shelf ±15 dB (50 = flat)" /><b>Treble</b></span>
      </span>
    </span>
    <span class="fxpedal p-vol" :class="{ on: cfg.vol.on }">
      <button class="fxhead" @click="patch('vol', { on: !cfg.vol.on })" title="Volume pedal — the deliberate boost">Vol</button>
      <span class="fxknobs">
        <span class="fxk"><Knob :model-value="cfg.vol.level" @update:model-value="patch('vol', { level: $event })"
          :min="0" :max="100" :default="50" color="var(--deg-3)" title="Volume — 50 = unity, up to 2x" /><b>Level</b></span>
      </span>
    </span>
    <span class="fxpedal p-delay" :class="{ on: cfg.delay.on }">
      <button class="fxhead" @click="patch('delay', { on: !cfg.delay.on })" title="Feedback echo">Delay</button>
      <span class="fxknobs">
        <span class="fxk"><Knob :model-value="cfg.delay.time" @update:model-value="patch('delay', { time: $event })"
          :min="0" :max="100" :default="45" color="var(--deg-5)" title="Time — 60 ms .. 800 ms" /><b>Time</b></span>
        <span class="fxk"><Knob :model-value="cfg.delay.fb" @update:model-value="patch('delay', { fb: $event })"
          :min="0" :max="100" :default="35" color="var(--deg-0)" title="Feedback — repeats" /><b>FB</b></span>
        <span class="fxk"><Knob :model-value="cfg.delay.mix" @update:model-value="patch('delay', { mix: $event })"
          :min="0" :max="100" :default="35" color="var(--deg-1)" title="Mix — echo level" /><b>Mix</b></span>
      </span>
    </span>
    <span class="fxpedal p-reverb" :class="{ on: cfg.reverb.on }">
      <button class="fxhead" @click="patch('reverb', { on: !cfg.reverb.on })" title="Convolution reverb">Reverb</button>
      <select class="fxtsel" :value="cfg.reverb.type" @change="patch('reverb', { type: $event.target.value })" title="Reverb type">
        <option value="hall">Hall</option>
        <option value="plate">Plate</option>
        <option value="spring">Spring</option>
      </select>
      <span class="fxknobs">
        <span class="fxk"><Knob :model-value="cfg.reverb.size" @update:model-value="patch('reverb', { size: $event })"
          :min="0" :max="100" :default="50" color="var(--deg-2)" title="Size — room 0.4 s .. hall 4 s" /><b>Size</b></span>
        <span class="fxk"><Knob :model-value="cfg.reverb.mix" @update:model-value="patch('reverb', { mix: $event })"
          :min="0" :max="100" :default="35" color="var(--deg-6)" title="Mix — wet level" /><b>Mix</b></span>
      </span>
    </span>
  </div>
</template>

<script>
// Default pedal config — one source of truth for every consumer (song sheet
// rows, create overlay strips). Deep-copied by callers before mutation.
export const PEDAL_DEF = {
  comp: { on: false, amount: 50, sustain: 40 },
  drive: { on: false, model: 'deluxe', drive: 50, tone: 60, level: 50 },
  tube: { on: false, drive: 50, tone: 60, level: 50 },
  mod: { on: false, type: 'chorus', rate: 40, depth: 50, mix: 35 },
  eq: { on: false, bass: 50, mid: 50, treble: 50 },
  vol: { on: false, level: 50 },
  delay: { on: false, time: 45, fb: 35, mix: 35 },
  reverb: { on: false, type: 'hall', size: 50, mix: 35 },
}
</script>

<style scoped>
/* pedal cards in signal-chain order: header toggle on top, knobs below —
   identical look to the song mixer's board (the rules moved here with the markup) */
.fxpedals { display: flex; align-items: stretch; gap: 8px; flex-wrap: wrap; }
/* every pedal has its own stompbox colour (--pc), away from the app's yellow accent */
.p-comp { --pc: #3f7fd0; }
.p-tube { --pc: #2f9e5b; }
.p-drive { --pc: #9a6b45; }
.p-mod { --pc: #8a5cd0; }
.p-eq { --pc: #6b7a8f; }
.p-vol { --pc: #d0567f; }
.p-delay { --pc: #1f9ea5; }
.p-reverb { --pc: #c4553a; }
.fxpedal { display: inline-flex; flex-direction: column; align-items: stretch; gap: 6px;
  padding: 6px 8px 5px; min-width: 74px; flex: 0 0 auto;
  border: 1px solid var(--border); border-radius: 8px; opacity: 0.55; background: var(--card); }
.fxpedal.on { opacity: 1; border-color: color-mix(in srgb, var(--pc) 60%, var(--border));
  background: color-mix(in srgb, var(--pc) 10%, var(--card)); }
.fxhead { border: none; border-radius: 6px; padding: 2px 8px; cursor: pointer;
  font-size: 11px; font-weight: 700; letter-spacing: .3px; text-align: center;
  background: color-mix(in srgb, var(--pc) 22%, transparent); color: var(--muted); }
.fxpedal.on .fxhead { background: var(--pc); color: #fff; }
.fxtsel { background: var(--bg); color: var(--fg); border: 1px solid var(--border);
  border-radius: 6px; padding: 1px 3px; font-size: 10px; text-align: center; }
.fxknobs { display: flex; justify-content: center; gap: 10px; }
.fxk { display: inline-flex; flex-direction: column; align-items: center; gap: 2px; }
.fxk b { font-size: 10px; color: var(--muted); font-weight: 600; }
</style>
