import { makeSafetyCurve } from './utils.js'
import { coarsePointer, lightAudio } from '../device.js'

// The shared Web Audio engine: one AudioContext and the single final safety bus
// EVERY sound passes through before the hardware:
//   backing stems -> masterGain ┐
//   MIDI mix (its own chain)    ├─> masterLimiter -> safetyClip -> destination
//   metronome + count-in        ┘
// Without this, the MIDI mix, the metronome clicks and the backing stems each
// reached actx.destination on their own path and summed past 1.0 there, hard-
// clipping in the hardware mixer (the "saturé" distortion). Routing them all
// through one brickwall fixes it without cutting any individual volume. The
// metronome/count-in tap the limiter POST masterGain, so master-mute still
// leaves the clicks audible.
//
// Owns the pb fields: actx, masterGain, masterLimiter, safetyClip.
export function createEngine(pb) {
  function ensureCtx() {
    if (!pb.actx) {
      // Native context for backing + MIDI (spessasynth) + clicks. NOT Tone's
      // context: Tone uses standardized-audio-context, whose worklet doesn't
      // interop with spessasynth's WorkletSynthesizer. The synth keeps its own
      // Tone metronome; track/midi use clickScheduler on this context.
      // latencyHint 'playback' on a phone: ask for a BIG audio buffer. The
      // default ('interactive') keeps the buffer tiny so a keypress sounds at
      // once, which means the worklet has only a few milliseconds to render each
      // block — a note attack, where a fistful of voices start at once, blows
      // that budget and the gap is heard as a stutter. A large buffer absorbs
      // the spike: the cost is a slower reaction to Play and to seeks, which for
      // a sheet you read while playing along is a fair trade against dropouts.
      // Desktop has the headroom and keeps the responsive setting.
      const Ctor = window.AudioContext || window.webkitAudioContext
      pb.actx = coarsePointer ? new Ctor({ latencyHint: 'playback' }) : new Ctor()
      // Final brickwall: a fast limiter to ride down tutti peaks, then a soft-clip
      // WaveShaper as an absolute ceiling so nothing ever reaches the destination
      // above ±1 (oversampled to keep the saturation clean).
      pb.masterLimiter = pb.actx.createDynamicsCompressor()
      pb.masterLimiter.threshold.value = -3
      pb.masterLimiter.knee.value = 0
      pb.masterLimiter.ratio.value = 20
      pb.masterLimiter.attack.value = 0.002
      pb.masterLimiter.release.value = 0.12
      pb.safetyClip = pb.actx.createWaveShaper()
      pb.safetyClip.curve = makeSafetyCurve()
      // Oversampling only buys cleaner saturation for the moments the clipper
      // actually bites, which the limiter ahead of it already makes rare — on a
      // phone that is a poor trade against 4x the work on every sample of the
      // master bus.
      pb.safetyClip.oversample = lightAudio ? 'none' : '4x'
      pb.masterLimiter.connect(pb.safetyClip)
      pb.safetyClip.connect(pb.actx.destination)
      pb.masterGain = pb.actx.createGain()
      pb.masterGain.connect(pb.masterLimiter) // backing stems sum here, then the brickwall
    }
    return pb.actx
  }

  // Create AND start the context from inside the user gesture. Mobile browsers
  // hand back a SUSPENDED context unless it is created and resumed while a real
  // gesture is being handled, and a suspended context makes spessasynth's
  // isReady never resolve — MIDI then simply never starts, with no error.
  //
  // startBacking got this for free: it resumes on the line after the click, no
  // await in between. startMidi does not — it may await a MuseScore generation
  // first, and by the time buildMidiPlayer resumes, the gesture is long spent.
  // That asymmetry is why playing a backing track first "unlocked" MIDI for the
  // rest of the session. Call this at the top of every play entry point, and
  // keep it SYNCHRONOUS: one await before it and the gesture is gone.
  let unlocked = false
  function unlockCtx() {
    const ctx = ensureCtx()
    if (ctx.state !== 'running') ctx.resume().catch(() => { /* retried on the next gesture */ })
    if (!unlocked) {
      unlocked = true
      // iOS wants a sound actually STARTED in the gesture before it treats the
      // context as unlocked; resume() alone is not enough there. One silent
      // sample costs nothing and is inaudible.
      try {
        const src = ctx.createBufferSource()
        src.buffer = ctx.createBuffer(1, 1, ctx.sampleRate)
        src.connect(ctx.destination)
        src.start(0)
      } catch { /* platforms where resume() alone suffices */ }
    }
    return ctx
  }
  return { ensureCtx, unlockCtx }
}
