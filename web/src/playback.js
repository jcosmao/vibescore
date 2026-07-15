// Tempo playback via Tone.js: a metronome (accented downbeat), a warm synth bass
// on the chord of each bar held the whole bar, and a per-bar callback for
// autoscroll / highlight. Tone handles the AudioContext start reliably.

import * as Tone from 'tone'
import { noteSemitone, chordRoot, chordIntervals } from './music.js'
import { makeDrumKit, makePatternBass, createPatternSynth } from './drumPattern.js'

function midiFreq(midi) {
  return 440 * Math.pow(2, (midi - 69) / 12)
}


// The bass voice is a "Bourdon": a sustained, polyphonic voice on a detuned
// "fat" oscillator, gently animated by vibrato + chorus so it never sounds too
// smooth. It sounds the *actual* chord — third, seventh and tensions — so the
// major/minor/7th colour of each bar is audible (was an open root-fifth-octave
// drone with no third).
//
// chordFreqs voices a chord symbol's real tones from `octave` upward; returns
// null when the root is unparseable so the caller can skip it.
function chordFreqs(chordName, octave) {
  const root = chordRoot(chordName)
  if (!root) return null
  const pc = noteSemitone(root)
  if (pc === null) return null
  const base = (octave + 1) * 12 + pc // e.g. octave 2 -> C2
  return chordIntervals(chordName).map((iv) => midiFreq(base + iv))
}
// makeVoice builds the polyphonic drone voice (so the stacked notes ring together).
function makeVoice() {
  const p = new Tone.PolySynth(Tone.Synth)
  p.maxPolyphony = 12
  return p
}
// applyVoiceParams pushes the live UI params onto the voice + its movement nodes.
function applyVoiceParams(voice, o, { vibrato, chorus, filt, verb } = {}) {
  voice.volume.value = o.volume
  voice.set({
    oscillator: { type: 'fat' + o.wave, count: 3, spread: o.spread != null ? o.spread : 30 },
    envelope: { attack: o.attack, decay: o.decay, sustain: o.sustain, release: o.release },
    detune: o.detune || 0,
  })
  if (filt) { filt.frequency.value = o.cutoff; filt.Q.value = o.filterQ }
  if (verb) verb.wet.value = o.wet
  if (vibrato) { vibrato.depth.value = 0.07; vibrato.frequency.value = 4.5 }
  if (chorus) chorus.wet.value = 0.4
}

// previewSynth auditions the current params with a held drone chord.
export async function previewSynth(o) {
  await Tone.start()
  const out = new Tone.Limiter(-3).toDestination()
  const verb = new Tone.Reverb({ decay: 4, wet: o.wet }).connect(out)
  const filt = new Tone.Filter({ type: 'lowpass', frequency: o.cutoff, rolloff: -24, Q: o.filterQ }).connect(verb)
  const chorus = new Tone.Chorus({ frequency: 0.6, delayTime: 3.5, depth: 0.6, wet: 0 }).connect(filt).start()
  const vibrato = new Tone.Vibrato({ frequency: 4.5, depth: 0 }).connect(chorus)
  const s = makeVoice().connect(vibrato)
  applyVoiceParams(s, o, { vibrato, chorus, filt, verb })
  s.triggerAttackRelease(chordFreqs('C', o.octave), 2.4, Tone.now())
  setTimeout(() => { s.dispose(); vibrato.dispose(); chorus.dispose(); filt.dispose(); verb.dispose(); out.dispose() }, 3500)
}

// createPlayer(bars in play order) → { stop }. opts() returns live toggles.
export function createPlayer({ bpm, beatsPerBar, bars, onBar, onStop, opts }) {
  let disposed = false
  let metro, bassSynth, bassFilter, bassVerb, bassVibrato, bassChorus, bassPan, out, transport, repeatId
  let patSynth = null // soundfont synth for the pattern overlays (the real sound)
  let drumKit = null  // Tone-primitive fallbacks, only if the synth can't come up
  let patBass = null

  function teardown() {
    if (transport) { transport.stop(); transport.cancel() }
    for (const n of [metro, bassSynth, bassVibrato, bassChorus, bassFilter, bassVerb, bassPan, out]) if (n) n.dispose()
    if (patSynth) { patSynth.dispose(); patSynth = null }
    if (drumKit) { drumKit.dispose(); drumKit = null }
    if (patBass) { patBass.dispose(); patBass = null }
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
    // Pattern overlays play through the REAL synth (spessasynth + soundfont, the
    // same engine as the song pages). It lives on its OWN native AudioContext —
    // Tone's context is a standardized-audio-context wrapper the worklet rejects,
    // and swapping Tone onto a shared native context froze its transport — so the
    // two clocks are bridged with a per-callback offset instead (see below).
    // Brought up IN PARALLEL: the transport never waits on it (a slow soundfont
    // fetch or a hung worklet must not block play); until it's ready (or if it
    // fails — no soundfont, worklet unavailable) the Tone-primitive kit covers.
    if (a.overlays && a.overlays.length) {
      createPatternSynth().then((s) => {
        if (disposed) { s.dispose(); return }
        patSynth = s
      }).catch(() => { /* fallback kit keeps playing */ })
    }
    // Master limiter so nothing clips/saturates.
    out = new Tone.Limiter(-3).toDestination()

    // Click: very short, quiet blip; downbeat a touch higher.
    metro = new Tone.Synth({
      oscillator: { type: 'sine' },
      envelope: { attack: 0.001, decay: 0.03, sustain: 0, release: 0.02 },
    }).connect(out)
    metro.volume.value = -14

    // Bourdon voice → vibrato → chorus → low-pass → reverb → pan. All params are
    // live-tunable from the UI (pan comes from the create mixer strip).
    bassPan = new Tone.Panner(0).connect(out)
    bassVerb = new Tone.Reverb({ decay: 4, wet: a.wet }).connect(bassPan)
    bassFilter = new Tone.Filter({ type: 'lowpass', frequency: a.cutoff, rolloff: -24 }).connect(bassVerb)
    bassChorus = new Tone.Chorus({ frequency: 0.6, delayTime: 3.5, depth: 0.6, wet: 0 }).connect(bassFilter).start()
    bassVibrato = new Tone.Vibrato({ frequency: 4.5, depth: 0 }).connect(bassChorus)

    bassSynth = makeVoice().connect(bassVibrato)
    const applyParams = (o) => applyVoiceParams(bassSynth, o, {
      vibrato: bassVibrato, chorus: bassChorus, filt: bassFilter, verb: bassVerb,
    })
    applyParams(a)

    transport = Tone.getTransport()
    transport.bpm.value = bpm()

    let beat = 0
    repeatId = transport.scheduleRepeat((time) => {
      transport.bpm.value = bpm() // live tempo
      let barIdx = Math.floor(beat / beatsPerBar)
      const o = opts()
      if (barIdx >= bars.length) {
        // Loop: wrap the GRID by modulo but keep `beat` monotonic — the pattern
        // overlays cycle on `beat % theirLength`, so a drum pattern LONGER than
        // the grid keeps its full cycle across grid repeats (resetting beat used
        // to truncate it every pass), and a shorter bass keeps repeating to fill;
        // when the lengths are multiples everything stays phase-locked.
        if (o.loop && bars.length) barIdx = barIdx % bars.length
        else { Tone.Draw.schedule(() => stop(), time); return }
      }
      const beatInBar = beat % beatsPerBar
      applyParams(o)
      if (bassPan) bassPan.pan.value = Math.max(-1, Math.min(1, o.dronePan || 0))
      // Pattern overlays (drum + bass, several may stack): schedule this beat's
      // slice of each looping pattern. o.overlays = [{ drums, notes, beats, vol }]
      // with beat-relative events, so every pattern rides the live grid tempo and
      // loops on its OWN length (rounded up to whole grid bars).
      if (o.overlays && o.overlays.length) {
        const spb = 60 / bpm()
        // clock bridge: callback `time` is in TONE-context seconds; the synth
        // schedules on its own context. Both contexts tick on the same hardware
        // clock, so a fresh offset per callback keeps them locked.
        const synthDt = patSynth ? patSynth.now() - Tone.immediate() : 0
        // channel allocation: each MELODIC overlay gets its own synth channel so
        // it can have its own instrument/pan/sends; drums all share GM ch 10.
        // (__ovSpy: test hook — lets an E2E driver observe the loop positions.)
        if (typeof window !== 'undefined' && window.__ovSpy) window.__ovSpy(beat, o.overlays.map((ov) => ov && beat % Math.max(beatsPerBar, Math.ceil(ov.beats / beatsPerBar) * beatsPerBar)))
        let melChan = 0
        for (const ov of o.overlays) {
          if (!ov) continue
          const chan = ov.notes.length ? (melChan === 9 ? ++melChan : melChan++) : 9
          if (patSynth) patSynth.applyMix(chan, { ...(ov.mix || {}), pedal: ov.pedal || null })
          if (ov.mute || ov.vol === 0) continue
          const vol = ov.vol != null ? ov.vol : 1
          const loopBeats = Math.max(beatsPerBar, Math.ceil(ov.beats / beatsPerBar) * beatsPerBar)
          const pos = beat % loopBeats
          for (const ev of ov.drums) {
            if (ev.beat < pos || ev.beat >= pos + 1) continue
            const t = time + (ev.beat - pos) * spb
            if (patSynth) patSynth.drum(ev.note, ev.vel * vol, t + synthDt)
            else { if (!drumKit) drumKit = makeDrumKit(out); drumKit.trigger(ev.note, ev.vel * vol, t) }
          }
          for (const ev of ov.notes) {
            if (ev.beat < pos || ev.beat >= pos + 1) continue
            const t = time + (ev.beat - pos) * spb
            if (patSynth) patSynth.bass(chan, ev.note, ev.vel * vol, ev.dur * spb, t + synthDt)
            else { if (!patBass) patBass = makePatternBass(out); patBass.trigger(ev.note, ev.vel * vol, ev.dur * spb, t) }
          }
        }
      }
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
            const freqs = chordFreqs(chs[i], o.octave)
            if (!freqs) continue
            const dur = (endBeat - startBeat) * spb * 0.99
            // hold the chord's actual tones (root/third/fifth/7th…) the whole span
            bassSynth.triggerAttackRelease(freqs, dur, time + startBeat * spb)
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
  // elapsed transport time in seconds (for the synth-mode time readout)
  function seconds() { return transport ? transport.seconds : 0 }
  return { stop, pause, resume, seconds }
}
