// Tempo playback via Tone.js: a metronome (accented downbeat), a warm synth bass
// on the chord of each bar held the whole bar, and a per-bar callback for
// autoscroll / highlight. Tone handles the AudioContext start reliably.

import * as Tone from 'tone'
import { noteSemitone, chordRoot, chordIntervals } from './music.js'
import { makeDrumKit, makePatternBass, ensurePatternSynth } from './drumPattern.js'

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
  // Generous pool: a 6-note chord + the previous chord still in its (long)
  // release is already 12 voices — at the old cap the new attack STOLE the
  // releasing voices, audibly cutting the drone at every chord change.
  p.maxPolyphony = 32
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

// The drone's FX pedalboard: the same stages as the synth channels' board
// (comp -> drive -> tube -> mod -> eq -> vol -> delay -> reverb), realized with
// Tone nodes and kept PERMANENTLY in the chain — a disengaged pedal sits at
// neutral settings (wet 0 / unity), so toggling never re-routes (no clicks).
function makeDronePedals() {
  const k01 = (v, d) => Math.max(0, Math.min(1, (v == null ? d : v) / 100))
  const comp = new Tone.Compressor({ threshold: 0, ratio: 1, attack: 0.004, release: 0.2 })
  const drive = new Tone.Distortion({ distortion: 0.4, wet: 0 })
  const tube = new Tone.Chebyshev({ order: 3, wet: 0 })
  const chorus = new Tone.Chorus({ frequency: 1.5, delayTime: 3.5, depth: 0.6, wet: 0 }).start()
  const tremolo = new Tone.Tremolo({ frequency: 4, depth: 0.6, wet: 0 }).start()
  const phaser = new Tone.Phaser({ frequency: 0.8, octaves: 3, wet: 0 })
  const eq = new Tone.EQ3({ low: 0, mid: 0, high: 0 })
  const vol = new Tone.Gain(1)
  const delay = new Tone.FeedbackDelay({ delayTime: 0.3, feedback: 0.35, wet: 0 })
  const reverb = new Tone.Reverb({ decay: 2, wet: 0 })
  const nodes = [comp, drive, tube, chorus, tremolo, phaser, eq, vol, delay, reverb]
  for (let i = 0; i < nodes.length - 1; i++) nodes[i].connect(nodes[i + 1])
  let last = ''
  function apply(cfg) {
    const c = cfg || {}
    const key = JSON.stringify(c)
    if (key === last) return
    last = key
    const on = (st) => c[st] && c[st].on
    comp.threshold.value = on('comp') ? -12 - k01(c.comp.amount, 50) * 28 : 0
    comp.ratio.value = on('comp') ? 2 + k01(c.comp.amount, 50) * 10 : 1
    comp.release.value = on('comp') ? 0.1 + k01(c.comp.sustain, 40) * 0.5 : 0.2
    drive.wet.value = on('drive') ? k01(c.drive.level, 50) : 0
    drive.distortion = on('drive') ? 0.2 + k01(c.drive.drive, 50) * 0.8 : 0.4
    tube.wet.value = on('tube') ? k01(c.tube.level, 50) * 0.6 : 0
    const type = (c.mod && c.mod.type) || 'chorus'
    const modWet = on('mod') ? k01(c.mod.mix, 35) : 0
    chorus.wet.value = type === 'chorus' ? modWet : 0
    tremolo.wet.value = type === 'tremolo' ? modWet : 0
    phaser.wet.value = type === 'phaser' ? modWet : 0
    if (on('mod')) {
      const rate = 0.1 + k01(c.mod.rate, 40) * 7.9
      chorus.frequency.value = rate; tremolo.frequency.value = rate; phaser.frequency.value = rate
      const depth = k01(c.mod.depth, 50)
      chorus.depth = depth; tremolo.depth.value = depth
    }
    eq.low.value = on('eq') ? (k01(c.eq.bass, 50) - 0.5) * 30 : 0
    eq.mid.value = on('eq') ? (k01(c.eq.mid, 50) - 0.5) * 30 : 0
    eq.high.value = on('eq') ? (k01(c.eq.treble, 50) - 0.5) * 30 : 0
    vol.gain.value = on('vol') ? k01(c.vol.level, 50) * 2 : 1
    delay.wet.value = on('delay') ? k01(c.delay.mix, 35) : 0
    if (on('delay')) {
      delay.delayTime.value = 0.06 + k01(c.delay.time, 45) * 0.74
      delay.feedback.value = k01(c.delay.fb, 35) * 0.85
    }
    reverb.wet.value = on('reverb') ? k01(c.reverb.mix, 35) : 0
    if (on('reverb')) reverb.decay = 0.4 + k01(c.reverb.size, 50) * 3.6
  }
  return { input: comp, output: reverb, apply,
    anyOn(cfg) { const c = cfg || {}; return Object.keys(c).some((k) => c[k] && c[k].on) },
    dispose: () => nodes.forEach((n) => n.dispose()) }
}

// createPlayer(bars in play order) → { stop }. opts() returns live toggles.
export function createPlayer({ bpm, beatsPerBar, bars, onBar, onStop, opts }) {
  let disposed = false
  let metro, bassSynth, bassFilter, bassVerb, bassVibrato, bassChorus, bassPan, out, transport, repeatId
  let beat = 0 // monotonic beat counter (hoisted so seekBar below can move it)
  let dronePedals = null // the drone's own FX pedalboard (Tone chain)
  let patSynth = null    // soundfont synth for the overlays (module singleton)
  let synthFailed = false // definitively unavailable -> Tone-primitive fallback
  let drumKit = null
  let patBass = null

  function teardown() {
    if (transport) { transport.stop(); transport.cancel() }
    for (const n of [metro, bassSynth, bassVibrato, bassChorus, bassFilter, bassVerb, bassPan, out]) if (n) n.dispose()
    if (dronePedals) { dronePedals.dispose(); dronePedals = null }
    // the pattern synth is a module singleton — silence it but keep it alive so
    // the next play starts on the real sound instantly (no fallback-kit window)
    if (patSynth) { patSynth.allOff(); patSynth = null }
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
      ensurePatternSynth().then((s) => {
        if (disposed) { s.allOff(); return }
        patSynth = s
      }).catch(() => { synthFailed = true /* only then the fallback kit plays */ })
      // never leave the user in SILENCE: if the synth still isn't up 6s into
      // playback (hung boot, slow soundfont), fall back audibly — the synth
      // still takes over the moment it arrives.
      setTimeout(() => { if (!disposed && !patSynth) synthFailed = true }, 6000)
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
    dronePedals = makeDronePedals()
    dronePedals.output.connect(bassPan)
    dronePedals.apply(a.dronePedal)
    bassVerb = new Tone.Reverb({ decay: 4, wet: a.wet })
    // true bypass: the pedal chain (10 series nodes) only sits in the signal
    // path while at least one pedal is engaged — fully transparent otherwise.
    let pedalsInPath = null
    const routePedals = (cfg) => {
      const want = dronePedals.anyOn(cfg)
      if (want === pedalsInPath) return
      pedalsInPath = want
      try { bassVerb.disconnect() } catch { /* first call */ }
      bassVerb.connect(want ? dronePedals.input : bassPan)
    }
    routePedals(a.dronePedal)
    bassFilter = new Tone.Filter({ type: 'lowpass', frequency: a.cutoff, rolloff: -24 }).connect(bassVerb)
    bassChorus = new Tone.Chorus({ frequency: 0.6, delayTime: 3.5, depth: 0.6, wet: 0 }).connect(bassFilter).start()
    bassVibrato = new Tone.Vibrato({ frequency: 4.5, depth: 0 }).connect(bassChorus)

    bassSynth = makeVoice().connect(bassVibrato)
    // Re-pushing the voice params every beat re-configured the oscillators and
    // envelopes mid-note — an audible CRACK at each bar line. Diff them: only a
    // real UI change touches the synth.
    let lastParams = ''
    const applyParams = (o) => {
      const key = JSON.stringify([o.volume, o.wave, o.spread, o.attack, o.decay,
        o.sustain, o.release, o.detune, o.cutoff, o.filterQ, o.wet, o.dronePan])
      if (key === lastParams) return
      lastParams = key
      applyVoiceParams(bassSynth, o, {
        vibrato: bassVibrato, chorus: bassChorus, filt: bassFilter, verb: bassVerb,
      })
      if (bassPan) bassPan.pan.value = Math.max(-1, Math.min(1, o.dronePan || 0))
    }
    applyParams(a)

    transport = Tone.getTransport()
    transport.bpm.value = bpm()

    repeatId = transport.scheduleRepeat((time) => {
      transport.bpm.value = bpm() // live tempo
      const o = opts()
      // The COMMON cycle is the grid extended to cover the LONGEST overlay: a
      // 12-bar drum over a 4-bar grid gives a 12-bar cycle — the chords play
      // their 4 bars then SILENCE fills the rest (the spec: track length ==
      // drum length; a short grid is padded with emptiness, never wrapped).
      // Shorter overlays keep looping on their own length inside the cycle.
      const ovLoopBeats = (ov) => Math.max(beatsPerBar, Math.ceil(ov.beats / beatsPerBar) * beatsPerBar)
      let cycleBeats = bars.length * beatsPerBar
      if (o.overlays) for (const ov of o.overlays) if (ov) cycleBeats = Math.max(cycleBeats, ovLoopBeats(ov))
      const cycleBars = Math.max(1, Math.ceil(cycleBeats / beatsPerBar))
      let barIdx = Math.floor(beat / beatsPerBar)
      if (barIdx >= cycleBars) {
        // keep `beat` monotonic (the overlays cycle on beat % theirLength); only
        // the displayed/played bar wraps
        if (o.loop && bars.length) barIdx = barIdx % cycleBars
        else { Tone.Draw.schedule(() => stop(), time); return }
      }
      // beyond the grid's chords (inside a longer drum cycle): silence bar
      const gridBar = barIdx < bars.length ? bars[barIdx] : null
      const beatInBar = beat % beatsPerBar
      applyParams(o)
      if (dronePedals) { dronePedals.apply(o.dronePedal); routePedals(o.dronePedal) }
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
          // while the soundfont synth boots the overlays stay SILENT — the
          // Tone-primitive kit only ever plays if it definitively failed.
          for (const ev of ov.drums) {
            if (ev.beat < pos || ev.beat >= pos + 1) continue
            const t = time + (ev.beat - pos) * spb
            if (patSynth) patSynth.drum(ev.note, ev.vel * vol, t + synthDt)
            else if (synthFailed) { if (!drumKit) drumKit = makeDrumKit(out); drumKit.trigger(ev.note, ev.vel * vol, t) }
          }
          for (const ev of ov.notes) {
            if (ev.beat < pos || ev.beat >= pos + 1) continue
            const t = time + (ev.beat - pos) * spb
            if (patSynth) patSynth.bass(chan, ev.note, ev.vel * vol, ev.dur * spb, t + synthDt)
            else if (synthFailed) { if (!patBass) patBass = makePatternBass(out); patBass.trigger(ev.note, ev.vel * vol, ev.dur * spb, t) }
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
        if (o.bass && gridBar) {
          // Play every chord change in the bar, spread evenly across its beats
          // (one chord -> whole bar; two -> half each; etc.).
          const chs = (gridBar.chords && gridBar.chords.length)
            ? gridBar.chords
            : (gridBar.chord ? [gridBar.chord] : [])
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
        const absBar = gridBar ? gridBar.absBar : barIdx + 1
        Tone.Draw.schedule(() => { if (!disposed) onBar(absBar) }, time)
      }
      beat++
    }, '4n')

    transport.start()
  })

  function pause() { if (transport) transport.pause() }
  function resume() { if (transport) transport.start() }
  // jump to a grid bar (1-based absBar == barIdx+1): the next tick plays there.
  // Overlays follow — their position is derived from the same beat counter.
  function seekBar(absBar) { beat = Math.max(0, (absBar - 1)) * beatsPerBar }
  // elapsed transport time in seconds (for the synth-mode time readout)
  function seconds() { return transport ? transport.seconds : 0 }
  return { stop, pause, resume, seconds, seekBar }
}
