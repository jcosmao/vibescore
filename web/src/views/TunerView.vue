<script setup>
// Guitar tuner: reference tones (click a string to hear its pitch) + a mic-based
// chromatic tuner (autocorrelation pitch detection, note + cents needle).
import { ref, onUnmounted } from 'vue'

const NOTE_NAMES = ['C', 'C#', 'D', 'D#', 'E', 'F', 'F#', 'G', 'G#', 'A', 'A#', 'B']
// standard tuning, low -> high
const STRINGS = [
  { name: 'E2', freq: 82.41 }, { name: 'A2', freq: 110.0 }, { name: 'D3', freq: 146.83 },
  { name: 'G3', freq: 196.0 }, { name: 'B3', freq: 246.94 }, { name: 'E4', freq: 329.63 },
]

let ctx = null
function audio() { if (!ctx) ctx = new (window.AudioContext || window.webkitAudioContext)(); return ctx }

// --- reference tones --------------------------------------------------------
const playing = ref(null) // string name currently sounding
let osc = null
let oscGain = null
function stopTone() {
  if (osc) { try { osc.stop() } catch { /* ignore */ } osc.disconnect() ; osc = null }
  if (oscGain) { oscGain.disconnect(); oscGain = null }
  playing.value = null
}
function toggleTone(s) {
  if (playing.value === s.name) { stopTone(); return }
  stopTone()
  const c = audio()
  c.resume()
  osc = c.createOscillator()
  osc.type = 'triangle'
  osc.frequency.value = s.freq
  oscGain = c.createGain()
  oscGain.gain.value = 0.18
  osc.connect(oscGain).connect(c.destination)
  osc.start()
  playing.value = s.name
}

// --- mic tuner --------------------------------------------------------------
const listening = ref(false)
const micErr = ref('')
const note = ref('')        // detected note name + octave
const cents = ref(0)        // -50..+50
const freq = ref(0)
let stream = null
let analyser = null
let buf = null
let raf = null

async function startMic() {
  micErr.value = ''
  try {
    stream = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: false, noiseSuppression: false, autoGainControl: false } })
  } catch (e) { micErr.value = 'Microphone access denied'; return }
  const c = audio()
  await c.resume()
  const src = c.createMediaStreamSource(stream)
  analyser = c.createAnalyser()
  analyser.fftSize = 2048
  buf = new Float32Array(analyser.fftSize)
  src.connect(analyser)
  listening.value = true
  loop()
}
function stopMic() {
  listening.value = false
  if (raf) { cancelAnimationFrame(raf); raf = null }
  if (stream) { stream.getTracks().forEach((t) => t.stop()); stream = null }
  analyser = null
  note.value = ''; freq.value = 0; cents.value = 0
}
let lastDetect = 0
function loop() {
  if (!listening.value || !analyser) return
  const now = performance.now()
  if (now - lastDetect > 60) { // throttle the (O(n^2)) detection
    lastDetect = now
    analyser.getFloatTimeDomainData(buf)
    const f = autoCorrelate(buf, audio().sampleRate)
    if (f > 0) {
      freq.value = f
      const n = 12 * Math.log2(f / 440) + 69
      const nearest = Math.round(n)
      cents.value = Math.max(-50, Math.min(50, Math.round((n - nearest) * 100)))
      note.value = NOTE_NAMES[((nearest % 12) + 12) % 12] + (Math.floor(nearest / 12) - 1)
    }
  }
  raf = requestAnimationFrame(loop)
}

// classic ACF2+ autocorrelation pitch detector; returns Hz or -1 when unclear.
function autoCorrelate(b, rate) {
  let size = b.length
  let rms = 0
  for (let i = 0; i < size; i++) rms += b[i] * b[i]
  rms = Math.sqrt(rms / size)
  if (rms < 0.01) return -1 // too quiet
  let r1 = 0
  let r2 = size - 1
  const thres = 0.2
  for (let i = 0; i < size / 2; i++) if (Math.abs(b[i]) < thres) { r1 = i; break }
  for (let i = 1; i < size / 2; i++) if (Math.abs(b[size - i]) < thres) { r2 = size - i; break }
  const s = b.subarray(r1, r2)
  size = s.length
  const c = new Float32Array(size)
  for (let i = 0; i < size; i++) for (let j = 0; j < size - i; j++) c[i] += s[j] * s[j + i]
  let d = 0
  while (d < size - 1 && c[d] > c[d + 1]) d++
  let maxval = -1
  let maxpos = -1
  for (let i = d; i < size; i++) if (c[i] > maxval) { maxval = c[i]; maxpos = i }
  let t0 = maxpos
  if (t0 > 0 && t0 < size - 1) {
    const x1 = c[t0 - 1]; const x2 = c[t0]; const x3 = c[t0 + 1]
    const a = (x1 + x3 - 2 * x2) / 2
    const bb = (x3 - x1) / 2
    if (a) t0 -= bb / (2 * a)
  }
  return t0 > 0 ? rate / t0 : -1
}

onUnmounted(() => { stopTone(); stopMic(); if (ctx) { ctx.close().catch(() => {}); ctx = null } })
</script>

<template>
  <div class="tuner">
    <h2>Guitar tuner</h2>

    <section>
      <h3>Reference tones</h3>
      <p class="muted small">Click a string to hear its pitch (standard tuning).</p>
      <div class="strings">
        <button v-for="s in STRINGS" :key="s.name" class="str" :class="{ on: playing === s.name }" @click="toggleTone(s)">
          {{ s.name }}
        </button>
      </div>
    </section>

    <section>
      <h3>Microphone tuner</h3>
      <p class="muted small">Pluck a string; the needle shows how far off you are.</p>
      <div class="row">
        <button class="btn" @click="listening ? stopMic() : startMic()">{{ listening ? 'Stop' : 'Start' }}</button>
        <span class="micerr" v-if="micErr">{{ micErr }}</span>
      </div>

      <div class="gauge" v-if="listening">
        <div class="bignote">{{ note || '—' }}</div>
        <div class="meter">
          <span class="ticks"><i v-for="t in 11" :key="t" :class="{ mid: t === 6 }"></i></span>
          <span class="needle" :style="{ left: (50 + cents) + '%' }" :class="{ ok: Math.abs(cents) <= 4 }"></span>
        </div>
        <div class="readout muted">
          <span :class="{ flat: cents < -4 }">♭</span>
          <span>{{ freq ? freq.toFixed(1) + ' Hz' : '' }} <b v-if="note">{{ cents > 0 ? '+' + cents : cents }}¢</b></span>
          <span :class="{ sharp: cents > 4 }">♯</span>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.tuner { max-width: 560px; margin: 0 auto; padding: 16px; }
.tuner h2 { margin: 0 0 16px; }
.tuner section { margin: 0 0 28px; }
.tuner h3 { margin: 0 0 4px; }
.tuner .row { display: flex; gap: 10px; align-items: center; margin-top: 8px; }
.tuner .btn { padding: 6px 16px; border: 1px solid var(--border); background: var(--bg); color: var(--fg); border-radius: 7px; cursor: pointer; }
.tuner .btn:hover { background: var(--border); }
.micerr { color: #e2555a; font-size: 13px; }

.strings { display: flex; gap: 8px; flex-wrap: wrap; margin-top: 8px; }
.str { width: 52px; height: 52px; border-radius: 50%; border: 1px solid var(--border); background: var(--bg); color: var(--fg); font-weight: 700; cursor: pointer; }
.str:hover { background: var(--border); }
.str.on { background: var(--accent); color: #1a1a1a; border-color: var(--accent); }

.gauge { margin-top: 16px; text-align: center; }
.bignote { font-size: 56px; font-weight: 700; line-height: 1; }
.meter { position: relative; height: 40px; margin: 14px 0 6px; border: 1px solid var(--border); border-radius: 8px; background: var(--bg); overflow: hidden; }
.meter .ticks { position: absolute; inset: 0; display: flex; justify-content: space-between; padding: 0 8px; align-items: center; }
.meter .ticks i { width: 1px; height: 12px; background: var(--border); }
.meter .ticks i.mid { height: 28px; width: 2px; background: var(--muted); }
.meter .needle { position: absolute; top: 4px; bottom: 4px; width: 3px; margin-left: -1.5px; background: var(--accent); border-radius: 2px; transition: left .08s linear; }
.meter .needle.ok { background: var(--deg-1); box-shadow: 0 0 8px var(--deg-1); }
.readout { display: flex; justify-content: space-between; align-items: center; font-variant-numeric: tabular-nums; }
.readout .flat, .readout .sharp { color: var(--accent); font-weight: 700; }
</style>
