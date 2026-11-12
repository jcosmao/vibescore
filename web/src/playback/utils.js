// Pure helpers shared by the playback modules. No state, no Vue.

// Brickwall safety curve for the final WaveShaper: unity for small signals, a
// soft tanh knee above ±0.9, hard ceiling at ±~0.98. The knee sits above the
// level the shared limiter settles at (~0.86 with its make-up gain), or every
// loud passage would ride the knee and saturate. The shared limiter does the
// musical level control; this only catches transients that slip past it so the
// summed mix (MIDI + metronome + backing) can NEVER hard-clip the destination at
// ±1 — that hard clip is exactly the "saturé" distortion. No makeup gain (slope
// at 0 is 1), so it is transparent until something would otherwise overload.
export function makeSafetyCurve() {
  const n = 2048
  const curve = new Float32Array(n)
  const t = 0.9 // soft-knee threshold
  for (let i = 0; i < n; i++) {
    const x = (i / (n - 1)) * 2 - 1
    const a = Math.abs(x)
    curve[i] = a <= t ? x : Math.sign(x) * (t + (1 - t) * Math.tanh((a - t) / (1 - t)))
  }
  return curve
}

// parse "n/d" -> [num, den], defaulting to 4/4.
export function parseSig(s) {
  const p = String(s || '4/4').split('/').map(Number)
  return [p[0] > 0 ? p[0] : 4, p[1] > 0 ? p[1] : 4]
}

// metronome pulses per bar: compound meters (6/8, 9/8, 12/8, 6/16...) count the
// dotted beat (num/3), everything else counts the denominator unit.
export function sigPulses(s) {
  const [num, den] = parseSig(s)
  return den >= 8 && num > 3 && num % 3 === 0 ? num / 3 : num
}

export function fmtTime(t) {
  if (t == null) return '—'
  const m = Math.floor(t / 60)
  const s = Math.floor(t % 60)
  const d = Math.floor((t % 1) * 10)
  return `${m}:${String(s).padStart(2, '0')}.${d}`
}

// stable auto color per track, derived from its name (first = master)
export function colorFor(name) {
  let h = 0
  const s = name || ''
  for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0
  return `hsl(${h % 360} 60% 45%)`
}

// Short label for a font filename, for the "Font: Instrument" mixer labels.
export function shortFont(name) {
  const base = String(name || '').replace(/\.(sf2|sf3|dls)$/i, '')
  if (base.length <= 10) return base
  const words = base.split(/[\s_\-.]+/).filter(Boolean)
  if (words.length > 1) return words.map((w) => w[0].toUpperCase()).join('').slice(0, 4)
  return base.slice(0, 10)
}

// default stereo position: spread melodic instruments across the field.
export function autoPan(i, n) { return n <= 1 ? 0 : -0.6 + 1.2 * (i / (n - 1)) }

// Loudness makeup for an override stem: RMS over 300 ms windows, skip the
// near-silent ones (a vocal stem is mostly gaps), take the loud (90th pct)
// level and aim it at -15 dBFS. Clamped to [1, 6] — never attenuates (the
// volume slider does that); the shared brickwall catches any hot sum.
export function computeMakeup(buf) {
  const d = buf.getChannelData(0)
  const win = Math.max(1, Math.floor(buf.sampleRate * 0.3))
  const levels = []
  for (let a = 0; a + win <= d.length; a += win) {
    let sq = 0
    for (let i = a; i < a + win; i += 4) sq += d[i] * d[i] // stride 4: cheap + close enough
    const rms = Math.sqrt(sq / (win / 4))
    if (rms > 1e-4) levels.push(rms)
  }
  if (!levels.length) return 1
  levels.sort((x, y) => x - y)
  const loud = levels[Math.min(levels.length - 1, Math.floor(levels.length * 0.9))]
  const target = Math.pow(10, -15 / 20)
  return Math.min(6, Math.max(1, target / loud))
}

// g -> pedalboard per-channel insert chain (all knobs 0..100). Stages:
//   comp {on,amount,sustain}, drive/tube {on,drive,tone,level},
//   mod {on,type,rate,depth,mix}, eq {on,bass,mid,treble}, vol {on,level},
//   delay {on,time,fb,mix}, reverb {on,type,size,mix}
// String fields (mod.type, reverb.type, drive.model) carry through normPedal unchanged.
const PEDAL_DEFAULTS = {
  comp: { on: false, amount: 50, sustain: 40 },
  drive: { on: false, model: 'deluxe', drive: 50, tone: 60, level: 50 },
  tube: { on: false, drive: 50, tone: 60, level: 50 },
  mod: { on: false, type: 'chorus', rate: 40, depth: 50, mix: 35 },
  eq: { on: false, bass: 50, mid: 50, treble: 50 },
  vol: { on: false, level: 50 },
  delay: { on: false, time: 45, fb: 35, mix: 35 },
  reverb: { on: false, type: 'hall', size: 50, mix: 35 },
}
export function normPedal(cfg) {
  if (!cfg) return null
  const out = {}
  for (const k of Object.keys(PEDAL_DEFAULTS)) {
    out[k] = { ...PEDAL_DEFAULTS[k], ...(cfg[k] || {}), on: !!(cfg[k] && cfg[k].on) }
  }
  return out
}

export const SECTION_PALETTE = ['#e2555a', '#3b82f6', '#10b981', '#f59e0b', '#a855f7', '#06b6d4', '#ec4899', '#84cc16']

// Volume sliders. Every gain in the app (synth channel, stem, master) is a
// linear amplitude factor, so a linear slider spent its upper half within -6 dB.
// The slider position p maps to gain p^2 instead (audio taper, middle = -12 dB);
// stored gains are unchanged, only where they sit on the slider. VOL_POS_MAX2 is
// the slider end for a 0..2 gain range.
export const volPos = (g) => Math.sqrt(Math.max(0, g))
export const posVol = (p) => p * p
export const VOL_POS_MAX2 = Math.sqrt(2)
export const fmtDb = (g) => (g > 0.0005 ? Math.round(20 * Math.log10(g)) + ' dB' : 'off')
