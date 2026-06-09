// Tempo playback via Tone.js: a metronome (accented downbeat), a warm synth bass
// on the chord of each bar held the whole bar, and a per-bar callback for
// autoscroll / highlight. Tone handles the AudioContext start reliably.

import * as Tone from 'tone'
import { noteSemitone, chordRoot } from './music.js'

function midiFreq(midi) {
  return 440 * Math.pow(2, (midi - 69) / 12)
}
function rootFreq(chordName, octave) {
  const root = chordRoot(chordName)
  if (!root) return null
  const pc = noteSemitone(root)
  if (pc === null) return null
  return midiFreq((octave + 1) * 12 + pc) // octave 2 -> C2..B2
}

// previewSynth plays a short Cmaj arpeggio with the given synth params so a
// preset can be auditioned without starting the whole song.
export async function previewSynth(o) {
  await Tone.start()
  const out = new Tone.Limiter(-3).toDestination()
  const verb = new Tone.Reverb({ decay: 4, wet: o.wet }).connect(out)
  const filt = new Tone.Filter({ type: 'lowpass', frequency: o.cutoff, rolloff: -24, Q: o.filterQ }).connect(verb)
  const ctor = o.engine === 'FM' ? Tone.FMSynth : o.engine === 'AM' ? Tone.AMSynth : Tone.Synth
  const s = new ctor().connect(filt)
  s.volume.value = o.volume
  const p = {
    oscillator: { type: o.wave },
    envelope: { attack: o.attack, decay: o.decay, sustain: o.sustain, release: o.release },
    portamento: o.portamento || 0,
    detune: o.detune || 0,
  }
  if (o.engine === 'FM' || o.engine === 'AM') {
    p.harmonicity = o.harmonicity
    if (o.engine === 'FM') p.modulationIndex = o.modIndex
  }
  s.set(p)
  const base = (o.octave + 1) * 12
  const now = Tone.now()
  ;[0, 4, 7, 12].forEach((semi, i) => {
    s.triggerAttackRelease(midiFreq(base + semi), 0.4, now + i * 0.3)
  })
  setTimeout(() => { s.dispose(); filt.dispose(); verb.dispose(); out.dispose() }, 3000)
}

// createPlayer(bars in play order) → { stop }. opts() returns live toggles.
export function createPlayer({ bpm, beatsPerBar, bars, onBar, onStop, opts }) {
  let disposed = false
  let metro, bassSynth, bassFilter, bassVerb, out, transport, repeatId

  function teardown() {
    if (transport) { transport.stop(); transport.cancel() }
    for (const n of [metro, bassSynth, bassFilter, bassVerb, out]) if (n) n.dispose()
  }
  function stop() {
    if (disposed) return
    disposed = true
    teardown()
    if (onStop) onStop()
  }

  Tone.start().then(() => {
    if (disposed) return

    const a = opts()
    // Master limiter so nothing clips/saturates.
    out = new Tone.Limiter(-3).toDestination()

    // Click: very short, quiet blip; downbeat a touch higher.
    metro = new Tone.Synth({
      oscillator: { type: 'sine' },
      envelope: { attack: 0.001, decay: 0.03, sustain: 0, release: 0.02 },
    }).connect(out)
    metro.volume.value = -14

    // Monophonic voice (so bars never stack) → low-pass → reverb. The synth
    // engine + all params are live-tunable from the UI.
    bassVerb = new Tone.Reverb({ decay: 4, wet: a.wet }).connect(out)
    bassFilter = new Tone.Filter({ type: 'lowpass', frequency: a.cutoff, rolloff: -24 }).connect(bassVerb)

    const engineCtor = (e) => (e === 'FM' ? Tone.FMSynth : e === 'AM' ? Tone.AMSynth : Tone.Synth)
    let curEngine = a.engine || 'Synth'
    const makeSynth = (o) => {
      const s = new (engineCtor(o.engine))()
      s.connect(bassFilter)
      return s
    }
    bassSynth = makeSynth(a)

    const applyParams = (o) => {
      bassSynth.volume.value = o.volume
      const p = {
        oscillator: { type: o.wave },
        envelope: { attack: o.attack, decay: o.decay, sustain: o.sustain, release: o.release },
        portamento: o.portamento || 0,
        detune: o.detune || 0,
      }
      if (o.engine === 'FM' || o.engine === 'AM') {
        p.harmonicity = o.harmonicity
        if (o.engine === 'FM') p.modulationIndex = o.modIndex
      }
      bassSynth.set(p)
      bassFilter.frequency.value = o.cutoff
      bassFilter.Q.value = o.filterQ
      bassVerb.wet.value = o.wet
    }
    applyParams(a)

    transport = Tone.getTransport()
    transport.bpm.value = bpm()

    let beat = 0
    repeatId = transport.scheduleRepeat((time) => {
      transport.bpm.value = bpm() // live tempo
      const barIdx = Math.floor(beat / beatsPerBar)
      if (barIdx >= bars.length) {
        Tone.Draw.schedule(() => stop(), time)
        return
      }
      const beatInBar = beat % beatsPerBar
      const o = opts()
      // recreate the voice if the engine changed, else just push params live
      if ((o.engine || 'Synth') !== curEngine) {
        bassSynth.dispose()
        bassSynth = makeSynth(o)
        curEngine = o.engine || 'Synth'
      }
      applyParams(o)
      if (o.metronome) {
        // per-beat pattern: 0=off, 1=click, 2=accent (default: accent on beat 1)
        const mode = (o.clicks && o.clicks[beatInBar] != null) ? o.clicks[beatInBar] : (beatInBar === 0 ? 2 : 1)
        if (mode > 0) {
          metro.volume.value = o.metroVol
          const accent = mode === 2
          metro.triggerAttackRelease(accent ? 1568 : 880, '32n', time, accent ? 1 : 0.55)
        }
      }
      if (beatInBar === 0) {
        if (o.bass) {
          // Play every chord change in the bar, spread evenly across its beats
          // (one chord -> whole bar; two -> half each; etc.).
          const chs = (bars[barIdx].chords && bars[barIdx].chords.length)
            ? bars[barIdx].chords
            : (bars[barIdx].chord ? [bars[barIdx].chord] : [])
          const spb = 60 / bpm()
          const n = chs.length
          for (let i = 0; i < n; i++) {
            const startBeat = Math.floor((i * beatsPerBar) / n)
            const endBeat = Math.floor(((i + 1) * beatsPerBar) / n)
            const f = rootFreq(chs[i], o.octave)
            if (f) bassSynth.triggerAttackRelease(f, (endBeat - startBeat) * spb * 0.98, time + startBeat * spb)
          }
        }
        const absBar = bars[barIdx].absBar
        Tone.Draw.schedule(() => { if (!disposed) onBar(absBar) }, time)
      }
      beat++
    }, '4n')

    transport.start()
  })

  function pause() { if (transport) transport.pause() }
  function resume() { if (transport) transport.start() }
  return { stop, pause, resume }
}
