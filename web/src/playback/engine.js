import { makeSafetyCurve } from './utils.js'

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
      pb.actx = new (window.AudioContext || window.webkitAudioContext)()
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
      pb.safetyClip.oversample = '4x'
      pb.masterLimiter.connect(pb.safetyClip)
      pb.safetyClip.connect(pb.actx.destination)
      pb.masterGain = pb.actx.createGain()
      pb.masterGain.connect(pb.masterLimiter) // backing stems sum here, then the brickwall
    }
    return pb.actx
  }
  return { ensureCtx }
}
