// SPIKE: play a Standard MIDI file in the browser with a SoundFont (.sf2),
// rendered by spessasynth — a real SF2/MIDI synthesizer (AudioWorklet). It
// parses the .sf2 + the whole MIDI itself (all tracks, drums on ch10, tempo,
// envelopes), so playback quality is close to FluidSynth/MuseScore. This
// replaces the earlier hand-rolled smplr scheduler (which sounded broken).
import { reactive } from 'vue'
import { WorkletSynthesizer, Sequencer } from 'spessasynth_lib'
import { lightAudio } from './device.js'
import { createTubeScreamer, createAmp } from './ampSim.js'
import { BasicMIDI } from 'spessasynth_core'
import workletURL from 'spessasynth_lib/dist/spessasynth_processor.min.js?url'

// Live synth-boot stage, shown in the transport while the MIDI player builds.
// Any of these steps can hang SILENTLY (a dead worklet, an out-of-memory
// soundbank parse on a phone) — surfacing the stage tells a stuck user (and
// us) exactly where it died; usePlayback pairs it with a watchdog timeout.
export const midiBoot = reactive({ stage: '' })

// General MIDI program names (index = program number 0..127), for showing
// instrument names immediately without waiting for the synth to process the file.
export const GM_NAMES = [
  'Acoustic Grand Piano', 'Bright Acoustic Piano', 'Electric Grand Piano', 'Honky-tonk Piano',
  'Electric Piano 1', 'Electric Piano 2', 'Harpsichord', 'Clavi',
  'Celesta', 'Glockenspiel', 'Music Box', 'Vibraphone', 'Marimba', 'Xylophone', 'Tubular Bells', 'Dulcimer',
  'Drawbar Organ', 'Percussive Organ', 'Rock Organ', 'Church Organ', 'Reed Organ', 'Accordion', 'Harmonica', 'Tango Accordion',
  'Acoustic Guitar (nylon)', 'Acoustic Guitar (steel)', 'Electric Guitar (jazz)', 'Electric Guitar (clean)',
  'Electric Guitar (muted)', 'Overdriven Guitar', 'Distortion Guitar', 'Guitar Harmonics',
  'Acoustic Bass', 'Electric Bass (finger)', 'Electric Bass (pick)', 'Fretless Bass',
  'Slap Bass 1', 'Slap Bass 2', 'Synth Bass 1', 'Synth Bass 2',
  'Violin', 'Viola', 'Cello', 'Contrabass', 'Tremolo Strings', 'Pizzicato Strings', 'Orchestral Harp', 'Timpani',
  'String Ensemble 1', 'String Ensemble 2', 'Synth Strings 1', 'Synth Strings 2',
  'Choir Aahs', 'Voice Oohs', 'Synth Voice', 'Orchestra Hit',
  'Trumpet', 'Trombone', 'Tuba', 'Muted Trumpet', 'French Horn', 'Brass Section', 'Synth Brass 1', 'Synth Brass 2',
  'Soprano Sax', 'Alto Sax', 'Tenor Sax', 'Baritone Sax', 'Oboe', 'English Horn', 'Bassoon', 'Clarinet',
  'Piccolo', 'Flute', 'Recorder', 'Pan Flute', 'Blown Bottle', 'Shakuhachi', 'Whistle', 'Ocarina',
  'Lead 1 (square)', 'Lead 2 (sawtooth)', 'Lead 3 (calliope)', 'Lead 4 (chiff)',
  'Lead 5 (charang)', 'Lead 6 (voice)', 'Lead 7 (fifths)', 'Lead 8 (bass + lead)',
  'Pad 1 (new age)', 'Pad 2 (warm)', 'Pad 3 (polysynth)', 'Pad 4 (choir)',
  'Pad 5 (bowed)', 'Pad 6 (metallic)', 'Pad 7 (halo)', 'Pad 8 (sweep)',
  'FX 1 (rain)', 'FX 2 (soundtrack)', 'FX 3 (crystal)', 'FX 4 (atmosphere)',
  'FX 5 (brightness)', 'FX 6 (goblins)', 'FX 7 (echoes)', 'FX 8 (sci-fi)',
  'Sitar', 'Banjo', 'Shamisen', 'Koto', 'Kalimba', 'Bag pipe', 'Fiddle', 'Shanai',
  'Tinkle Bell', 'Agogo', 'Steel Drums', 'Woodblock', 'Taiko Drum', 'Melodic Tom', 'Synth Drum', 'Reverse Cymbal',
  'Guitar Fret Noise', 'Breath Noise', 'Seashore', 'Bird Tweet', 'Telephone Ring', 'Helicopter', 'Applause', 'Gunshot',
]

// The worklet processor module must be added to EACH AudioContext used. Key the
// cache on the context: if it changes (e.g. after navigating away + back), re-add
// (addModule is idempotent for an already-registered processor).
let workletCtx = null
let workletAdded = null
export function ensureWorklet(ctx) {
  if (workletCtx !== ctx || !workletAdded) {
    workletCtx = ctx
    workletAdded = ctx.audioWorklet.addModule(workletURL)
  }
  return workletAdded
}

// makeImpulse builds a stereo decaying-noise impulse response for a convolution
// reverb — a denser, lusher tail than the synth's algorithmic reverb. `type`
// shapes the character:
//   hall  — smooth decaying noise (the default, long lush tail)
//   plate — a short delayed pre-attack + a brighter, denser noise tail
//   spring— noise amplitude-rippled by a decaying low-freq sinusoid (the
//           characteristic metallic "boing")
function makeImpulse(ctx, seconds, decay, type = 'hall') {
  const rate = ctx.sampleRate
  const len = Math.max(1, Math.floor(rate * seconds))
  const buf = ctx.createBuffer(2, len, rate)
  // spring ripple: ~4 Hz sinusoid that itself decays over the tail
  const springHz = 4
  for (let ch = 0; ch < 2; ch++) {
    const d = buf.getChannelData(ch)
    let prev = 0
    for (let i = 0; i < len; i++) {
      const frac = i / len
      const env = Math.pow(1 - frac, decay)
      let s = (Math.random() * 2 - 1) * env
      if (type === 'plate') {
        // one-pole high-pass emphasises highs for the bright, dense plate tail
        const hp = s - prev
        prev = s
        s = hp
      } else if (type === 'spring') {
        s *= 0.35 + 0.65 * Math.abs(Math.sin(2 * Math.PI * springHz * (i / rate))) * Math.pow(1 - frac, 1.5)
      }
      d[i] = s
    }
  }
  return buf
}

// createAuditioner(ctx) -> a tiny one-channel synth for previewing instruments:
// load a font by name, select a preset (bank/program), and play test notes. Used
// by the MIDI view's instrument tester. Each font gets a distinct bankOffset.
export async function createAuditioner(ctx) {
  await ensureWorklet(ctx)
  const synth = new WorkletSynthesizer(ctx)
  await synth.isReady
  synth.connect(ctx.destination)
  const offsets = new Map() // font name -> bankOffset
  return {
    // Load a font (idempotent); returns its bankOffset.
    async useFont(name, buf) {
      if (!offsets.has(name)) {
        const offset = offsets.size * 8
        await synth.soundBankManager.addSoundBank(buf.slice(0), 'sf:' + name, offset)
        offsets.set(name, offset)
      }
      return offsets.get(name)
    },
    // Point channel 0 at a preset of a loaded font.
    selectPatch(bankMSB, programNum, offset) {
      synth.controllerChange(0, 0, Math.max(0, Math.min(127, (bankMSB | 0) + (offset | 0))))
      synth.controllerChange(0, 32, 0)
      synth.programChange(0, Math.max(0, Math.min(127, programNum | 0)))
    },
    noteOn(n, vel = 100) { synth.noteOn(0, n, vel) },
    noteOff(n) { synth.noteOff(0, n) },
    allOff() { for (let n = 0; n < 128; n++) synth.noteOff(0, n) },
    destroy() { try { synth.destroy() } catch { /* ignore */ } },
  }
}

// createMidiPlayer(midiBuf, sf2Buf, ctx, output) -> player. Both buffers are
// ArrayBuffers. `output` is the node the master chain feeds (defaults to the
// context destination); callers pass a shared final limiter so the MIDI mix, the
// metronome and any backing audio all sum THROUGH one brickwall before the
// hardware, instead of each path hard-clipping the destination independently.
export async function createMidiPlayer(midiBuf, sf2Buf, ctx, output) {
  const out = output || ctx.destination
  // Parse the MIDI ourselves (sync, no worklet round-trip) for the mixer/tempo —
  // seq.getMIDI() goes through the worklet and could hang. Slice so the original
  // stays intact for loadNewSongList (which may transfer/detach it).
  const mid = BasicMIDI.fromArrayBuffer(midiBuf.slice(0))

  midiBoot.stage = 'module worklet'
  await ensureWorklet(ctx)
  midiBoot.stage = 'synth init'
  const synth = new WorkletSynthesizer(ctx)
  await synth.isReady
  // addSoundBank transfers the buffer to the worklet (detaching it). Pass a COPY
  // so the cached soundfont ArrayBuffer stays usable for the next song/player.
  midiBoot.stage = 'sound bank'
  await synth.soundBankManager.addSoundBank(sf2Buf.slice(0), 'main')
  midiBoot.stage = 'audio chain'

  // Phone-class devices: rein the synth in before it starts missing the audio
  // thread's deadline. The defaults (350 voices, cubic hermite resampling) are
  // desktop numbers. 96 voices is more than any of these arrangements sustain,
  // and linear resampling costs a fraction of hermite per sample — both are far
  // cheaper than the stutter of an underrun. Desktop keeps the full quality.
  if (lightAudio) {
    try {
      synth.setSystemParameter('voiceCap', 96)
      synth.setSystemParameter('interpolationType', 0) // 0 = linear, 2 = hermite (default)
    } catch { /* older lib without these parameters: defaults stand */ }
  }

  // Master chain: synth -> busGain -> bass(low-shelf) -> tone(high-shelf) ->
  // glue(gentle comp) -> volGain -> output, with a parallel convolution reverb
  // send tapped post-EQ. busGain is FIXED headroom into the glue comp; the
  // master volume (volGain) sits after it, so turning the volume up does not
  // drive the compressor harder. There is no limiter here: the shared brickwall
  // behind `output` catches tutti peaks. A second, lower one on this bus (plus
  // the make-up gain every DynamicsCompressor applies) lifted the quiet
  // passages and ducked the drums as soon as the guitars came in.
  const BUS_HEADROOM = 0.8
  const busGain = ctx.createGain()
  busGain.gain.value = BUS_HEADROOM
  const volGain = ctx.createGain() // master volume, unity at the 0.8 default
  const bass = ctx.createBiquadFilter()
  bass.type = 'lowshelf'
  bass.frequency.value = 180
  bass.gain.value = 0
  const tone = ctx.createBiquadFilter()
  tone.type = 'highshelf'
  tone.frequency.value = 2500
  tone.gain.value = 0
  const glue = ctx.createDynamicsCompressor()
  glue.threshold.value = -10
  glue.knee.value = 10
  glue.ratio.value = 1.5
  glue.attack.value = 0.012
  glue.release.value = 0.2
  // Convolution reverb (synthetic decaying-noise impulse). Convolving a 2.4 s
  // impulse is the priciest node on the master path, so a phone gets a shorter
  // tail — same effect, a fraction of the work — and the impulse itself (a
  // couple of hundred thousand samples of noise, generated on the main thread)
  // is only built if the send is ever opened.
  const reverb = ctx.createConvolver()
  const reverbSeconds = lightAudio ? 0.9 : 2.4
  let reverbImpulseBuilt = false
  function ensureReverbImpulse() {
    if (reverbImpulseBuilt) return
    reverb.buffer = makeImpulse(ctx, reverbSeconds, 2.6)
    reverbImpulseBuilt = true
  }
  const reverbReturn = ctx.createGain()
  reverbReturn.gain.value = 0 // set by setMasterReverb
  synth.connect(busGain)
  busGain.connect(bass)
  bass.connect(tone)
  tone.connect(glue)
  glue.connect(volGain)
  // NOT patched at build time: setMasterReverb wires it in the first time the
  // send is opened, so a session that never uses it never pays for it.
  let reverbPatched = false
  reverb.connect(reverbReturn)
  reverbReturn.connect(volGain)
  volGain.connect(out)

  // Per-channel VU metering: tap each of the synth's 16 channel outputs with an
  // AnalyserNode (these are visualization-only outputs, separate from the mix
  // above, so they don't double the audio). channelLevel(g) returns an RMS 0..1.
  const analysers = []
  const levelBufs = []
  for (let i = 0; i < 16; i++) {
    const a = ctx.createAnalyser()
    a.fftSize = 256
    a.smoothingTimeConstant = 0.2
    analysers.push(a)
    levelBufs.push(new Float32Array(a.fftSize))
  }
  // Patched in only while the mixer is on screen. These 16 taps are pure
  // visualisation — channelLevel is read from the clock ONLY when the mixer
  // panel is open — but connected they pull audio every render quantum for the
  // life of the engine. That matters because per-node overhead is where Firefox
  // is far more expensive than Chrome, and the stutter reported is Firefox-only
  // on a phone where Chrome is fine. Disconnecting cannot click: nothing here
  // is in the audible path.
  let metering = false
  function setMetering(on) {
    if (on === metering) return
    try {
      if (on) synth.connectIndividualOutputs(analysers)
      else synth.disconnectIndividualOutputs(analysers)
      metering = on
    } catch { /* metering optional */ }
  }
  // The worklet's per-channel outputs WRAP modulo 16 (channel 21 sums into
  // output 5), so an analyser meters its channel PLUS every +16k sibling from
  // a secondary MIDI port (created by channel separation). For those colliding
  // rows the analyser lies — drive their VU from note-on events instead:
  // attack from velocity, exponential decay in channelLevel.
  const evtLevel = new Map() // g -> { v: peak 0..1, t: ms timestamp }
  try {
    synth.eventHandler.addEvent('noteOn', 'vibescore-vu', (e) => {
      const g = e.channel
      const v = Math.min(1, (e.velocity || 0) / 127)
      const cur = evtLevel.get(g)
      if (!cur || v >= cur.v * Math.exp(-(performance.now() - cur.t) / 350)) {
        evtLevel.set(g, { v, t: performance.now() })
      }
    })
  } catch { /* metering optional */ }

  // --- per-channel pedalboard (insert) ---------------------------------------
  // The worklet puts each channel's audio on its own output ((g % 16) + 1);
  // connect() above wired all 17 outputs into busGain, so the mix is their sum.
  // Engaging any pedal re-routes that ONE output through the board
  // (comp/sustain -> drive -> delay, classic guitar order) and back into
  // busGain — a real insert, the dry channel leaves the mix. NOTE: outputs
  // wrap modulo 16, so a board on channel g also processes a port-2 sibling.
  const pedals = new Map() // output index -> node bag (see pedalFor)
  function pedalFor(idx) {
    let p = pedals.get(idx)
    if (!p) {
      const input = ctx.createGain() // stable tap the worklet output feeds
      // comp/sustain stage
      const comp = ctx.createDynamicsCompressor()
      const compMakeup = ctx.createGain()
      // guitar rig: Tube Screamer ('tube' key) then amp sim ('drive' key)
      const ts = createTubeScreamer(ctx)
      const amp = createAmp(ctx)
      // delay stage (dry + feedback echo summed into `out`)
      const delay = ctx.createDelay(2)
      const fb = ctx.createGain()
      const wet = ctx.createGain()
      delay.connect(fb)
      fb.connect(delay)
      delay.connect(wet)
      // reverb stage: a send into a SHARED convolver (see revBus), parallel
      // wet path like the delay
      const revWet = ctx.createGain()
      // modulation stage: one always-running LFO drives three swappable effects
      // (chorus / tremolo / phaser). The active effect is (re)routed between
      // modIn and modOut by buildMod; modDry/modWet blend it against the clean
      // signal by Mix. The LFO->param links are static; only the audio routing
      // of the effect nodes is swapped on a type change.
      const modIn = ctx.createGain()
      const modOut = ctx.createGain()
      const modDry = ctx.createGain()
      const modWet = ctx.createGain()
      modIn.connect(modDry)
      modDry.connect(modOut)
      modWet.connect(modOut)
      const lfo = ctx.createOscillator()
      lfo.type = 'sine'
      lfo.frequency.value = 1.5
      // chorus: LFO-modulated short delay
      const chorusDelay = ctx.createDelay(0.1)
      chorusDelay.delayTime.value = 0.02
      const chorusLfoGain = ctx.createGain()
      chorusLfoGain.gain.value = 0.002
      lfo.connect(chorusLfoGain)
      chorusLfoGain.connect(chorusDelay.delayTime)
      // tremolo: LFO-modulated amplitude
      const tremGain = ctx.createGain()
      tremGain.gain.value = 0.75
      const tremLfoGain = ctx.createGain()
      tremLfoGain.gain.value = 0.25
      lfo.connect(tremLfoGain)
      tremLfoGain.connect(tremGain.gain)
      // phaser: 4 series allpass stages swept by the LFO
      const phaserAp = []
      for (let s = 0; s < 4; s++) {
        const ap = ctx.createBiquadFilter()
        ap.type = 'allpass'
        ap.frequency.value = 1000 // sweep center; LFO stays within (300..1700)
        ap.Q.value = 0.7
        phaserAp.push(ap)
      }
      for (let s = 0; s < 3; s++) phaserAp[s].connect(phaserAp[s + 1])
      const phaserLfoGain = ctx.createGain()
      phaserLfoGain.gain.value = 600
      lfo.connect(phaserLfoGain)
      for (const ap of phaserAp) phaserLfoGain.connect(ap.frequency)
      lfo.start()
      // 3-band EQ: lowshelf(bass) -> peaking(mid) -> highshelf(treble)
      const eqIn = ctx.createBiquadFilter()
      eqIn.type = 'lowshelf'; eqIn.frequency.value = 120
      const eqMid = ctx.createBiquadFilter()
      eqMid.type = 'peaking'; eqMid.frequency.value = 1000; eqMid.Q.value = 1
      const eqOut = ctx.createBiquadFilter()
      eqOut.type = 'highshelf'; eqOut.frequency.value = 4000
      eqIn.connect(eqMid); eqMid.connect(eqOut)
      // volume pedal + dry gain (compensates the energy the wet paths add)
      const vol = ctx.createGain()
      const dry = ctx.createGain()
      const out = ctx.createGain()
      out.connect(busGain)
      p = {
        input, comp, compMakeup, ts, amp, vol, dry,
        modIn, modOut, modDry, modWet, lfo, chorusDelay, chorusLfoGain,
        tremGain, tremLfoGain, phaserAp, phaserLfoGain, modType: null,
        eqIn, eqMid, eqOut,
        delay, fb, wet, revWet, revKey: '', out, routed: false,
      }
      pedals.set(idx, p)
    }
    return p
  }
  // Tear a board down: put the channel back on the dry route, then drop every
  // node so the graph stops processing it. The LFO is stopped (an
  // OscillatorNode is single-use), which is why the bag is deleted rather than
  // parked — pedalFor rebuilds from scratch if the pedal comes back on.
  function destroyPedal(idx) {
    const p = pedals.get(idx)
    if (!p) return
    if (p.routed) {
      // dry route first: never leave the channel with no path to the bus
      try { synth.worklet.connect(busGain, idx) } catch { /* already dry */ }
      try { synth.worklet.disconnect(p.input, idx) } catch { /* already gone */ }
      p.routed = false
    }
    releaseRev(p, idx)
    try { p.lfo.stop() } catch { /* never started */ }
    for (const n of [
      p.input, p.comp, p.compMakeup, ...p.ts.nodes, ...p.amp.nodes, p.vol, p.dry,
      p.modIn, p.modOut, p.modDry, p.modWet, p.lfo, p.chorusDelay, p.chorusLfoGain,
      p.tremGain, p.tremLfoGain, p.phaserLfoGain, p.eqIn, p.eqMid, p.eqOut,
      p.delay, p.fb, p.wet, p.revWet, p.out, ...p.phaserAp,
    ]) {
      try { n.disconnect() } catch { /* already disconnected */ }
    }
    pedals.delete(idx)
  }

  // Shared reverb buses. A convolver with a multi-second stereo impulse is the
  // priciest node on the board; one per channel made the cost grow with every
  // track that engaged the pedal. Channels with the same type + Size bucket now
  // send (through their own revWet = Mix) into ONE convolver, which returns to
  // the master bus. Gain before a convolution equals gain after it, so the mix
  // is unchanged. A bus is dropped when its last channel leaves.
  const revBuses = new Map() // 'type|bucket' -> { conv, users: Set<idx> }
  function acquireRev(p, idx, type, bucket) {
    const key = type + '|' + bucket
    if (p.revKey === key) return
    releaseRev(p, idx)
    let b = revBuses.get(key)
    if (!b) {
      const size = bucket / 12
      const conv = ctx.createConvolver()
      conv.buffer = makeImpulse(ctx, 0.4 + size * 3.6, 2 + size * 1.5, type)
      conv.connect(busGain)
      b = { conv, users: new Set() }
      revBuses.set(key, b)
    }
    b.users.add(idx)
    p.revKey = key
  }
  function releaseRev(p, idx) {
    if (!p.revKey) return
    try { p.revWet.disconnect() } catch { /* not routed */ }
    const key = p.revKey
    const b = revBuses.get(key)
    p.revKey = ''
    if (!b) return
    b.users.delete(idx)
    if (b.users.size) return
    try { b.conv.disconnect() } catch { /* ignore */ }
    b.conv.buffer = null
    revBuses.delete(key)
  }

  // Decode a hand-picked instrument's samples BEFORE it is first played.
  //
  // The sequencer preloads what the MIDI file itself asks for, at load time. An
  // instrument chosen in the mixer is not in that set, and with an .sf3 bank its
  // samples are Ogg — so the first note decodes them inside the worklet, on the
  // audio thread, which is heard as a stutter on the attack. Playing the preset
  // once forces the same decode, at a moment of our choosing.
  //
  // Every key of the 88-key range, because multisampled banks map one sample per
  // key (the Fender Jaguar does). Several velocities, because banks split each
  // key into velocity layers with a different sample per layer: these four land
  // in a distinct layer for both the common quartile split (32/64/96) and the
  // 45/70/95 split. A key modifier with gain 0 makes the priming notes silent
  // without touching the channel's mixer-owned controllers; the voice keeps the
  // gain it was created with, so the modifier can be dropped right after.
  // Each patch is primed once; `id` identifies it.
  const primed = new Set()
  const PRIME_VELOCITIES = [20, 58, 83, 112]
  function primeChannel(g, id) {
    if (!id || primed.has(id)) return
    primed.add(id)
    const km = synth.keyModifierManager
    for (let k = 21; k <= 108; k++) {
      try {
        km.addModifier(g, k, { gain: 0 })
        for (const v of PRIME_VELOCITIES) { synth.noteOn(g, k, v); synth.noteOff(g, k) }
        km.deleteModifier(g, k)
      } catch { /* channel gone */ }
    }
  }

  // Route the active modulation effect between modIn and modWet. Only the
  // effect's audio in/out is swapped; modIn->modDry (the clean blend) and the
  // static LFO->param links survive. Targeted disconnects keep modDry intact.
  function buildMod(p, type) {
    for (const n of [p.chorusDelay, p.phaserAp[3], p.tremGain]) {
      try { n.disconnect(p.modWet) } catch { /* not routed */ }
    }
    for (const n of [p.chorusDelay, p.phaserAp[0], p.tremGain]) {
      try { p.modIn.disconnect(n) } catch { /* not routed */ }
    }
    if (type === 'phaser') { p.modIn.connect(p.phaserAp[0]); p.phaserAp[3].connect(p.modWet) }
    else if (type === 'tremolo') { p.modIn.connect(p.tremGain); p.tremGain.connect(p.modWet) }
    else { p.modIn.connect(p.chorusDelay); p.chorusDelay.connect(p.modWet) }
    p.modType = type
  }
  // (re)wire the board's chain from the enabled stages:
  // comp -> tube screamer -> amp -> mod -> eq -> volume -> dry + (delay wet + reverb wet).
  // (config keys: 'tube' is the Tube Screamer, 'drive' the amp sim)
  function wireBoard(p, cfg) {
    // tear down every inter-stage link. Only STAGE OUTPUTS are disconnected here;
    // stage inputs (modIn, eqIn) keep their internal fan-out (buildMod / the eq
    // series), and their incoming links are torn from the source side. The
    // comp->makeup and delay->fb/wet intra-stage links are rebuilt just below;
    // the TS/amp/eq internals, fb->delay, mod internals are static.
    for (const n of [p.input, p.comp, p.compMakeup, p.ts.output, p.amp.output, p.modOut, p.eqOut, p.vol, p.dry, p.wet, p.delay, p.revWet]) {
      try { n.disconnect() } catch { /* ignore */ }
    }
    p.comp.connect(p.compMakeup)
    p.delay.connect(p.fb)  // feedback loop (fb->delay is static)
    p.delay.connect(p.wet)
    let cur = p.input
    if (cfg.comp && cfg.comp.on) { cur.connect(p.comp); cur = p.compMakeup }
    if (cfg.tube && cfg.tube.on) { cur.connect(p.ts.input); cur = p.ts.output }
    if (cfg.drive && cfg.drive.on) { cur.connect(p.amp.input); cur = p.amp.output }
    if (cfg.mod && cfg.mod.on) { cur.connect(p.modIn); cur = p.modOut }
    if (cfg.eq && cfg.eq.on) { cur.connect(p.eqIn); cur = p.eqOut }
    if (cfg.vol && cfg.vol.on) { cur.connect(p.vol); cur = p.vol }
    cur.connect(p.dry)
    p.dry.connect(p.out) // dry-through (gain compensates the wet energy)
    if (cfg.delay && cfg.delay.on) { cur.connect(p.delay); p.wet.connect(p.out) }
    if (cfg.reverb && cfg.reverb.on && p.revKey) { cur.connect(p.revWet); p.revWet.connect(revBuses.get(p.revKey).conv) }
  }

  midiBoot.stage = 'sequencer'
  const seq = new Sequencer(synth, { skipToFirstNoteOn: false })
  seq.loadNewSongList([{ binary: midiBuf }])
  seq.pause() // don't auto-start; wait for an explicit play()
  midiBoot.stage = ''

  // Channels actually used by the file (across all ports), for the mixer. GP
  // helper tracks (named "@$Chords$@", "@$Strumming$@") are comping/strum guides,
  // not real instruments — drop them from the mixer and mute their channels so
  // they neither show as rows nor sound. A channel shared with a real track is
  // kept (only channels used exclusively by helper tracks are dropped).
  const offsets = mid.portChannelOffsetMap || []
  const isHelper = (t) => typeof t.name === 'string' && t.name.startsWith('@$')
  const realSet = new Set()
  const helperSet = new Set()
  for (const t of (mid.tracks || [])) {
    const base = offsets[t.port] || 0
    const target = isHelper(t) ? helperSet : realSet
    for (const ch of (t.channels || [])) target.add(base + ch)
  }
  const channels = [...realSet].sort((a, b) => a - b)
  // rows whose analyser output is shared with a modulo-16 sibling: their real
  // meter can't be trusted (it sums both), so they use the event-driven VU.
  const vuCollide = new Set()
  {
    const mods = new Set()
    for (const g of channels) if (g >= 16) mods.add(g % 16)
    for (const g of channels) if (g >= 16 || mods.has(g % 16)) vuCollide.add(g)
  }
  // channels only helper tracks touch — muted after load so they stay silent.
  const mutedChannels = [...helperSet].filter((g) => !realSet.has(g))
  // GP/MuseScore track name per channel (e.g. "Lead Guitar 1", "Drums"), so the
  // mixer can label rows by their real part instead of just the GM instrument.
  const trackNames = {}
  for (const t of (mid.tracks || [])) {
    if (isHelper(t)) continue
    const base = offsets[t.port] || 0
    const nm = (t.name || '').trim()
    if (!nm) continue
    for (const ch of (t.channels || [])) { const g = base + ch; if (!trackNames[g]) trackNames[g] = nm }
  }
  // First program-change per channel, read straight from the file, so instrument
  // names show immediately (no need to play first). status 0xC0 = programChange.
  const program = {}
  for (const t of (mid.tracks || [])) {
    const base = offsets[t.port] || 0
    for (const ev of (t.events || [])) {
      if ((ev.statusByte & 0xf0) === 0xc0) {
        const g = base + (ev.statusByte & 0x0f)
        if (program[g] == null) program[g] = ev.data[0]
      }
    }
  }
  const channelName = (g) => {
    if ((g % 16) === 9) return 'Drums'
    const p = program[g]
    return (p != null && GM_NAMES[p]) || 'Channel ' + (g + 1)
  }
  // Initial tempo: derive it from the file's own tick->seconds map (the duration
  // of the first quarter note). BasicMIDI inserts a synthetic 120 BPM default at
  // tick 0 alongside the real event, so reading tempoChanges directly is unreliable.
  const beatSec = mid.midiTicksToSeconds(mid.timeDivision || 480)
  const midiBpm = beatSec > 0 ? 60 / beatSec : 120

  // combined key shift (global transpose + per-channel octave), drums excluded
  let transposeAll = 0
  const chOct = {}
  function applyKeyShift(g) {
    const c = synth.midiChannels[g]
    if (!c) return
    c.setSystemParameter('keyShift', (g % 16) === 9 ? 0 : transposeAll + (chOct[g] || 0) * 12)
  }

  // Secondary soundfonts loaded as extra banks so a channel can play an instrument
  // from a DIFFERENT font than the main one. Each font gets a unique bankOffset; a
  // preset at its own bank B is then addressed by MIDI bank-select (B + offset).
  // The main font is the 'main' bank at offset 0. Offsets start high to avoid
  // colliding with the GM banks (0..~20, 128 = drums) the main font/file use.
  const fontOffsets = new Map() // font name -> bankOffset (0 = main)
  let nextOffset = 64
  async function addFont(name, buf) {
    if (fontOffsets.has(name)) return fontOffsets.get(name)
    const offset = nextOffset
    nextOffset += 8
    // addSoundBank transfers the buffer to the worklet (detaching it) — pass a copy.
    await synth.soundBankManager.addSoundBank(buf.slice(0), 'sf:' + name, offset)
    fontOffsets.set(name, offset)
    return offset
  }

  // A mixer-owned controller: set it, then lock it. Every seek (and so every
  // loop) makes the sequencer reset the controllers and replay the file's own
  // CCs, which would silently undo the mixer's value.
  function setLockedCC(g, cc, v) {
    const c = synth.midiChannels[g]
    if (!c) return
    c.lockController(cc, false)
    synth.controllerChange(g, cc, Math.max(0, Math.min(127, v | 0)))
    c.lockController(cc, true)
  }

  return {
    synth,
    seq,
    channels,
    mutedChannels, // helper-track channels to keep muted (not shown in the mixer)
    midiBpm,
    ppq: mid.timeDivision,
    // tick -> seconds on the file's own timeline (accounts for tempo changes).
    ticksToSeconds(ticks) { return mid.midiTicksToSeconds(ticks) },
    get duration() { return seq.duration || mid.duration || 0 },
    // Waveform-like 0..1 envelope of the song for the seek bar when there is no
    // audio to draw (pure MIDI), n buckets over the file's own timeline.
    noteEnvelope(n) { return noteEnvelope(mid, n) },
    // Authoritative playback time (audio-clock based). Use for sync/warp/loop
    // logic that must line up with the MP3 overrides.
    get currentTime() { return seq.currentTime },
    // Smoothed playback time for VISUALS ONLY: seq.currentTime advances in the
    // worklet's coarse steps (audio-block cadence), which makes a per-frame cursor
    // stutter. currentHighResolutionTime interpolates it with performance.now(),
    // correcting slowly toward the audio clock. Stateful — read once per frame.
    get visualTime() { return seq.currentHighResolutionTime },
    setLoop(on) { seq.loopCount = on ? -1 : 0 }, // -1 = infinite
    setTempo(rate) { seq.playbackRate = Math.max(0.25, Math.min(3, rate || 1)) },
    // Master mastering controls. Gain is applied after the glue comp; reverb/
    // chorus scale the synth's built-in effect buses (1 = 100%).
    setMasterGain(v) { volGain.gain.value = Math.max(0, v == null ? BUS_HEADROOM : v) / BUS_HEADROOM },
    // Master reverb knob drives BOTH reverbs: the convolution wet and the
    // synth's internal reverb (fed by the per-channel CC91 sends), so zero
    // really is dry. At zero the convolver is unpatched from the bus, not
    // just muted: a ConvolverNode keeps convolving its 2.4 s impulse every
    // quantum whatever its return gain is, and that is the single most
    // expensive node in the master chain. Reconnecting on the way back up loses
    // the tail, which is inaudible from a send that was at zero.
    setMasterReverb(v) {
      synth.setSystemParameter('reverbGain', Math.max(0, v || 0))
      const gain = Math.max(0, (v || 0) * 0.35)
      reverbReturn.gain.value = gain
      const want = gain > 0
      if (want === reverbPatched) return
      try {
        if (want) { ensureReverbImpulse(); tone.connect(reverb) }
        else tone.disconnect(reverb)
        reverbPatched = want
      } catch { /* leave the patch as-is if the graph rejects it */ }
    },
    setMasterChorus(v) { synth.setSystemParameter('chorusGain', Math.max(0, v || 0)) },
    // Master tone / bass: knob 0..127 (64 = neutral) -> shelf gain ±18 dB.
    setMasterTone(v) { tone.gain.value = ((Math.max(0, Math.min(127, v)) - 64) / 64) * 18 },
    setMasterBass(v) { bass.gain.value = ((Math.max(0, Math.min(127, v)) - 64) / 64) * 18 },
    // Per-channel effect SENDS via MIDI CC (91 = reverb depth, 93 = chorus depth),
    // 0..127. Lets each mixer row dial its own reverb into the master reverb bus.
    setChannelReverb(g, v) { setLockedCC(g, 91, v) },
    setChannelChorus(g, v) { setLockedCC(g, 93, v) },
    // Brightness = low-pass filter cutoff (CC74) and "harmonic content"/resonance
    // (CC71). 64 = neutral; lower darkens, higher opens up. Useful to make weak
    // voice/pad patches cut through. Decay (CC72 release) lengthens note tails.
    // Pedalboard insert on a channel. cfg (all knobs 0..100):
    //   { comp:  { on, amount, sustain },
    //     drive: { on, model, drive (gain), tone, level (50 = unity) } — amp sim,
    //     tube:  { on, drive, tone, level (50 = unity) } — Tube Screamer,
    //     mod:   { on, type: 'chorus'|'tremolo'|'phaser', rate, depth, mix },
    //     eq:    { on, bass, mid, treble (50 = flat, +/-15 dB) },
    //     vol:   { on, level (50 = unity, up to 2x) },
    //     delay: { on, time, fb, mix },
    //     reverb:{ on, type: 'hall'|'plate'|'spring', size, mix } }
    // null / all-off restores the dry routing.
    setChannelPedal(g, cfg) {
      const idx = (g % 16) + 1
      const c = cfg || {}
      // Is ANY stage engaged? Decided up front so an unengaged channel never
      // builds a board at all. applyMidiMix calls this for EVERY mixer row on
      // every song load, and the board is ~35 nodes including a started LFO.
      // Those idle boards were not burning per-quantum DSP (with no wireBoard
      // call nothing was reachable from the destination), but they did allocate
      // a full band's worth of nodes and leave one running OscillatorNode per
      // channel alive for the life of the engine.
      const on = !!((c.drive && c.drive.on) || (c.comp && c.comp.on) ||
        (c.tube && c.tube.on) || (c.mod && c.mod.on) || (c.eq && c.eq.on) ||
        (c.vol && c.vol.on) || (c.delay && c.delay.on) || (c.reverb && c.reverb.on))
      // Off and never built: the channel is already dry-routed, nothing to do.
      if (!on && !pedals.has(idx)) return
      // Off with a board standing: restore the dry route and tear it down, so an
      // unengaged channel costs exactly nothing again.
      if (!on) { destroyPedal(idx); return }
      const p = pedalFor(idx)
      const k01 = (v, d) => Math.max(0, Math.min(1, (v == null ? d : v) / 100))
      if (c.drive && c.drive.on) p.amp.set(c.drive)
      if (c.comp && c.comp.on) {
        const a = k01(c.comp.amount, 50)   // squash: threshold down, ratio up
        const s = k01(c.comp.sustain, 40)  // tail: longer release + more makeup
        p.comp.threshold.value = -12 - a * 28
        p.comp.ratio.value = 2 + a * 10
        p.comp.knee.value = 12
        p.comp.attack.value = 0.004
        p.comp.release.value = 0.1 + s * 0.5
        // conservative auto-makeup: engaging the pedal must not read as louder
        p.compMakeup.gain.value = Math.pow(10, (a * 4 + s * 2) / 20)
      }
      if (c.tube && c.tube.on) p.ts.set(c.tube)
      if (c.mod && c.mod.on) {
        const type = c.mod.type || 'chorus'
        if (p.modType !== type) buildMod(p, type)
        p.lfo.frequency.value = 0.1 + k01(c.mod.rate, 40) * 7.9 // 0.1 .. 8 Hz
        const depth = k01(c.mod.depth, 50)
        const mix = k01(c.mod.mix, 35)
        p.modDry.gain.value = 1 - mix
        p.modWet.gain.value = mix
        if (type === 'phaser') p.phaserLfoGain.gain.value = depth * 700 // sweep width (center 1 kHz)
        else if (type === 'tremolo') { p.tremGain.gain.value = 1 - depth * 0.5; p.tremLfoGain.gain.value = depth * 0.5 }
        else p.chorusLfoGain.gain.value = depth * 0.003 // +/- delay swing (s)
      }
      if (c.eq && c.eq.on) {
        const dB = (v, d) => (((v == null ? d : v) - 50) / 50) * 15 // 50 = flat, +/-15 dB
        p.eqIn.gain.value = dB(c.eq.bass, 50)
        p.eqMid.gain.value = dB(c.eq.mid, 50)
        p.eqOut.gain.value = dB(c.eq.treble, 50)
      }
      if (c.vol && c.vol.on) {
        p.vol.gain.value = k01(c.vol.level, 50) * 2 // 0..2x, 50 = unity
      }
      let wetSum = 0
      if (c.delay && c.delay.on) {
        p.delay.delayTime.value = 0.06 + Math.pow(k01(c.delay.time, 45), 1.6) * 0.74 // 60 ms .. 800 ms
        p.fb.gain.value = k01(c.delay.fb, 35) * 0.65
        p.wet.gain.value = k01(c.delay.mix, 35) * 0.9
        wetSum += p.wet.gain.value
      }
      if (c.reverb && c.reverb.on) {
        const size = k01(c.reverb.size, 50)
        const rtype = c.reverb.type || 'hall'
        acquireRev(p, idx, rtype, Math.round(size * 12)) // switches bus on Size/type moves
        p.revWet.gain.value = k01(c.reverb.mix, 35) * 0.9
        wetSum += p.revWet.gain.value
      } else releaseRev(p, idx)
      // gain staging: the wet paths ADD energy on top of the dry signal, so the
      // dry level backs off as wets stack — engaging more pedals must not read
      // as simply louder.
      p.dry.gain.value = 1 / (1 + 0.6 * wetSum)
      try {
        wireBoard(p, c)
        if (!p.routed) {
          synth.worklet.disconnect(busGain, idx)
          synth.worklet.connect(p.input, idx)
          p.routed = true
        }
      } catch { /* routing left as-is if the graph rejects it */ }
    },
    setChannelBrightness(g, v) { setLockedCC(g, 74, v) },
    setChannelDecay(g, v) { setLockedCC(g, 72, v) },
    // Output level (0..1) of a channel, for a VU meter. Uses peak amplitude with
    // a perceptual (sqrt) curve. Channels whose worklet output collides with a
    // modulo-16 sibling (secondary-port channels and their <16 twins) use the
    // event-driven level instead — their analyser would show BOTH channels.
    setMetering,
    channelLevel(g) {
      if (vuCollide.has(g)) {
        const s = evtLevel.get(g)
        if (!s) return 0
        // ~1s visual tail on a held note, quick fade after
        return Math.min(1, Math.sqrt(s.v) * 1.1) * Math.exp(-(performance.now() - s.t) / 700)
      }
      const a = analysers[g]
      if (!a) return 0
      const buf = levelBufs[g]
      a.getFloatTimeDomainData(buf)
      let peak = 0
      for (let k = 0; k < buf.length; k++) {
        const v = Math.abs(buf[k])
        if (v > peak) peak = v
      }
      return Math.min(1, Math.sqrt(peak) * 1.25)
    },
    // Mixer rows. Names come from the file's program changes (instant); mute/gain
    // are read live from the synth's channel state.
    channelInfo() {
      return channels.map((g) => {
        const sp = synth.midiChannels[g] && synth.midiChannels[g].systemParameters
        return {
          g,
          name: channelName(g),
          trackName: trackNames[g] || channelName(g),
          drum: (g % 16) === 9,
          muted: !!(sp && sp.isMuted),
          gain: sp && typeof sp.gain === 'number' ? sp.gain : 1,
        }
      })
    },
    setMute(g, m) { const c = synth.midiChannels[g]; if (c) c.setSystemParameter('isMuted', m) },
    setVolume(g, v) { const c = synth.midiChannels[g]; if (c) c.setSystemParameter('gain', Math.max(0, v)) },
    // Stereo pan, -1 (left) .. 1 (right).
    setPan(g, v) { const c = synth.midiChannels[g]; if (c) c.setSystemParameter('pan', Math.max(-1, Math.min(1, v || 0))) },
    // Override the channel's instrument (GM program 0..127) on the MAIN font,
    // locked like setChannelPatch so a seek (which replays the file's program
    // changes) cannot revert it. clearChannelPatch unlocks.
    setProgram(g, p) {
      const c = synth.midiChannels[g]
      if (c) c.setSystemParameter('presetLock', false)
      synth.programChange(g, Math.max(0, Math.min(127, p | 0)))
      if (c) c.setSystemParameter('presetLock', true)
    },
    primeChannel,
    // Load a secondary soundfont as an extra bank (idempotent); returns its offset.
    // NOTE: adding a bank triggers a full synth reset (spessasynth re-resolves every
    // channel), so the caller must re-apply the whole mix afterwards.
    addFont,
    hasFont(name) { return name === 'main' || fontOffsets.has(name) },
    fontOffset(name) { return fontOffsets.get(name) || 0 },
    // Point a channel at a specific preset (bank/program) of a loaded font: select
    // the font's bank (its own bank + offset) then the program, and LOCK the preset
    // so the MIDI file's own program-changes can't revert it mid-playback.
    setChannelPatch(g, bankMSB, bankLSB, programNum, offset) {
      const c = synth.midiChannels[g]
      if (c) c.setSystemParameter('presetLock', false)
      synth.controllerChange(g, 0, Math.max(0, Math.min(127, (bankMSB | 0) + (offset | 0))))
      synth.controllerChange(g, 32, Math.max(0, Math.min(127, bankLSB | 0)))
      synth.programChange(g, Math.max(0, Math.min(127, programNum | 0)))
      if (c) c.setSystemParameter('presetLock', true)
      applyKeyShift(g)
    },
    // Drop a channel back to its file/GM instrument on the main font (unlock + reset
    // bank-select to 0 + restore the file's original program).
    clearChannelPatch(g) {
      const c = synth.midiChannels[g]
      if (c) c.setSystemParameter('presetLock', false)
      synth.controllerChange(g, 0, 0)
      synth.controllerChange(g, 32, 0)
      synth.programChange(g, program[g] != null ? program[g] : 0)
      applyKeyShift(g)
    },
    // The file's own program for a channel (0..127, or 0 if none / drums).
    programOf(g) { return program[g] != null ? program[g] : 0 },
    gmNames: GM_NAMES,
    // keyShift per channel combines the global transpose with a per-channel octave
    // shift. Drums ignore both (it would change which drum plays).
    setTranspose(semitones) { transposeAll = Math.round(semitones || 0); for (const g of channels) applyKeyShift(g) },
    setOctave(g, oct) { chOct[g] = oct | 0; applyKeyShift(g) },
    play() { seq.play() },
    pause() { seq.pause() },
    stop() { seq.pause(); seq.currentTime = 0 },
    destroy() {
      try { seq.pause() } catch { /* ignore */ }
      try { synth.eventHandler.removeEvent('noteOn', 'vibescore-vu') } catch { /* ignore */ }
      try { synth.disconnectIndividualOutputs(analysers) } catch { /* ignore */ }
      // Boards go first, while the synth still exists: destroyPedal stops each
      // LFO and drops every stage. The old inline loop missed the modulation and
      // EQ nodes and never stopped the oscillators, so each song swap left a
      // running LFO behind.
      for (const idx of [...pedals.keys()]) destroyPedal(idx)
      try { synth.destroy() } catch { /* ignore */ }
      for (const n of [busGain, bass, tone, glue, reverb, reverbReturn, volGain]) {
        try { n.disconnect() } catch { /* ignore */ }
      }
      for (const a of analysers) {
        try { a.disconnect() } catch { /* ignore */ }
      }
    },
  }
}

// Seek-bar envelope from the notes themselves: 60% attacks (squared velocity of
// each note-on) + 40% held notes (velocities sounding in the bucket), drums
// counted half, lightly smoothed, then contrast-stretched between the 5th and
// 98th percentile with a small floor so quiet passages still show a bar.
function noteEnvelope(mid, n) {
  const dur = mid.duration || 0
  if (!(dur > 0) || !(n > 0)) return []
  const ons = new Float32Array(n)
  const held = new Float32Array(n)
  const bucket = (t) => Math.min(n - 1, Math.max(0, Math.floor((t / dur) * n)))
  for (const track of mid.tracks) {
    const open = new Map() // channel*128+note -> [start seconds, velocity]
    for (const e of track.events) {
      const type = e.statusByte & 0xf0
      if (type !== 0x90 && type !== 0x80) continue
      const ch = e.statusByte & 0x0f
      const key = ch * 128 + e.data[0]
      const t = mid.midiTicksToSeconds(e.ticks)
      const w = ch === 9 ? 0.5 : 1
      if (type === 0x90 && e.data[1] > 0) {
        const v = e.data[1] / 127
        ons[bucket(t)] += v * v * w
        open.set(key, [t, v])
      } else if (open.has(key)) {
        const [t0, v] = open.get(key)
        open.delete(key)
        const a = bucket(t0)
        const b = Math.max(a + 1, Math.floor((t / dur) * n))
        for (let i = a; i < Math.min(b, n); i++) held[i] += v * w
      }
    }
  }
  let mo = 0, mh = 0
  for (let i = 0; i < n; i++) { if (ons[i] > mo) mo = ons[i]; if (held[i] > mh) mh = held[i] }
  const mix = new Float32Array(n)
  for (let i = 0; i < n; i++) mix[i] = 0.6 * (mo ? ons[i] / mo : 0) + 0.4 * (mh ? held[i] / mh : 0)
  const sm = new Float32Array(n)
  for (let i = 0; i < n; i++) {
    let sum = 0, c = 0
    for (let k = Math.max(0, i - 2); k <= Math.min(n - 1, i + 2); k++) { sum += mix[k]; c++ }
    sm[i] = sum / c
  }
  const sorted = Array.from(sm).sort((x, y) => x - y)
  const lo = sorted[Math.floor(0.05 * n)]
  const hi = sorted[Math.floor(0.98 * n)] || 1
  const floor = 0.08
  return Array.from(sm, (v) => floor + (1 - floor) * Math.min(1, Math.max(0, (v - lo) / ((hi - lo) || 1))))
}
