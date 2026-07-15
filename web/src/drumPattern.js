// Drum-pattern overlay for the /create grid: parse a pattern song's MIDI, keep
// only the drum-channel hits as beat-relative events, and play them with a small
// synthesized Tone.js kit scheduled on the SAME transport as the bourdon — so the
// pattern follows the grid's tempo exactly and loops for as long as the grid runs.
//
// The kit is deliberately synthesized (kick/snare/hats/toms from Tone primitives),
// not soundfont-rendered: the create page has no spessasynth engine, and a full
// GM kit is overkill for a practice backing beat.
import * as Tone from 'tone'
import { BasicMIDI } from 'spessasynth_core'
import { songMidiUrl, generateMidi } from './api.js'

// parseDrumPattern(ArrayBuffer) -> { events: [{beat, note, vel}], beats }
// `beat` is the hit position in beats from the start (ticks / timeDivision), so
// the pattern is tempo-independent; `beats` is the pattern length in whole beats.
export function parseDrumPattern(buf) {
  const mid = BasicMIDI.fromArrayBuffer(buf)
  const div = mid.timeDivision || 480
  const events = []
  let maxTick = 0
  for (const tr of mid.tracks) {
    for (const ev of tr.events) {
      if (ev.ticks > maxTick) maxTick = ev.ticks
      // note-on, channel 10 (0-based 9) = GM percussion
      if ((ev.statusByte & 0xf0) === 0x90 && (ev.statusByte & 0x0f) === 9 && ev.data[1] > 0) {
        events.push({ beat: ev.ticks / div, note: ev.data[0], vel: ev.data[1] / 127 })
      }
    }
  }
  return { events, beats: Math.max(1, Math.ceil(maxTick / div)) }
}

// fetchDrumPattern(songId) -> parsed pattern. Tries the song's .mid; if the
// server has none yet, asks it to generate one (needs MuseScore) and retries.
export async function fetchDrumPattern(id) {
  let r = await fetch(songMidiUrl(id))
  if (!r.ok) {
    try { await generateMidi(id, {}) } catch { /* generation unavailable */ }
    r = await fetch(songMidiUrl(id))
    if (!r.ok) throw new Error('no MIDI for this pattern (generate it from its song page first)')
  }
  const pat = parseDrumPattern(await r.arrayBuffer())
  if (!pat.events.length) throw new Error('this pattern has no drum track')
  return pat
}

// makeDrumKit(out) -> { trigger(note, vel, time), volume, dispose() }.
// A compact GM mapping onto four synthesized voices.
export function makeDrumKit(out) {
  const bus = new Tone.Gain(0.8).connect(out)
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
  return { trigger, bus, dispose }
}
