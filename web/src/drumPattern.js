// Pattern overlays for the /create grid: parse a pattern song's MIDI into
// beat-relative events — drum hits (channel 10) AND melodic notes (bass lines) —
// and play them with small synthesized Tone.js voices scheduled on the SAME
// transport as the bourdon, so every overlay follows the grid tempo exactly and
// loops for as long as the grid runs. Several overlays stack (e.g. one drum
// pattern + one bass pattern under the grid's chords).
//
// The voices are deliberately synthesized (Tone primitives), not soundfont-
// rendered: the create page has no spessasynth engine, and a practice backing
// only needs to groove, not to sound like a record.
import * as Tone from 'tone'
import { BasicMIDI } from 'spessasynth_core'
import { WorkletSynthesizer } from 'spessasynth_lib'
import { ensureWorklet } from './midiPlayer.js'
import { songMidiUrl, generateMidi, fetchSoundfont } from './api.js'

// parsePattern(ArrayBuffer) -> { drums, notes, beats }
//   drums: [{beat, note, vel}]           — ch10 percussion hits
//   notes: [{beat, note, vel, dur}]      — melodic notes (bass…), dur in beats
//   beats: pattern length in whole beats — the overlay's own loop length
// `beat` is ticks / timeDivision, so patterns are tempo-independent.
export function parsePattern(buf) {
  const mid = BasicMIDI.fromArrayBuffer(buf)
  const div = mid.timeDivision || 480
  const drums = []
  const notes = []
  const open = new Map() // (channel<<8)|note -> {beat, vel}
  let maxTick = 0
  for (const tr of mid.tracks) {
    for (const ev of tr.events) {
      if (ev.ticks > maxTick) maxTick = ev.ticks
      const type = ev.statusByte & 0xf0
      const ch = ev.statusByte & 0x0f
      if (type === 0x90 && ev.data[1] > 0) {
        if (ch === 9) drums.push({ beat: ev.ticks / div, note: ev.data[0], vel: ev.data[1] / 127 })
        else open.set((ch << 8) | ev.data[0], { beat: ev.ticks / div, vel: ev.data[1] / 127 })
      } else if ((type === 0x80 || (type === 0x90 && ev.data[1] === 0)) && ch !== 9) {
        const k = (ch << 8) | ev.data[0]
        const on = open.get(k)
        if (on) {
          open.delete(k)
          notes.push({ beat: on.beat, note: ev.data[0], vel: on.vel, dur: Math.max(0.05, ev.ticks / div - on.beat) })
        }
      }
    }
  }
  return { drums, notes, beats: Math.max(1, Math.ceil(maxTick / div)) }
}

// fetchPattern(songId) -> parsed pattern. Tries the song's .mid; if the server
// has none yet, asks it to generate one (needs MuseScore) and retries.
export async function fetchPattern(id) {
  let r = await fetch(songMidiUrl(id))
  if (!r.ok) {
    try { await generateMidi(id, {}) } catch { /* generation unavailable */ }
    r = await fetch(songMidiUrl(id))
    if (!r.ok) throw new Error('no MIDI for this pattern (generate it from its song page first)')
  }
  const pat = parsePattern(await r.arrayBuffer())
  if (!pat.drums.length && !pat.notes.length) throw new Error('this pattern has no playable notes')
  return pat
}

// createPatternSynth() -> the REAL synth for the pattern overlays: the same
// spessasynth + soundfont engine the song pages use, so drums sound like drums
// and bass like bass (the Tone-primitive kit below is only a fallback when no
// soundfont is available). It runs on its OWN native AudioContext (Tone's is a
// standardized-audio-context wrapper the AudioWorkletNode rejects); the caller
// bridges the two clocks with `now()` and schedules via the {time} option.
// Channel 9 = GM percussion; channel 0 carries the melodic notes (fingered bass).
let patCtx = null
export async function createPatternSynth() {
  if (!patCtx) patCtx = new AudioContext()
  const ctx = patCtx
  try { await ctx.resume() } catch { /* ignore */ }
  await ensureWorklet(ctx)
  const synth = new WorkletSynthesizer(ctx)
  await synth.isReady
  // slice(): addSoundBank transfers/detaches the buffer; keep the cache intact.
  await synth.soundBankManager.addSoundBank((await fetchSoundfont()).slice(0), 'patterns')
  // own brickwall so a loud kit + bass can't clip the destination
  const limiter = ctx.createDynamicsCompressor()
  limiter.threshold.value = -10; limiter.knee.value = 6; limiter.ratio.value = 12
  limiter.attack.value = 0.003; limiter.release.value = 0.25
  synth.connect(limiter)
  limiter.connect(ctx.destination)
  const v127 = (v) => Math.max(1, Math.min(127, Math.round(v * 127)))
  const cc127 = (v) => Math.max(0, Math.min(127, Math.round(v)))
  const applied = new Map() // channel -> JSON of the last-applied mix (diffing)
  return {
    now() { return ctx.currentTime }, // for the caller's Tone-clock bridge
    drum(note, vel, time) {
      synth.noteOn(9, note, v127(vel), { time })
      synth.noteOff(9, note, { time: time + 0.5 }) // GM drums mostly ignore off; tidy anyway
    },
    // melodic notes carry their overlay's own channel (allocated by the caller)
    bass(chan, note, vel, durSec, time) {
      synth.noteOn(chan, note, v127(vel), { time })
      synth.noteOff(chan, note, { time: time + Math.max(0.05, durSec) })
    },
    // Per-channel mixer: program (melodic only), pan (-1..1), reverb/chorus sends
    // (0..1). Cheap to call every beat — CCs are only pushed on a real change.
    applyMix(chan, { prog, pan = 0, rev = 0.3, cho = 0 } = {}) {
      const key = JSON.stringify([prog, pan, rev, cho])
      if (applied.get(chan) === key) return
      applied.set(chan, key)
      if (chan !== 9 && prog != null) synth.programChange(chan, cc127(prog))
      synth.controllerChange(chan, 10, cc127((pan + 1) * 63.5)) // CC10 pan
      synth.controllerChange(chan, 91, cc127(rev * 127))        // CC91 reverb send
      synth.controllerChange(chan, 93, cc127(cho * 127))        // CC93 chorus send
    },
    dispose() {
      try { synth.stopAll && synth.stopAll(true) } catch { /* ignore */ }
      try { synth.destroy() } catch { /* ignore */ }
      try { limiter.disconnect() } catch { /* ignore */ }
    },
  }
}

// makeDrumKit(out) -> { trigger(note, vel, time), dispose() }.
// A compact GM mapping onto four synthesized voices. FALLBACK only — used when
// the soundfont synth can't come up (no soundfont installed / worklet failure).
export function makeDrumKit(out) {
  const bus = new Tone.Gain(1).connect(out)
  const kick = new Tone.MembraneSynth({
    pitchDecay: 0.04, octaves: 6,
    envelope: { attack: 0.001, decay: 0.35, sustain: 0, release: 0.05 },
  }).connect(bus)
  const snare = new Tone.NoiseSynth({
    noise: { type: 'white' },
    envelope: { attack: 0.001, decay: 0.16, sustain: 0, release: 0.03 },
  }).connect(bus)
  const hatFilter = new Tone.Filter({ type: 'highpass', frequency: 7000 }).connect(bus)
  const hat = new Tone.NoiseSynth({
    noise: { type: 'white' },
    envelope: { attack: 0.001, decay: 0.045, sustain: 0, release: 0.01 },
  }).connect(hatFilter)
  const openHat = new Tone.NoiseSynth({
    noise: { type: 'white' },
    envelope: { attack: 0.001, decay: 0.28, sustain: 0, release: 0.05 },
  }).connect(hatFilter)
  const tom = new Tone.MembraneSynth({
    pitchDecay: 0.03, octaves: 3,
    envelope: { attack: 0.001, decay: 0.25, sustain: 0, release: 0.04 },
  }).connect(bus)

  function trigger(note, vel, time) {
    const v = Math.max(0.05, Math.min(1, vel))
    switch (true) {
      case note === 35 || note === 36: kick.triggerAttackRelease(50, '8n', time, v); break
      case note === 38 || note === 40 || note === 37: snare.triggerAttackRelease('16n', time, v); break
      case note === 42 || note === 44: hat.triggerAttackRelease('32n', time, v * 0.8); break
      case note === 46: openHat.triggerAttackRelease('8n', time, v * 0.7); break
      case note >= 41 && note <= 50: tom.triggerAttackRelease(90 + (note - 41) * 18, '8n', time, v); break
      case note === 49 || note === 51 || note === 52 || note === 53 || note === 55 || note === 57 || note === 59:
        openHat.triggerAttackRelease('4n', time, v * 0.6); break // cymbals -> long hat wash
      default: hat.triggerAttackRelease('32n', time, v * 0.6)
    }
  }
  function dispose() { for (const n of [kick, snare, hat, openHat, tom, hatFilter, bus]) n.dispose() }
  return { trigger, dispose }
}

// makePatternBass(out) -> { trigger(note, vel, dur, time), dispose() }.
// A round synth-bass voice for the melodic (bass) patterns: slightly saturated
// saw through a lowpass, quick envelope. Polyphonic so overlapping lines don't cut.
export function makePatternBass(out) {
  const filt = new Tone.Filter({ type: 'lowpass', frequency: 900, rolloff: -24, Q: 1 }).connect(out)
  const voice = new Tone.PolySynth(Tone.Synth, {
    oscillator: { type: 'fatsawtooth', count: 2, spread: 12 },
    envelope: { attack: 0.005, decay: 0.12, sustain: 0.7, release: 0.08 },
  }).connect(filt)
  voice.maxPolyphony = 8
  voice.volume.value = -4
  function trigger(note, vel, durSec, time) {
    const freq = 440 * Math.pow(2, (note - 69) / 12)
    voice.triggerAttackRelease(freq, Math.max(0.05, durSec), time, Math.max(0.05, Math.min(1, vel)))
  }
  function dispose() { voice.dispose(); filt.dispose() }
  return { trigger, dispose }
}
