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
import { ref } from 'vue'
import * as Tone from 'tone'
import { BasicMIDI } from 'spessasynth_core'
import { createMidiPlayer } from './midiPlayer.js'
import { songMidiUrl, generateMidi, fetchSoundfont } from './api.js'
import { usePlayer } from './player.js'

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

// Build a tiny in-memory SMF that touches channels 0..10 (one silent note each)
// so createMidiPlayer registers every channel the overlays may use — the player
// derives its channel list from the file.
function makeChannelsMidi() {
  const PPQ = 480
  const bytes = []
  const vlq = (n) => { const b = [n & 0x7f]; for (n >>= 7; n; n >>= 7) b.unshift(0x80 | (n & 0x7f)); return b }
  for (let ch = 0; ch <= 10; ch++) {
    bytes.push(...vlq(0), 0x90 | ch, 60, 1, ...vlq(1), 0x80 | ch, 60, 0)
  }
  bytes.push(...vlq(0), 0xff, 0x2f, 0x00)
  const track = new Uint8Array(bytes)
  const head = [0x4d, 0x54, 0x68, 0x64, 0, 0, 0, 6, 0, 0, 0, 1, PPQ >> 8, PPQ & 0xff,
    0x4d, 0x54, 0x72, 0x6b, (track.length >> 24) & 0xff, (track.length >> 16) & 0xff, (track.length >> 8) & 0xff, track.length & 0xff]
  const out = new Uint8Array(head.length + track.length)
  out.set(head); out.set(track, head.length)
  return out.buffer
}

// createPatternSynth() -> the SAME engine as the song pages: a full
// createMidiPlayer (spessasynth + soundfont + the master mastering chain + the
// per-channel mixer and FX pedalboards), fed a tiny generated MIDI that declares
// channels 0..10 — its sequencer is simply never started; the create grid
// schedules noteOn/noteOff itself via the {time} option. It runs on its OWN
// native AudioContext (Tone's is a standardized-audio-context wrapper the
// AudioWorkletNode rejects); the caller bridges the two clocks with `now()`.
// Channel 9 = GM percussion; each melodic overlay gets its own channel.
// The synth is a module-lifetime SINGLETON: building it means fetching the
// soundfont + booting the worklet (seconds), and tearing it down on every stop
// meant every play started on the fallback kit ("808") until it came back up.
// ensurePatternSynth() builds it once and keeps it across plays; only call it
// from a user gesture (a suspended AudioContext hangs the worklet handshake).
let patSynthPromise = null
// Live boot state, shown as a badge on the create mixer strips so "no sound" /
// "wrong sound" is diagnosable at a glance: idle | boot | ready | failed.
export const synthState = ref('idle')
export function ensurePatternSynth() {
  if (!patSynthPromise) {
    synthState.value = 'boot'
    patSynthPromise = createPatternSynth()
    patSynthPromise.then(() => { synthState.value = 'ready' })
    patSynthPromise.catch((e) => {
      console.warn('[patterns] synth boot FAILED (promise cleared for retry):', e && (e.stack || e.message || String(e)))
      synthState.value = 'failed'
      patSynthPromise = null // allow a retry
    })
  }
  return patSynthPromise
}

export async function createPatternSynth() {
  // SAME AudioContext as the global song player: that context + worklet path is
  // the one proven on the song pages (a separate context bootstrapped fine in
  // the harness but not on every real setup). The engine never closes it.
  const ctx = usePlayer().ensureCtx()
  // The worklet handshake (synth.isReady) NEVER resolves on a suspended
  // context, and warming from a page load (no user gesture yet) creates
  // exactly that — the singleton promise then hangs forever and the overlays
  // stay on the fallback kit for good. Wait for a real gesture to resume.
  while (ctx.state !== 'running') {
    try { await ctx.resume() } catch { /* not allowed yet */ }
    if (ctx.state === 'running') break
    await new Promise((resolve) => {
      const h = () => { ctx.resume().catch(() => {}).then(resolve) }
      window.addEventListener('pointerdown', h, { once: true, passive: true })
      window.addEventListener('keydown', h, { once: true, passive: true })
    })
  }
  console.info('[patterns] synth boot: context running, fetching soundfont…')
  const sf = await fetchSoundfont()
  console.info('[patterns] synth boot: building player…')
  const player = await createMidiPlayer(makeChannelsMidi(), sf, ctx)
  console.info('[patterns] synth boot: READY')
  const synth = player.synth
  // Headroom: this chain sums with Tone's (drone + metronome) at the hardware —
  // two full-scale masters together crackle. Its own limiter still catches peaks.
  player.setMasterGain(0.5)
  const v127 = (v) => Math.max(1, Math.min(127, Math.round(v * 127)))
  const applied = new Map() // channel -> JSON of the last-applied mix (diffing)
  return {
    now() { return ctx.currentTime }, // for the caller's Tone-clock bridge
    player, // the full song-page mixer API (setChannelPedal, channelLevel, …)
    drum(note, vel, time) {
      synth.noteOn(9, note, v127(vel), { time })
      synth.noteOff(9, note, { time: time + 0.5 }) // GM drums mostly ignore off; tidy anyway
    },
    // melodic notes carry their overlay's own channel (allocated by the caller)
    bass(chan, note, vel, durSec, time) {
      synth.noteOn(chan, note, v127(vel), { time })
      synth.noteOff(chan, note, { time: time + Math.max(0.05, durSec) })
    },
    // Per-channel mixer — the SAME controls as the song mixer, driven through
    // the player. Cheap to call every beat: only pushed on a real change.
    // (Per-overlay volume/mute stay velocity-side in the scheduler: several drum
    // overlays share channel 10, so channel-level gain/mute can't separate them.)
    applyMix(chan, { prog, pan = 0, rev = 0.3, cho = 0, oct = 0, pedal = null } = {}) {
      const key = JSON.stringify([prog, pan, rev, cho, oct, pedal])
      if (applied.get(chan) === key) return
      applied.set(chan, key)
      if (chan !== 9 && prog != null) player.setProgram(chan, prog)
      player.setPan(chan, pan)
      player.setChannelReverb(chan, Math.round(rev * 127))
      player.setChannelChorus(chan, Math.round(cho * 127))
      player.setOctave(chan, oct)
      player.setChannelPedal(chan, pedal || {})
    },
    // stop every sounding note without tearing the synth down (play/stop cycles)
    allOff() { try { synth.stopAll && synth.stopAll(false) } catch { /* ignore */ } },
    dispose() { try { player.destroy() } catch { /* ignore */ } },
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
