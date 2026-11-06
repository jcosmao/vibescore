import { computed, reactive } from 'vue'
import { PitchShifter } from 'soundtouchjs'
import { updateBackingTrack } from '../api.js'

// MP3 channel overrides: a backing stem bound to a MIDI channel replaces that
// channel during MIDI playback (the synth channel is muted in applyMidiMix, the
// MP3 plays in sync on the SAME actx clock). The MIDI sequencer is the master
// clock; every seek / tempo change re-anchors the MP3.
export function createOverrides(pb) {
  // Channel OVERRIDES: a track bound to a MIDI channel replaces that channel during
  // MIDI playback (mutes it, plays its MP3 in sync). Bindings live in LOCAL reactive
  // state (not the props.song object, whose deep-reactivity we can't rely on), seeded
  // once from the server's midi_channel/offset and owned locally thereafter.
  const overrideCh = reactive({})   // tid -> MIDI channel g (bound override)
  const seededOverride = new Set()  // tids already seeded from server data
  const isOverrideTid = (tid) => overrideCh[tid] != null
  // A bound track stays a FIRST-CLASS backing stem (plays + shows in 'track' mode);
  // binding only ADDS a MIDI-channel role. So backing stems = all tracks. Tracks not
  // yet bound to any channel are the candidates for a new override.
  const overrideCandidates = computed(() => pb.tracks.value.filter((t) => t && overrideCh[t.id] == null))
  const overrideOf = computed(() => {
    const m = new Map()
    for (const t of pb.tracks.value) if (t && overrideCh[t.id] != null) m.set(overrideCh[t.id], t)
    return m
  })

  const overrideNodes = new Map() // g -> AudioBufferSourceNode | PitchShifter
  // Overrides get their OWN bus (not the backing masterGain): it rides the MIDI
  // master volume so song mute/volume applies to the MP3 like to the synth, and
  // each stem gets a loudness MAKEUP gain — stem exports are usually mixed well
  // below the synth's mastered level, so at unity they're inaudible next to it.
  const ovrGains = new Map()  // tid -> GainNode (override role; trackVol × makeup)
  const ovrMakeup = new Map() // tid -> auto loudness makeup (≥1, computed at decode)
  function ensureOvrBus() {
    if (!pb.ovrBus) {
      pb.ovrBus = pb.ensureCtx().createGain()
      pb.ovrBus.gain.value = pb.midiFx.gain
      pb.ovrBus.connect(pb.masterIn)
    }
    return pb.ovrBus
  }
  function ovrGainValue(tid) {
    const v = pb.trackVol[tid] == null ? 1 : pb.trackVol[tid]
    return Math.max(0, v) * (ovrMakeup.get(tid) || 1)
  }
  function ovrGainFor(tid) {
    let g = ovrGains.get(tid)
    if (!g) { g = pb.ensureCtx().createGain(); g.connect(ensureOvrBus()); ovrGains.set(tid, g) }
    g.gain.value = ovrGainValue(tid)
    return g
  }
  function stopOverride(g) {
    const n = overrideNodes.get(g)
    if (n) {
      try { if (n.stop) n.stop() } catch (e) { /* already stopped */ }
      try { n.disconnect() } catch (e) { /* already gone */ }
      overrideNodes.delete(g)
    }
  }
  function stopOverrides() { for (const g of [...overrideNodes.keys()]) stopOverride(g); pb.ovAnchor = null }
  // (re)start every audible override anchored to the current MIDI position.
  // Alignment goes THROUGH the song's backing sync map: the MP3's audio-time for
  // the current bar is indexToTime(fractional play-order bar), so any offset /
  // section markers / tempo the user set for the backing stems apply here too.
  // `atMidiT` overrides the anchor position: right after a seek the sequencer's
  // currentTime getter still returns the OLD position (the setter round-trips
  // through the worklet), so callers that just seeked MUST pass their target —
  // anchoring on the stale getter can land past the buffer end and silently
  // skip the override.
  function startOverrides(atMidiT) {
    stopOverrides()
    if (pb.source.value !== 'midi' || !pb.midiPlayer || !pb.playing.value || !pb.actx) return
    if (!overrideOf.value.size) return
    const anySolo = pb.midiSoloSet.size > 0
    const rate = (pb.midiTempo.value > 0 && pb.midiBpm.value > 0) ? pb.midiTempo.value / pb.midiBpm.value : 1
    // Use the backing sync map (offset / markers / trackBpm) to place the MP3, so
    // overrides follow the same grid the standalone stems do. Fall back to the raw
    // MIDI clock when there's no usable backing tempo (keeps it audible + roughly aligned).
    const tb = pb.trackBpm.value
    const useSync = tb > 0 && isFinite(tb)
    // With the tempo-map warp the sequencer itself follows the audio timeline, so
    // the MP3 plays at the plain user speed. Without a usable map, fall back to the
    // old constant-ratio guess (midiBpm/trackBpm) so it stays roughly aligned.
    const bpmRatio = useSync ? pb.midiBpm.value / tb : 1
    const effRate = pb.warpActive() ? rate : rate * bpmRatio
    // only pitch-stretch on a real deviation (or a transposition to apply);
    // otherwise the reliable buffer path.
    const semis = pb.transposeSemis()
    const stretch = Math.abs(effRate - 1) > 0.02 || semis !== 0
    // audio time (seconds into the MP3) that lines up with where the MIDI is now
    const pos = atMidiT != null ? atMidiT : pb.midiPlayer.currentTime
    let audioAt = useSync ? pb.indexToTime(pb.midiFracIndex(pos)) : pos
    if (!isFinite(audioAt)) audioAt = pos
    const lead = 0.06 // shared start lead so the MP3 lines up with the sequencer
    const when = pb.actx.currentTime + lead
    for (const [g, t] of overrideOf.value) {
      // audible iff the channel would sound without the override (user mute + solo)
      if (pb.midiMute.has(g) || (anySolo && !pb.midiSoloSet.has(g))) continue
      const buf = pb.buffers.get(t.id)
      if (!buf) continue
      if (stretch) {
        if (audioAt >= buf.duration || audioAt < 0) continue
        const sh = new PitchShifter(pb.actx, buf, 4096)
        sh.tempo = effRate; sh.pitch = 1
        if (semis) sh.pitchSemitones = semis // follow the chart's transposition
        sh.percentagePlayed = Math.max(0, Math.min(0.999999, audioAt / buf.duration))
        sh.connect(ovrGainFor(t.id))
        overrideNodes.set(g, sh)
        // shifter starts eating the buffer immediately at `effRate`
        pb.ovAnchor = { ctxT: pb.actx.currentTime, audioAt, rate: effRate }
      } else {
        const a = audioAt + lead // audio ≈ 1×wall here; MIDI advances `lead`s before `when`
        if (a >= buf.duration) continue
        const src = pb.actx.createBufferSource()
        src.buffer = buf
        src.connect(ovrGainFor(t.id))
        src.start(when, Math.max(0, a))
        overrideNodes.set(g, src)
        // buffer source plays at exactly 1× from position `a` at ctx time `when`
        pb.ovAnchor = { ctxT: when, audioAt: a, rate: 1 }
      }
    }
  }
  // re-anchor overrides after a live seek / loop jump / tempo change (MIDI
  // source). Callers that just seeked pass the seek target (see startOverrides).
  function resyncOverrides(atMidiT) { if (pb.source.value === 'midi' && pb.playing.value) startOverrides(atMidiT) }

  // --- bind an EXISTING backing stem to a MIDI channel ------------------------
  // Override reuses an already-uploaded backing stem: binding sets its
  // midi_channel so it replaces that channel's synth sound during MIDI playback.
  // Unbinding returns it to the standalone backing-tracks panel. No new upload.
  function bindOverride(g, tid) {
    if (pb.trackById.value[tid] == null) return
    seededOverride.add(tid)     // local state now owns this binding
    overrideCh[tid] = g         // reactive → mutes the channel + starts the MP3 if playing
    pb.ensureBuffer(tid)        // decode on demand in case it wasn't loaded yet
    // no explicit mixer refresh: usePlayback watches overrideOf and re-applies it
    if (!pb.pubTok && pb.props.songId != null) updateBackingTrack(pb.props.songId, tid, { midi_channel: g }).catch(() => {})
  }
  function unbindOverride(tid) {
    delete overrideCh[tid]      // reactive → unmutes the channel, stops the MP3
    if (!pb.pubTok && pb.props.songId != null) updateBackingTrack(pb.props.songId, tid, { midi_channel: null }).catch(() => {})
  }

  // Reset the per-song override bindings on a song swap (global-player singleton).
  // The audio nodes are already stopped by the player's teardown (stopOverrides via
  // stopMidi + destroyBacking); this drops the stale bindings + gain maps so the new
  // song re-seeds its own from the deep backing-tracks watch.
  function resetOverridesSong() {
    for (const k in overrideCh) delete overrideCh[k]
    seededOverride.clear()
    overrideNodes.clear()
    ovrGains.clear()
    ovrMakeup.clear()
  }

  return {
    overrideCh, seededOverride, isOverrideTid, overrideCandidates, overrideOf,
    overrideNodes, ovrGains, ovrMakeup, ovrGainValue,
    stopOverrides, startOverrides, resyncOverrides,
    bindOverride, unbindOverride, resetOverridesSong,
  }
}
