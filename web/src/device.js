// Device-class hint for the audio engine.
//
// A phone renders the same MIDI on a fraction of the CPU a laptop has, and
// Firefox Android in particular runs Web Audio noticeably slower than desktop
// Chrome. The synth defaults are tuned for a desktop (350 voices, cubic
// interpolation) and blow the audio thread's deadline there, which is heard as
// a stutter — an underrun is not a dropped frame you can catch up from, it is a
// gap in the sound.
//
// A coarse pointer is the practical proxy for "phone or tablet". It also
// catches touchscreen laptops, which then get the lighter profile they do not
// need — the trade is deliberate: the light profile is a slightly cheaper
// interpolation and a voice ceiling most songs never reach, while the cost of
// guessing the other way is audible stutter.
export const coarsePointer = (() => {
  try {
    return typeof window !== 'undefined' && !!window.matchMedia
      && window.matchMedia('(pointer: coarse)').matches
  } catch {
    return false
  }
})()

// Same signal, named for the audio sites that read it.
export const lightAudio = coarsePointer
