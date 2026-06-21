<script setup>
// SPIKE page (/midi): pick a .sf2 (e.g. MuseScore_General.sf2) + a .mid, hear
// it played by spessasynth (real SF2 synth). Validates browser playback quality
// before integrating MIDI as a backing source in the song view.
import { ref } from 'vue'
import { createMidiPlayer } from '../midiPlayer.js'

const status = ref('Pick a .sf2 and a .mid (any order)')
const errText = ref('')
const loading = ref(false)
const playing = ref(false)
const loop = ref(true)
let sf2Buf = null
let midiBuf = null
let player = null
let ctx = null

async function onSf2(ev) {
  const f = ev.target.files[0]; if (!f) return
  sf2Buf = await f.arrayBuffer()
  status.value = `SF2 loaded (${(sf2Buf.byteLength / 1e6).toFixed(0)} MB). ${midiBuf ? 'Building…' : 'Now pick a .mid'}`
  if (midiBuf) build()
}
async function onMidi(ev) {
  const f = ev.target.files[0]; if (!f) return
  midiBuf = await f.arrayBuffer()
  status.value = `MIDI loaded. ${sf2Buf ? 'Building…' : 'Now pick a .sf2'}`
  if (sf2Buf) build()
}

async function build() {
  if (player) { player.destroy(); player = null; playing.value = false }
  loading.value = true; errText.value = ''
  try {
    ctx = ctx || new (window.AudioContext || window.webkitAudioContext)()
    await ctx.resume()
    player = await createMidiPlayer(midiBuf, sf2Buf, ctx)
    player.setLoop(loop.value)
    status.value = `Ready — ${player.duration.toFixed(0)}s. Press Play.`
  } catch (e) {
    console.error(e); status.value = 'Build failed'; errText.value = String(e?.stack || e)
  } finally { loading.value = false }
}

function play() { if (player) { player.play(); playing.value = true } }
function stop() { if (player) { player.stop(); playing.value = false } }
function onLoop() { if (player) player.setLoop(loop.value) }
</script>

<template>
  <div class="midi-test">
    <h2>MIDI + SF2 spike (spessasynth)</h2>
    <p class="muted">{{ status }}</p>
    <pre v-if="errText" class="err">{{ errText }}</pre>
    <div class="row">
      <label>SF2 <input type="file" accept=".sf2,.sf3" @change="onSf2" /></label>
      <label>MIDI <input type="file" accept=".mid,.midi,audio/midi" @change="onMidi" :disabled="loading" /></label>
      <button @click="play" :disabled="!player || loading">▶ Play</button>
      <button @click="stop" :disabled="!playing">⏸ Stop</button>
      <label><input type="checkbox" v-model="loop" @change="onLoop" /> Loop</label>
    </div>
  </div>
</template>

<style scoped>
.midi-test { max-width: 720px; }
h2 { color: var(--accent); }
.err { color: #e2555a; background: var(--card); border: 1px solid var(--border); padding: 8px; white-space: pre-wrap; font-size: 12px; }
.row { display: flex; gap: 14px; align-items: center; flex-wrap: wrap; margin: 14px 0; }
.row button { padding: 6px 12px; }
</style>
