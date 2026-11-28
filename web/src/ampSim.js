// Guitar-rig stages for the per-channel pedalboard: a Tube Screamer overdrive
// and an amp simulator (preamp + fixed tone stack + power stage + cabinet) with
// four voicings. Both are static Web Audio subgraphs exposing { input, output,
// nodes, set(cfg) }; midiPlayer wires them into the board.
//
// Saturation curves carry their gain INSIDE the curve: a WaveShaper clamps its
// input to [-1, 1], so boosting the signal ahead of it (the old approach) made
// every setting a hard clip at the domain edge. Here the input stays in range
// and the curve itself decides how hard it bends.
//
// The voicings are ear-tuned approximations of each amp's character (mid scoop,
// chime, mid hump, speaker roll-off), not circuit models.

import { lightAudio } from './device.js'

const CURVE_N = 4096

// symmetric soft clip, gain g: the TS's diode pair in the op-amp feedback loop
function softClip(g) {
  const c = new Float32Array(CURVE_N)
  const norm = Math.tanh(g)
  for (let i = 0; i < CURVE_N; i++) {
    const x = (i / (CURVE_N - 1)) * 2 - 1
    c[i] = Math.tanh(g * x) / norm
  }
  return c
}

// triode-like stage, gain g, grid bias b: biasing the tanh off-centre makes it
// asymmetric even at low levels (a real triode's second harmonic, the "warm"
// part), and the negative half still clips harder (1/asym) when pushed. The
// operating-point offset is subtracted so no DC leaves the stage.
function triode(g, b, asym) {
  const c = new Float32Array(CURVE_N)
  const f = (x) => {
    const u = g * (x + b)
    return u >= 0 ? Math.tanh(u) : Math.tanh(u * asym) / asym
  }
  const f0 = f(0)
  let peak = 0
  for (let i = 0; i < CURVE_N; i++) {
    const x = (i / (CURVE_N - 1)) * 2 - 1
    c[i] = f(x) - f0
    peak = Math.max(peak, Math.abs(c[i]))
  }
  for (let i = 0; i < CURVE_N; i++) c[i] /= peak
  return c
}

// RMS of a curve's output for a sine of peak `amp` (read through the curve the
// way a WaveShaper does), used for level compensation.
function curveRms(curve, amp) {
  let s = 0
  const n = 256
  for (let i = 0; i < n; i++) {
    const x = amp * Math.sin((2 * Math.PI * i) / n)
    const y = curve[Math.round(((x + 1) / 2) * (CURVE_N - 1))]
    s += y * y
  }
  return Math.sqrt(s / n)
}
const REF_AMP = 0.25 // typical channel peak level feeding a pedal
const REF_RMS = REF_AMP / Math.SQRT2

export const AMP_MODELS = {
  deluxe: {
    name: 'Fender Deluxe Reverb',
    gain: [1, 10], bias: 0.1, asym: 1.15, power: 1.4, inHp: 80,
    stack: [['lowshelf', 120, 0.7, 2], ['peaking', 500, 0.8, -6], ['highshelf', 2500, 0.7, 3]],
    cab: { hp: 80, lp: 5500, res: [[120, 1.2, 3], [2200, 1.5, 2]] }, // 1x12 open back
  },
  bluesjr: {
    name: 'Fender Blues Junior',
    gain: [1, 25], bias: 0.15, asym: 1.3, power: 2.5, inHp: 90,
    stack: [['lowshelf', 150, 0.7, 1], ['peaking', 800, 0.7, 2], ['highshelf', 3000, 0.7, 1]],
    cab: { hp: 90, lp: 5000, res: [[110, 1.2, 3], [1800, 1.2, 3]] }, // 1x12, small box
  },
  vox: {
    name: 'Vox AC30',
    gain: [1, 30], bias: 0.25, asym: 1.6, power: 3, inHp: 110,
    stack: [['lowshelf', 150, 0.7, -2], ['peaking', 1000, 0.8, -2], ['highshelf', 2800, 0.7, 5]],
    cab: { hp: 110, lp: 6500, res: [[100, 1.2, 2], [3000, 1.5, 4]] }, // 2x12 Alnico Blue chime
  },
  plexi: {
    name: 'Marshall Plexi',
    gain: [1.5, 50], bias: 0.12, asym: 1.25, power: 2, inHp: 90,
    stack: [['lowshelf', 100, 0.7, -1], ['peaking', 750, 0.7, 4], ['highshelf', 3200, 0.7, 2]],
    cab: { hp: 90, lp: 4800, res: [[100, 1.4, 4], [2000, 1.2, 3]] }, // 4x12 Greenback
  },
}
export const AMP_MODEL_IDS = Object.keys(AMP_MODELS)

const k01 = (v, d) => Math.max(0, Math.min(1, (v == null ? d : v) / 100))
// level knob in dB: 50 = unity, +/-12 dB at the ends, 0 = mute
export const levelGain = (v) => { const k = k01(v, 50); return k ? Math.pow(10, (k - 0.5) * 24 / 20) : 0 }

function biquad(ctx, type, f, q, g = 0) {
  const b = ctx.createBiquadFilter()
  b.type = type
  b.frequency.value = f
  b.Q.value = q
  b.gain.value = g
  return b
}
function chain(nodes) {
  for (let i = 0; i + 1 < nodes.length; i++) nodes[i].connect(nodes[i + 1])
}

// Oversampling of the saturating WaveShapers. 4x cost noticeably more on the
// audio thread (one board per channel), for little audible gain over 2x; a phone
// skips it entirely. The TS's clean and clipped paths MUST use the same setting
// (see createTubeScreamer).
const OVERSAMPLE = lightAudio ? 'none' : '2x'

// Tube Screamer: the clean signal plus a clipped branch that only sees what is
// above ~720 Hz (the TS's gain-leg high-pass), so the lows stay clean and tight
// and the distortion sits in the mids. Knobs: drive, tone (low-pass), level.
export function createTubeScreamer(ctx) {
  const input = ctx.createGain()
  // The clean path runs through an identity WaveShaper with the SAME
  // oversampling as the clipper: oversampling delays the signal, and a clean
  // path without that delay cancels the clipped one around 600-700 Hz.
  const clean = ctx.createWaveShaper()
  clean.curve = new Float32Array([-1, 1])
  clean.oversample = OVERSAMPLE
  // 1st-order 720 Hz high-pass (the TS's RC gain leg). A 2nd-order biquad
  // turns the phase ~150 degrees under the corner, and the clipped branch then
  // cancels the clean one on low notes.
  const k = Math.tan((Math.PI * 720) / ctx.sampleRate)
  const hp = ctx.createIIRFilter([1 / (1 + k), -1 / (1 + k)], [1, (k - 1) / (k + 1)])
  const clip = ctx.createWaveShaper()
  clip.oversample = OVERSAMPLE
  const clipAmt = ctx.createGain()
  const sum = ctx.createGain()
  const tone = biquad(ctx, 'lowpass', 3000, 0.5)
  const output = ctx.createGain()
  const cleanAmt = ctx.createGain()
  chain([input, clean, cleanAmt, sum])
  chain([input, hp, clip, clipAmt, sum])
  chain([sum, tone, output])
  let lastG = -1
  return {
    input, output,
    nodes: [input, clean, cleanAmt, hp, clip, clipAmt, sum, tone, output],
    set(c) {
      const d = k01(c.drive, 50)
      const g = 2 + d * d * 60
      if (g !== lastG) { clip.curve = softClip(g); lastG = g }
      clipAmt.gain.value = 0.6 // diode clip level against the unity clean path
      tone.frequency.value = 700 * Math.pow(9, k01(c.tone, 60)) // 700 Hz .. 6.3 kHz
      // fixed makeup: the clipped branch's share depends on the note's pitch
      // (only what's above 720 Hz is clipped), so no single compensation fits;
      // at level 50 a lightly driven note sits near the dry loudness, driven
      // mids a few dB over (the TS as a mid boost)
      output.gain.value = levelGain(c.level) * 0.4
    },
  }
}

// Amp: input voicing -> preamp triode -> DC block -> the model's tone stack ->
// power stage -> Tone (treble shelf) -> cabinet (resonances + speaker roll-off).
// Knobs: model, gain, tone, level.
export function createAmp(ctx) {
  const input = ctx.createGain()
  const inHp = biquad(ctx, 'highpass', 90, 0.7)
  const pre = ctx.createWaveShaper()
  pre.oversample = OVERSAMPLE
  const dc = biquad(ctx, 'highpass', 20, 0.7)
  const stack = [0, 1, 2].map(() => biquad(ctx, 'peaking', 1000, 0.7))
  const powerIn = ctx.createGain() // pad: the power stage only bites when the preamp is hot
  const power = ctx.createWaveShaper()
  power.oversample = OVERSAMPLE
  const tone = biquad(ctx, 'highshelf', 2500, 0.7)
  const cabHp = biquad(ctx, 'highpass', 90, 0.7)
  const cabRes = [0, 1].map(() => biquad(ctx, 'peaking', 1000, 1))
  const cabLp = [0, 1].map(() => biquad(ctx, 'lowpass', 5000, 0.7))
  const output = ctx.createGain()
  chain([input, inHp, pre, dc, ...stack, powerIn, power, tone, cabHp, ...cabRes, ...cabLp, output])
  let lastKey = ''
  return {
    input, output,
    nodes: [input, inHp, pre, dc, ...stack, powerIn, power, tone, cabHp, ...cabRes, ...cabLp, output],
    set(c) {
      const m = AMP_MODELS[c.model] || AMP_MODELS.deluxe
      const gk = k01(c.drive, 50)
      const g = m.gain[0] * Math.pow(m.gain[1] / m.gain[0], gk)
      const key = (c.model || 'deluxe') + '|' + g
      if (key !== lastKey) {
        // bias fades as gain rises: heavy clipping of a biased stage turns into
        // half-wave rectification (octave-fuzz H2); pushed amps are odd-rich
        pre.curve = triode(g, m.bias * Math.min(1, 3 / g), m.asym)
        power.curve = triode(m.power, 0.05, 1.1)
        lastKey = key
      }
      inHp.frequency.value = m.inHp
      m.stack.forEach(([type, f, q, gain], i) => {
        stack[i].type = type; stack[i].frequency.value = f; stack[i].Q.value = q; stack[i].gain.value = gain
      })
      tone.gain.value = -12 + k01(c.tone, 60) * 18 // -12 .. +6 dB treble; 60 ~ flat
      cabHp.frequency.value = m.cab.hp
      m.cab.res.forEach(([f, q, gain], i) => { cabRes[i].frequency.value = f; cabRes[i].Q.value = q; cabRes[i].gain.value = gain })
      for (const lp of cabLp) lp.frequency.value = m.cab.lp
      powerIn.gain.value = 0.35
      // level: undo the curves' loudness change (the cab's roll-off is left in,
      // it's part of the sound) so level 50 stays near the dry loudness
      const stage1 = curveRms(pre.curve, REF_AMP)
      const stage2 = curveRms(power.curve, Math.min(1, stage1 * Math.SQRT2 * 0.35))
      output.gain.value = levelGain(c.level) * (REF_RMS / Math.max(1e-3, stage2))
    },
  }
}
