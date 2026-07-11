import { computed, reactive, ref, watch, onMounted, onUnmounted } from 'vue'
import { guess } from 'web-audio-beat-detector'
import { PitchShifter } from 'soundtouchjs'
import { addBackingTrack, deleteBackingTrack, updateBackingTrack, reorderBackingTracks, setBackingSync, backingTrackAudioUrl } from './api.js'
import { uploadMidi, deleteMidi, generateMidi, songMidiUrl, fetchSoundfont, setMidiMix, soundfontInfo, selectSoundfont, prefetchSoundfont, soundfontPresets, fetchSoundfontByName } from './api.js'
import { listChannelPresets, saveChannelPreset, deleteChannelPreset } from './api.js'
import { fetchPublicSoundfont, publicMidiUrl, publicBackingAudioUrl } from './api.js'
import { createMidiPlayer, GM_NAMES } from './midiPlayer.js'

// Brickwall safety curve for the final WaveShaper: unity for small signals, a
// soft tanh knee above ±0.7, hard ceiling at ±~0.93. The shared limiter does the
// musical level control; this only catches transients that slip past it so the
// summed mix (MIDI + metronome + backing) can NEVER hard-clip the destination at
// ±1 — that hard clip is exactly the "saturé" distortion. No makeup gain (slope
// at 0 is 1), so it is transparent until something would otherwise overload.
function makeSafetyCurve() {
  const n = 2048
  const curve = new Float32Array(n)
  const t = 0.7 // soft-knee threshold
  for (let i = 0; i < n; i++) {
    const x = (i / (n - 1)) * 2 - 1
    const a = Math.abs(x)
    curve[i] = a <= t ? x : Math.sign(x) * (t + (1 - t) * Math.tanh((a - t) / (1 - t)))
  }
  return curve
}

// usePlayback owns the whole playback subsystem of the song sheet: the synth
// engine, the real backing-track player, the metronome, transport state and
// keyboard navigation. It is intentionally split out of SongSheet.vue so the
// component itself only orchestrates rendering.
//
// `view` is the (transposed) song computed, `meta` its metadata computed. The
// returned refs/functions are destructured in SongSheet's <script setup> so the
// template binds them exactly as before.
export function usePlayback({ props, view, meta, emit }) {
  // Two playback sources: a real backing track (audio, uses `trackBpm` for the
  // mapping/metronome) or a per-song MIDI file (spessasynth). The metronome is
  // independent and can play over either. (The old generated-drone "synth" source
  // was removed — imported songs use MIDI/track; the drone now lives in /create.)
  const playing = ref(false)
  const source = ref('midi')    // 'track' | 'midi'
  const bpm = ref(90)           // generic tempo fallback (no dedicated source)
  const trackBpm = ref(120)     // backing-track tempo (metronome + time↔bar mapping)
  // Playback tempo factor (1 = original). Pitch-preserving: the audio is stretched
  // by SoundTouch, NOT resampled, so pitch stays put. `trackBpm`/offset/markers all
  // describe the ORIGINAL audio timeline and are unaffected by `speed`.
  const speed = ref(1)
  let curSpeed = 1              // speed captured when the running stems were started
  // Tempo snapshots ("tabs"): the original is implicit; user variants store a name
  // + speed only. Persisted inside backing_sync (no schema change).
  const variants = ref([])      // [{ id, name, speed }]
  const activeVariant = ref('original')
  const metronome = ref(false)
  const autoscroll = ref(true)
  const startBar = ref(0)
  const currentBar = ref(0)
  // Fraction [0,1) of the way through currentBar, for the tab cursor (smooth glide
  // between bars). Updated by whichever playback loop is active.
  const playheadFrac = ref(0)
  // Play-order bar index (0-based, matches the GP master-bar / tab beat index),
  // distinct from currentBar which is the displayed absBar. Drives the tab cursor.
  const currentBarIdx = ref(0)
  // Loop region (shared across synth/track/midi). loopStart/loopEnd are absBars,
  // inclusive; the loop runs from the start of loopStart to the start of the bar
  // AFTER loopEnd. In-memory only (a practice tool, not persisted).
  const loopEnabled = ref(false)
  const loopStart = ref(0)
  const loopEnd = ref(0)
  const hasLoop = computed(() => loopEnabled.value && loopEnd.value >= loopStart.value)
  // Public read-only share: when set, all data is fetched via /api/public/<token>
  // and every write (mix persist, midi generate, soundfont switch) is disabled.
  const pubTok = props.publicToken || ''
  // Patterns (bass/drum exercises) always loop and never stop on their own.
  const isPattern = computed(() => props.song && props.song.category === 'pattern')
  // keep MIDI playback pitch in step with the (semitone) chart transposition;
  // the backing audio follows too (SoundTouch pitch-shift), so restart live
  // stems / re-anchor overrides for the new key.
  watch(() => props.song && props.song.transpose, (n) => {
    if (midiPlayer) midiPlayer.setTranspose(n || 0)
    if (playing.value && usingBacking) { startSources(currentPos()); resyncClicks() }
    resyncOverrides()
  })
  function setLoopRegion(a, b) {
    loopStart.value = Math.min(a, b)
    loopEnd.value = Math.max(a, b)
    loopEnabled.value = true
  }
  function clearLoop() { loopEnabled.value = false }
  function toggleLoop() {
    if (loopEnd.value < loopStart.value) return
    loopEnabled.value = !loopEnabled.value
  }
  // track/midi read the loop region live in their rAF clocks, so no restart is
  // needed when it changes.
  // single config panel: metronome settings, or the backing mixer when
  // source==='track', or the MIDI mixer when source==='midi'.
  const cfgOpen = ref(false)

  // --- MIDI backing (a .mid played in-browser by spessasynth via the global
  // soundfont). Exclusive with synth/track: the user picks one source. ----- //
  const hasMidi = ref(!!props.song.has_midi)
  const midiCur = ref(0)
  const midiDur = ref(0)
  const midiLoading = ref(false)
  const midiErr = ref('')
  const midiChannels = ref([]) // [{ g, name, drum, muted }] — the mixer rows
  const midiLevels = ref({})   // g -> RMS output level 0..1, for the VU meters
  // Soundfont switcher (mirrors the global default; switching reloads the player).
  const soundfontList = ref([])
  const soundfontSel = ref('')
  const soundfontBusy = ref(false)
  // Cross-font instrument picker: every soundfont's preset list, so a channel can
  // borrow an instrument from a font other than the main one. [{ font, presets }].
  const soundfontCatalog = ref([])
  const midiTempo = ref(0)     // playback bpm (0 until the file is loaded)
  const midiBpm = ref(120)     // the file's own base tempo (reactive for reset)
  let midiBarTimes = []        // start time (s) of each play-order bar, from MIDI ticks
  let midiBeatTimes = []       // start time (s) of each beat, from MIDI ticks (metronome)
  let midiPlayer = null
  let midiRaf = null
  let usingMidi = false
  let midiGenFailed = false // auto-generation crashed this session — don't retry on every Play
  // Global tempo-map warp: when the song has backing audio, its sync map
  // (offset/trackBpm/markers) is the master timeline and the MIDI sequencer is
  // rate-warped bar by bar to follow it (see midiWarpRate). These track the live
  // warp state so the metronome and the MP3 overrides can stay locked to it.
  let lastWarpRate = 0   // last playbackRate pushed to the sequencer (0 = none yet)
  let lastDriftFix = 0   // actx time of the last override drift correction
  let ovAnchor = null    // { ctxT, audioAt, rate } — where the overrides were anchored

  // MIDI master mastering controls (persisted globally, like the synth params).
  // gain rides the bus before the limiter; reverb/chorus scale the synth's
  // built-in effect buses (1 = 100%). MIDI_REV_BASE is a baseline per-channel
  // reverb SEND (CC91) posted on every channel at load, because GuitarPro/
  // MuseScore exports often carry little/no send — without it the master reverb
  // gain has nothing to act on.
  const MIDI_FX_DEFAULTS = { gain: 0.8, reverb: 1, chorus: 1, tone: 64, bass: 64 }
  const MIDI_REV_BASE = 40 // 0..127
  // Master fx are per-song (saved in midi_mix), not global. Start at defaults;
  // ensureMidi loads the song's saved values.
  const midiFx = reactive({ ...MIDI_FX_DEFAULTS })
  watch(midiFx, () => {
    if (ovrBus) ovrBus.gain.value = midiFx.gain // MP3 overrides ride the MIDI master
    if (midiPlayer) {
      midiPlayer.setMasterGain(midiFx.gain)
      midiPlayer.setMasterReverb(midiFx.reverb)
      midiPlayer.setMasterChorus(midiFx.chorus)
      midiPlayer.setMasterTone(midiFx.tone)
      midiPlayer.setMasterBass(midiFx.bass)
    }
    persistMidiMix()
  }, { deep: true })


  // parse "n/d" -> [num, den], defaulting to 4/4.
  function parseSig(s) {
    const p = String(s || '4/4').split('/').map(Number)
    return [p[0] > 0 ? p[0] : 4, p[1] > 0 ? p[1] : 4]
  }
  // parse "n/d" -> [num, den], defaulting to 4/4.
  function parseSig(s) {
    const p = String(s || '4/4').split('/').map(Number)
    return [p[0] > 0 ? p[0] : 4, p[1] > 0 ? p[1] : 4]
  }
  // beats/bar from the FIRST bar's signature (empty = 4/4). meta.time_signatures
  // is a sorted set, so its [0] can be a rare meter like "2/4" — don't use it.
  // Read `view` (not flatBars, which is declared later) to avoid a TDZ on the
  // immediate clicks watch below.
  const beatsPerBar = computed(() => {
    const sec = (view.value.sections || [])[0]
    const first = sec && sec.bars && sec.bars[0]
    return parseSig((first && first.sig) || '4/4')[0]
  })

  // metronome: volume + per-beat click pattern (0 off, 1 click, 2 accent)
  const metroVol = ref(Number(localStorage.getItem('metroVol') ?? -14))
  watch(metroVol, (v) => localStorage.setItem('metroVol', v))
  const clicks = ref([])
  watch(beatsPerBar, () => {
    const n = beatsPerBar.value
    const cur = clicks.value
    clicks.value = Array.from({ length: n }, (_, i) => (cur[i] != null ? cur[i] : i === 0 ? 2 : 1))
  }, { immediate: true })
  function cycleClick(i) {
    const next = [...clicks.value]
    next[i] = (next[i] + 1) % 3
    clicks.value = next
  }

  // Bars in play order with the effective (carried) chord per bar.
  const flatBars = computed(() => {
    const out = []
    for (const sec of view.value.sections || []) {
      let last = null
      const bars = sec.bars || []
      for (let bi = 0; bi < bars.length; bi++) {
        const ch = bars[bi].chords || []
        if (ch.length) last = ch[ch.length - 1]
        // Carry the full chord list so the synth can play each change in the bar;
        // an empty bar sustains the last chord.
        out.push({
          absBar: sec.start_bar + bi,
          // section name on the section's first bar (Intro/Verse/Chorus/Solo…) so
          // the tab / grid can tag structure boundaries.
          section: bi === 0 ? (sec.name || '') : '',
          chord: ch.length ? ch[0] : last,
          chords: ch.length ? ch : (last ? [last] : []),
          durs: bars[bi].durs || [], // per-chord beat durations (for onset placement)
          sig: bars[bi].sig || '', // per-bar time signature ("" = 4/4)
        })
      }
    }
    return out
  })
  function idxOfBar(absBar) { return flatBars.value.findIndex((b) => b.absBar === absBar) }

  function scrollToBar(absBar) {
    const el = document.querySelector(`[data-bar="${absBar}"]`)
    if (el) el.scrollIntoView({ block: 'center', behavior: 'smooth' })
  }

  // --- backing tracks (one or more real-audio stems synced to the bar grid) ---
  // Every stem of a song shares the same timeline (offset/bpm/markers); they play
  // together. The first stem is the "master" that drives the bar grid + metronome;
  // the others are kept in lock-step and drift-corrected each frame.
  // local display order (tids) so drag-reordering reflects instantly; persisted.
  const trackOrder = ref([])
  const trackById = computed(() => {
    const m = {}
    for (const t of (props.song.backing_tracks || [])) m[t.id] = t
    return m
  })
  const tracks = computed(() => trackOrder.value.map((id) => trackById.value[id]).filter(Boolean))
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
  const backingStems = tracks
  const overrideCandidates = computed(() => tracks.value.filter((t) => t && overrideCh[t.id] == null))
  const overrideOf = computed(() => {
    const m = new Map()
    for (const t of tracks.value) if (t && overrideCh[t.id] != null) m.set(overrideCh[t.id], t)
    return m
  })
  const hasBacking = computed(() => tracks.value.length > 0)
  // opening the config panel over a backing track disables auto-scroll (user is
  // editing the mix, not following along), re-enables it on close
  watch(cfgOpen, (open) => { if (source.value === 'track') autoscroll.value = !open })
  // Web Audio engine. Every stem is decoded into an AudioBuffer and played through
  // its own GainNode from a SINGLE AudioContext clock, so all stems are
  // sample-accurate in sync (separate <audio> elements inevitably drift).
  let actx = null
  let masterGain = null
  // Single final safety bus EVERY sound passes through before the hardware:
  //   backing stems -> masterGain ┐
  //   MIDI mix (its own chain)    ├─> masterLimiter -> safetyClip -> destination
  //   metronome + count-in        ┘
  // Without this, the MIDI mix, the metronome clicks and the backing stems each
  // reached actx.destination on their own path and summed past 1.0 there, hard-
  // clipping in the hardware mixer (the "saturé" distortion). Routing them all
  // through one brickwall fixes it without cutting any individual volume. The
  // metronome/count-in tap the limiter POST masterGain, so master-mute still
  // leaves the clicks audible.
  let masterLimiter = null
  let safetyClip = null
  const buffers = new Map()    // tid -> AudioBuffer
  const trackGains = new Map() // tid -> GainNode
  const sources = new Map()    // tid -> AudioBufferSourceNode (only while playing, speed === 1)
  const shifters = new Map()   // tid -> PitchShifter (only while playing, speed !== 1)
  const buffersReady = ref(false)
  const loading = ref(false) // true only while loadBuffers is actually fetching/decoding
  let startCtxTime = 0         // actx time when the running sources were started
  let startOffset = 0          // playback position (s) at that moment
  let pausedAt = 0             // position (s) while paused / before first play

  function ensureCtx() {
    if (!actx) {
      // Native context for backing + MIDI (spessasynth) + clicks. NOT Tone's
      // context: Tone uses standardized-audio-context, whose worklet doesn't
      // interop with spessasynth's WorkletSynthesizer. The synth keeps its own
      // Tone metronome; track/midi use clickScheduler on this context.
      actx = new (window.AudioContext || window.webkitAudioContext)()
      // Final brickwall: a fast limiter to ride down tutti peaks, then a soft-clip
      // WaveShaper as an absolute ceiling so nothing ever reaches the destination
      // above ±1 (oversampled to keep the saturation clean).
      masterLimiter = actx.createDynamicsCompressor()
      masterLimiter.threshold.value = -3
      masterLimiter.knee.value = 0
      masterLimiter.ratio.value = 20
      masterLimiter.attack.value = 0.002
      masterLimiter.release.value = 0.12
      safetyClip = actx.createWaveShaper()
      safetyClip.curve = makeSafetyCurve()
      safetyClip.oversample = '4x'
      masterLimiter.connect(safetyClip)
      safetyClip.connect(actx.destination)
      masterGain = actx.createGain()
      masterGain.connect(masterLimiter) // backing stems sum here, then the brickwall
    }
    return actx
  }
  function gainFor(tid) {
    let g = trackGains.get(tid)
    if (!g) {
      g = ensureCtx().createGain(); g.connect(masterGain); trackGains.set(tid, g)
      // tap the stem with an analyser for its VU meter (metering-only sink).
      const an = actx.createAnalyser(); an.fftSize = 256; an.smoothingTimeConstant = 0.2
      g.connect(an); trackAnalysers.set(tid, an); trackLevelBufs.set(tid, new Float32Array(an.fftSize))
    }
    return g
  }
  function recomputeDur() {
    // 'track'-source length is the longest standalone stem; channel-override
    // buffers don't define the backing transport (they follow the MIDI clock).
    let d = 0
    for (const t of backingStems.value) { const b = buffers.get(t.id); if (b) d = Math.max(d, b.duration) }
    masterDur.value = d
  }
  async function loadBuffers() {
    if (!tracks.value.length) return
    ensureCtx()
    loading.value = true
    try {
      await Promise.all(tracks.value.map(async (t) => {
        if (buffers.has(t.id)) return
        const res = await fetch(pubTok ? publicBackingAudioUrl(pubTok, t.id) : backingTrackAudioUrl(props.songId, t.id))
        const buf = await actx.decodeAudioData(await res.arrayBuffer())
        buffers.set(t.id, buf)
        ovrMakeup.set(t.id, computeMakeup(buf))
        gainFor(t.id)
        applyTrackAudio(t.id)
      }))
      applyMaster()
      recomputeDur()
      buffersReady.value = true
      // a freshly decoded override buffer can now play; line it up if MIDI is live.
      resyncOverrides()
    } finally {
      // always clear the spinner, even if a stem failed to fetch/decode, so the
      // Play button can never get stuck on "loading"
      loading.value = false
    }
  }
  // decode a single stem's audio on demand (used when binding an override, so it
  // plays even if the initial loadBuffers hadn't reached it yet).
  async function ensureBuffer(tid) {
    if (buffers.has(tid)) return
    ensureCtx()
    try {
      const res = await fetch(pubTok ? publicBackingAudioUrl(pubTok, tid) : backingTrackAudioUrl(props.songId, tid))
      const buf = await actx.decodeAudioData(await res.arrayBuffer())
      buffers.set(tid, buf)
      ovrMakeup.set(tid, computeMakeup(buf))
      gainFor(tid)
      applyTrackAudio(tid)
      resyncOverrides()
    } catch { /* leave it silent rather than break playback */ }
  }
  function pruneBuffers() {
    const live = new Set(tracks.value.map((t) => t.id))
    for (const tid of [...buffers.keys()]) if (!live.has(tid)) { buffers.delete(tid); ovrMakeup.delete(tid) }
    for (const tid of [...trackGains.keys()]) if (!live.has(tid)) { trackGains.get(tid).disconnect(); trackGains.delete(tid) }
    for (const tid of [...ovrGains.keys()]) if (!live.has(tid)) { ovrGains.get(tid).disconnect(); ovrGains.delete(tid) }
    recomputeDur()
  }
  // current playback position in seconds
  function currentPos() {
    // source-time advances at `curSpeed` per wall-clock second (SoundTouch eats the
    // buffer at `tempo`); at speed 1 this is plain elapsed time as before.
    if (playing.value && usingBacking && actx) return startOffset + (actx.currentTime - startCtxTime) * curSpeed
    return pausedAt
  }
  // the chart's transposition (semitones): the audio follows it via SoundTouch
  // pitch-shifting so the stems stay in the displayed key.
  function transposeSemis() { return (props.song && props.song.transpose) || 0 }
  function startSources(offset) {
    stopSources()
    ensureCtx()
    curSpeed = speed.value
    const semis = transposeSemis()
    const stretch = curSpeed !== 1 || semis !== 0
    const when = actx.currentTime + 0.04 // tiny shared lead so all stems start together
    for (const t of backingStems.value) {
      const buf = buffers.get(t.id)
      if (!buf || offset >= buf.duration) continue
      if (stretch) {
        // pitch-preserving time-stretch and/or pitch-shift (transpose). The
        // ScriptProcessor adds a little latency, so this path only runs when a
        // non-1 tempo or a transposition is actually active.
        const sh = new PitchShifter(actx, buf, 4096)
        sh.tempo = curSpeed
        sh.pitch = 1
        if (semis) sh.pitchSemitones = semis
        sh.percentagePlayed = Math.max(0, Math.min(0.999999, offset / buf.duration))
        sh.connect(gainFor(t.id))
        shifters.set(t.id, sh)
      } else {
        const src = actx.createBufferSource()
        src.buffer = buf
        src.connect(gainFor(t.id))
        src.start(when, Math.max(0, offset))
        sources.set(t.id, src)
      }
    }
    startCtxTime = stretch ? actx.currentTime : when
    startOffset = offset
  }
  function stopSources() {
    for (const s of sources.values()) { try { s.stop() } catch (e) { /* already stopped */ } s.disconnect() }
    sources.clear()
    for (const sh of shifters.values()) { try { sh.disconnect() } catch (e) { /* already gone */ } }
    shifters.clear()
  }

  // --- channel overrides (MP3 stems mixed INTO MIDI playback) ------------------
  // While the MIDI source plays, a track bound to a channel plays its MP3 in sync
  // (the synth channel is muted in applyMidiMix) on the SAME actx clock. The MIDI
  // sequencer is the master clock; every seek / tempo change re-anchors the MP3.
  const overrideNodes = new Map() // g -> AudioBufferSourceNode | PitchShifter
  // Overrides get their OWN bus (not the backing masterGain): it rides the MIDI
  // master volume so song mute/volume applies to the MP3 like to the synth, and
  // each stem gets a loudness MAKEUP gain — stem exports are usually mixed well
  // below the synth's mastered level, so at unity they're inaudible next to it.
  let ovrBus = null
  const ovrGains = new Map()  // tid -> GainNode (override role; trackVol × makeup)
  const ovrMakeup = new Map() // tid -> auto loudness makeup (≥1, computed at decode)
  function ensureOvrBus() {
    if (!ovrBus) {
      ovrBus = ensureCtx().createGain()
      ovrBus.gain.value = midiFx.gain
      ovrBus.connect(masterLimiter)
    }
    return ovrBus
  }
  function ovrGainValue(tid) {
    const v = trackVol[tid] == null ? 1 : trackVol[tid]
    return Math.max(0, v) * (ovrMakeup.get(tid) || 1)
  }
  function ovrGainFor(tid) {
    let g = ovrGains.get(tid)
    if (!g) { g = ensureCtx().createGain(); g.connect(ensureOvrBus()); ovrGains.set(tid, g) }
    g.gain.value = ovrGainValue(tid)
    return g
  }
  // Loudness makeup for an override stem: RMS over 300 ms windows, skip the
  // near-silent ones (a vocal stem is mostly gaps), take the loud (90th pct)
  // level and aim it at -15 dBFS. Clamped to [1, 6] — never attenuates (the
  // volume slider does that); the shared brickwall catches any hot sum.
  function computeMakeup(buf) {
    const d = buf.getChannelData(0)
    const win = Math.max(1, Math.floor(buf.sampleRate * 0.3))
    const levels = []
    for (let a = 0; a + win <= d.length; a += win) {
      let sq = 0
      for (let i = a; i < a + win; i += 4) sq += d[i] * d[i] // stride 4: cheap + close enough
      const rms = Math.sqrt(sq / (win / 4))
      if (rms > 1e-4) levels.push(rms)
    }
    if (!levels.length) return 1
    levels.sort((x, y) => x - y)
    const loud = levels[Math.min(levels.length - 1, Math.floor(levels.length * 0.9))]
    const target = Math.pow(10, -15 / 20)
    return Math.min(6, Math.max(1, target / loud))
  }
  function stopOverride(g) {
    const n = overrideNodes.get(g)
    if (n) {
      try { if (n.stop) n.stop() } catch (e) { /* already stopped */ }
      try { n.disconnect() } catch (e) { /* already gone */ }
      overrideNodes.delete(g)
    }
  }
  function stopOverrides() { for (const g of [...overrideNodes.keys()]) stopOverride(g); ovAnchor = null }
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
    if (source.value !== 'midi' || !midiPlayer || !playing.value || !actx) return
    if (!overrideOf.value.size) return
    const anySolo = midiSoloSet.size > 0
    const rate = (midiTempo.value > 0 && midiBpm.value > 0) ? midiTempo.value / midiBpm.value : 1
    // Use the backing sync map (offset / markers / trackBpm) to place the MP3, so
    // overrides follow the same grid the standalone stems do. Fall back to the raw
    // MIDI clock when there's no usable backing tempo (keeps it audible + roughly aligned).
    const tb = trackBpm.value
    const useSync = tb > 0 && isFinite(tb)
    // With the tempo-map warp the sequencer itself follows the audio timeline, so
    // the MP3 plays at the plain user speed. Without a usable map, fall back to the
    // old constant-ratio guess (midiBpm/trackBpm) so it stays roughly aligned.
    const bpmRatio = useSync ? midiBpm.value / tb : 1
    const effRate = warpActive() ? rate : rate * bpmRatio
    // only pitch-stretch on a real deviation (or a transposition to apply);
    // otherwise the reliable buffer path.
    const semis = transposeSemis()
    const stretch = Math.abs(effRate - 1) > 0.02 || semis !== 0
    // audio time (seconds into the MP3) that lines up with where the MIDI is now
    const pos = atMidiT != null ? atMidiT : midiPlayer.currentTime
    let audioAt = useSync ? indexToTime(midiFracIndex(pos)) : pos
    if (!isFinite(audioAt)) audioAt = pos
    const lead = 0.06 // shared start lead so the MP3 lines up with the sequencer
    const when = actx.currentTime + lead
    for (const [g, t] of overrideOf.value) {
      // audible iff the channel would sound without the override (user mute + solo)
      if (midiMute.has(g) || (anySolo && !midiSoloSet.has(g))) continue
      const buf = buffers.get(t.id)
      if (!buf) continue
      if (stretch) {
        if (audioAt >= buf.duration || audioAt < 0) continue
        const sh = new PitchShifter(actx, buf, 4096)
        sh.tempo = effRate; sh.pitch = 1
        if (semis) sh.pitchSemitones = semis // follow the chart's transposition
        sh.percentagePlayed = Math.max(0, Math.min(0.999999, audioAt / buf.duration))
        sh.connect(ovrGainFor(t.id))
        overrideNodes.set(g, sh)
        // shifter starts eating the buffer immediately at `effRate`
        ovAnchor = { ctxT: actx.currentTime, audioAt, rate: effRate }
      } else {
        const a = audioAt + lead // audio ≈ 1×wall here; MIDI advances `lead`s before `when`
        if (a >= buf.duration) continue
        const src = actx.createBufferSource()
        src.buffer = buf
        src.connect(ovrGainFor(t.id))
        src.start(when, Math.max(0, a))
        overrideNodes.set(g, src)
        // buffer source plays at exactly 1× from position `a` at ctx time `when`
        ovAnchor = { ctxT: when, audioAt: a, rate: 1 }
      }
    }
  }
  // re-anchor overrides after a live seek / loop jump / tempo change (MIDI
  // source). Callers that just seeked pass the seek target (see startOverrides).
  function resyncOverrides(atMidiT) { if (source.value === 'midi' && playing.value) startOverrides(atMidiT) }
  // live-editable per-track mix (seeded from the server, persisted on change)
  const trackName = reactive({})
  const trackVol = reactive({})   // linear gain 0..1
  const trackMuted = reactive({})
  const trackSolo = reactive({})  // per-stem solo (session-local, not persisted)
  const trackLevels = ref({})     // tid -> output level 0..1, for the VU meters
  const trackAnalysers = new Map() // tid -> AnalyserNode
  const trackLevelBufs = new Map() // tid -> Float32Array
  function anyTrackSolo() { return Object.values(trackSolo).some(Boolean) }
  watch(() => props.song.backing_tracks, (ts) => {
    const list = (ts || []).slice().sort((a, b) => a.sort - b.sort)
    trackOrder.value = list.map((t) => t.id)
    for (const t of list) {
      if (trackName[t.id] == null) trackName[t.id] = t.name
      if (trackVol[t.id] == null) trackVol[t.id] = t.volume
      if (trackMuted[t.id] == null) trackMuted[t.id] = t.muted
      // seed the override binding ONCE from server data; local state owns it after
      // (so an unbind isn't re-seeded from a stale prop before the next full reload).
      if (!seededOverride.has(t.id)) {
        seededOverride.add(t.id)
        if (t.midi_channel != null) overrideCh[t.id] = t.midi_channel
      }
    }
  }, { immediate: true, deep: true })
  // (re)load audio buffers whenever the set of tracks changes
  watch(() => tracks.value.map((t) => t.id).join(','), () => {
    buffersReady.value = false
    pruneBuffers()
    loadBuffers().catch(() => {})
  }, { immediate: true })
  // stable auto color per track, derived from its name (first = master)
  function colorFor(name) {
    let h = 0
    const s = name || ''
    for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0
    return `hsl(${h % 360} 60% 45%)`
  }
  // move a stem from one position to another; first stem becomes the master
  function moveTrack(fromIdx, toIdx) {
    const o = trackOrder.value.slice()
    if (fromIdx < 0 || fromIdx >= o.length || toIdx < 0 || toIdx >= o.length || fromIdx === toIdx) return
    const [x] = o.splice(fromIdx, 1)
    o.splice(toIdx, 0, x)
    trackOrder.value = o
    if (props.songId != null) reorderBackingTracks(props.songId, o).catch(() => {})
  }
  function applyTrackAudio(tid) {
    // the override-role node follows the volume slider live too (its mute is
    // the MIDI row's mute, not the backing stem's)
    const og = ovrGains.get(tid)
    if (og) og.gain.value = ovrGainValue(tid)
    const g = trackGains.get(tid)
    if (!g) return
    const v = trackVol[tid]
    // with ≥1 solo, only soloed stems sound (mute still wins). Applies to every
    // stem incl. ones also bound as a MIDI override — they stay normal in track mode.
    const eff = trackMuted[tid] || (anyTrackSolo() && !trackSolo[tid])
    g.gain.value = eff ? 0 : Math.max(0, v == null ? 1 : v)
  }
  function applyAllTrackAudio() { for (const tid of trackGains.keys()) applyTrackAudio(tid) }
  // peak output level of a stem (perceptual sqrt curve), for its VU meter.
  function trackLevel(tid) {
    const a = trackAnalysers.get(tid)
    if (!a) return 0
    const buf = trackLevelBufs.get(tid)
    a.getFloatTimeDomainData(buf)
    let peak = 0
    for (let i = 0; i < buf.length; i++) { const v = Math.abs(buf[i]); if (v > peak) peak = v }
    return Math.min(1, Math.sqrt(peak) * 1.25)
  }
  function applyMaster() {
    if (masterGain) masterGain.gain.value = masterMuted.value ? 0 : Math.max(0, masterVol.value)
  }
  const persistTimers = {}
  function persistTrack(tid) {
    if (pubTok) return // shared read-only view: live tweaks, never persisted
    clearTimeout(persistTimers[tid])
    persistTimers[tid] = setTimeout(() => {
      updateBackingTrack(props.songId, tid, {
        name: trackName[tid], volume: trackVol[tid], muted: trackMuted[tid],
      }).catch(() => {})
    }, 400)
  }
  function setTrackVolume(tid, v) { trackVol[tid] = v; applyTrackAudio(tid); persistTrack(tid) }
  function toggleTrackMuted(tid) { trackMuted[tid] = !trackMuted[tid]; applyTrackAudio(tid); persistTrack(tid) }
  // solo is session-local (not persisted); toggling re-applies every stem since
  // solo on one channel silences the others.
  function toggleTrackSolo(tid) { trackSolo[tid] = !trackSolo[tid]; applyAllTrackAudio() }
  function renameTrack(tid, name) { trackName[tid] = name; persistTrack(tid) }
  const offset = ref(0) // seconds where bar 1 starts in the audio
  const posIdxF = ref(0) // live fractional bar index (for the position readout)
  const posAudio = ref(0) // live audio time
  const posText = computed(() => {
    const i = Math.max(0, posIdxF.value)
    const bar = Math.floor(i) + 1
    const beat = Math.floor((i - Math.floor(i)) * beatsPerBar.value) + 1
    return `bar ${bar} · beat ${beat} · ${fmtTime(posAudio.value)}`
  })
  const markers = reactive({}) // absBar -> time(s)
  let usingBacking = false
  let raf = null

  // master mix bus: a global volume + mute applied on top of every stem, plus the
  // single seek that scrubs all stems. Per-stem sliders only set that stem's gain.
  const masterVol = ref(1)
  const masterMuted = ref(false)
  function setMasterVolume(v) { masterVol.value = v; applyMaster() }
  function toggleMasterMuted() { masterMuted.value = !masterMuted.value; applyMaster() }
  // master transport: a single custom seek bar that scrubs every stem at once.
  const masterDur = ref(0)
  const masterCur = ref(0)
  // unified transport readout: audio clock for the backing track, file position
  // for MIDI.
  const songCur = computed(() => (
    source.value === 'midi' ? midiCur.value
      : source.value === 'track' && hasBacking.value ? masterCur.value
        : 0))
  const songDur = computed(() => (
    source.value === 'midi' ? midiDur.value
      : source.value === 'track' && hasBacking.value ? masterDur.value
        : 0))
  // --- seek-bar waveform (SoundCloud-style vertical bars) --------------------
  // Peak buckets over the SONG timeline for the transport's seek bar, built from
  // the decoded backing stems. In MIDI mode each bucket's window is mapped
  // through the tempo map, so the waveform is drawn in sequencer time and lines
  // up with the seek position. null when no audio is decoded (plain slider).
  const seekPeaks = ref(null)
  let seekPeaksTimer = null
  function rebuildSeekPeaks() {
    const stems = backingStems.value.map((t) => buffers.get(t.id)).filter(Boolean)
    const dur = source.value === 'midi' ? midiDur.value : masterDur.value
    if (!stems.length || !(dur > 0)) { seekPeaks.value = null; return }
    const N = 500
    const midi = source.value === 'midi'
    // bucket edges on the audio timeline (identity for the track source)
    const edges = new Array(N + 1)
    for (let k = 0; k <= N; k++) {
      const t = (k / N) * dur
      edges[k] = midi ? indexToTime(midiFracIndex(t)) : t
    }
    const out = new Float32Array(N)
    for (const buf of stems) {
      const d = buf.getChannelData(0)
      const sr = buf.sampleRate
      for (let k = 0; k < N; k++) {
        const a = Math.max(0, Math.floor(edges[k] * sr))
        const b = Math.min(d.length, Math.floor(edges[k + 1] * sr))
        if (b <= a) continue
        const stride = Math.max(1, Math.floor((b - a) / 64))
        let p = 0
        for (let i = a; i < b; i += stride) { const v = Math.abs(d[i]); if (v > p) p = v }
        if (p > out[k]) out[k] = p
      }
    }
    let m = 0.001
    for (let k = 0; k < N; k++) if (out[k] > m) m = out[k]
    seekPeaks.value = Array.from(out, (v) => Math.min(1, v / m))
  }
  // rebuild when the audio / duration / (midi-mode) tempo map changes — debounced,
  // it's a few M ops over the raw samples.
  watch([buffersReady, source, midiDur, masterDur, offset, trackBpm, () => ({ ...markers })], () => {
    clearTimeout(seekPeaksTimer)
    seekPeaksTimer = setTimeout(rebuildSeekPeaks, 200)
  })

  // --- section marks on the transport timeline -------------------------------
  // One colored label per section for the seek bar / tab strip: name, start
  // bar, start time on the CURRENT source's timeline, and a stable color per
  // section name (same name = same color).
  const SECTION_PALETTE = ['#e2555a', '#3b82f6', '#10b981', '#f59e0b', '#a855f7', '#06b6d4', '#ec4899', '#84cc16']
  const sectionColors = computed(() => {
    const m = {}
    let i = 0
    for (const sec of view.value.sections || []) {
      const nm = sec.name || ('#' + sec.start_bar)
      if (!(nm in m)) m[nm] = SECTION_PALETTE[i++ % SECTION_PALETTE.length]
    }
    return m
  })
  // time (s) of a play-order bar index on the current source timeline
  function timeOfIdx(i) {
    if (source.value === 'midi') {
      return midiBarTimes[i] != null ? midiBarTimes[i] : midiDur.value
    }
    return Math.max(0, indexToTime(i))
  }
  const sectionMarks = computed(() => {
    if (!(songDur.value > 0)) return []
    const out = []
    for (const sec of view.value.sections || []) {
      const i = idxOfBar(sec.start_bar)
      if (i < 0) continue
      out.push({
        name: sec.name || '',
        bar: sec.start_bar,
        t: timeOfIdx(i),
        color: sectionColors.value[sec.name || ('#' + sec.start_bar)],
      })
    }
    return out
  })
  // the loop region as a time range on the current source timeline (for the
  // seek bar overlay); null when no loop is set.
  const loopRange = computed(() => {
    if (!hasLoop.value || !(songDur.value > 0)) return null
    const a = idxOfBar(loopStart.value)
    const b = idxOfBar(loopEnd.value)
    if (a < 0 || b < 0) return null
    return { a: timeOfIdx(a), b: timeOfIdx(b + 1) }
  })
  // set the loop from a time range dragged on the seek bar (source timeline)
  function loopFromRange(tA, tB) {
    const barOf = (t) => (source.value === 'midi' ? midiBarFromTime(t) : (() => {
      const fb = flatBars.value
      const i = Math.max(0, Math.min(fb.length - 1, Math.floor(timeToIndex(Math.max(0, t)) + 1e-3)))
      return fb.length ? fb[i].absBar : 0
    })())
    setLoopRegion(barOf(Math.min(tA, tB)), barOf(Math.max(tA, tB)))
  }
  // set the loop from a pair of play-order bar indices (dragged across the tab)
  function loopFromBars(iA, iB) {
    const fb = flatBars.value
    if (!fb.length) return
    const clamp = (i) => Math.max(0, Math.min(fb.length - 1, i))
    setLoopRegion(fb[clamp(iA)].absBar, fb[clamp(iB)].absBar)
  }

  // Position on the AUDIO timeline whatever the source: the sync editor draws its
  // playhead over the spectrogram with this. For MIDI, map the sequencer position
  // through the tempo map (same path the overrides use).
  const audioPos = computed(() => {
    if (source.value === 'midi') {
      const t = indexToTime(midiFracIndex(midiCur.value))
      return isFinite(t) ? Math.max(0, t) : 0
    }
    return posAudio.value
  })
  function seekTo(t) {
    const v = Math.max(0, Math.min(masterDur.value || t, t))
    pausedAt = v
    masterCur.value = v
    posAudio.value = v
    posIdxF.value = timeToIndex(v)
    // keep the bar cursor + next-play start in step with the seek, so a seek
    // while STOPPED sticks (startBacking resumes from pausedAt / startBar).
    const idx = Math.max(0, Math.floor(posIdxF.value + 1e-3))
    const fb = flatBars.value
    if (idx < fb.length) {
      startBar.value = fb[idx].absBar
      if (!playing.value) {
        currentBar.value = fb[idx].absBar
        currentBarIdx.value = idx
        playheadFrac.value = Math.min(1, Math.max(0, posIdxF.value - idx))
      }
    }
    if (playing.value && usingBacking) { startSources(v); resyncClicks() }
  }
  function seekMaster(v) { seekTo(v) }

  // --- unified master (volume + mute + seek) for the floating transport bar -----
  // Both sources have a master output; expose one control that dispatches to the
  // MIDI master gain or the backing master bus depending on the active source.
  let midiPrevGain = 0.8
  const songVol = computed(() => (source.value === 'midi' ? midiFx.gain : masterVol.value))
  function setSongVol(v) {
    const vv = Math.max(0, v)
    if (source.value === 'midi') midiFx.gain = vv
    else setMasterVolume(vv)
  }
  const songMuted = computed(() => (source.value === 'midi' ? midiFx.gain === 0 : masterMuted.value))
  function toggleSongMuted() {
    if (source.value === 'midi') {
      if (midiFx.gain > 0) { midiPrevGain = midiFx.gain; midiFx.gain = 0 }
      else midiFx.gain = midiPrevGain || 0.8
    } else toggleMasterMuted()
  }
  // seek the active source to song-time t (seconds). Live while playing; when the
  // MIDI is paused/unbuilt, it moves the start bar so the next play begins there.
  function seekSong(t) {
    if (source.value === 'midi') {
      const tt = Math.max(0, Math.min(midiDur.value || t, t))
      if (midiPlayer && playing.value) {
        midiPlayer.seq.currentTime = tt
        midiCur.value = tt // the getter lags the seek (worklet round-trip)
        resyncClicks(); resyncOverrides(tt)
      } else {
        const ab = midiBarFromTime(tt)
        startBar.value = ab; currentBar.value = ab
        const f = midiFracIndex(tt)
        currentBarIdx.value = Math.max(0, Math.floor(f + 1e-3))
        playheadFrac.value = Math.min(1, Math.max(0, f - Math.floor(f + 1e-3)))
        midiCur.value = tt
      }
    } else if (source.value === 'track' && hasBacking.value) {
      seekTo(t)
    }
  }

  // load saved sync (offset, trackBpm, markers)
  {
    const s = props.song.backing_sync
    if (s) {
      const syncData = typeof s === 'string' ? JSON.parse(s) : s
      if (typeof syncData.offset === 'number') offset.value = syncData.offset
      if (typeof syncData.bpm === 'number') trackBpm.value = syncData.bpm
      if (typeof syncData.master_vol === 'number') masterVol.value = syncData.master_vol
      if (typeof syncData.master_muted === 'boolean') masterMuted.value = syncData.master_muted
      if (Array.isArray(syncData.variants)) variants.value = syncData.variants
      if (typeof syncData.activeVariant === 'string') activeVariant.value = syncData.activeVariant
      for (const m of syncData.markers || []) markers[m.bar] = m.time
    }
    // seed the playback speed from the active tab (no playback running yet)
    speed.value = (variantById(activeVariant.value) || { speed: 1 }).speed
  }

  // --- tempo snapshots ("tabs") -------------------------------------------- //
  function variantById(id) {
    if (id === 'original') return { id: 'original', name: 'Original', speed: 1 }
    return variants.value.find((v) => v.id === id) || null
  }
  // [Original, ...user variants] — what the tab strip renders.
  const tabs = computed(() => [{ id: 'original', name: 'Original', speed: 1 }, ...variants.value])
  // change the playback tempo live; restart the stems from the current position so
  // the new tempo takes effect mid-song without losing the place.
  function setSpeed(v) {
    const nv = Math.max(0.25, Math.min(2, v || 1))
    if (nv === speed.value) return
    if (playing.value && usingBacking) {
      const pos = currentPos()
      speed.value = nv
      startSources(pos)
      resyncClicks()
    } else {
      speed.value = nv
    }
  }
  // apply a speed factor (1 = original) to the MIDI tempo too, so snapshots are
  // GLOBAL: one preset drives both the backing stems and the MIDI playback.
  function applyMidiSpeedFactor(s) {
    if (midiBpm.value > 0) midiTempo.value = Math.round(midiBpm.value * s)
  }
  function selectVariant(id) {
    const v = variantById(id)
    if (!v) return
    activeVariant.value = id
    setSpeed(v.speed)            // backing stems (pitch-preserving)
    applyMidiSpeedFactor(v.speed) // MIDI tempo (also re-anchors overrides via its watch)
  }
  function addVariant(name, spd) {
    const s = Math.max(0.25, Math.min(2, spd || 1))
    const id = 'v' + Date.now().toString(36)
    variants.value = [...variants.value, { id, name: name || `${Math.round(s * 100)}%`, speed: s }]
    selectVariant(id)
  }
  function removeVariant(id) {
    if (id === 'original') return
    variants.value = variants.value.filter((v) => v.id !== id)
    if (activeVariant.value === id) selectVariant('original')
  }
  // default to the backing track when one exists, else MIDI.
  watch(hasBacking, (h) => {
    source.value = h ? 'track' : 'midi'
  }, { immediate: true })
  // fully stop any playback (used when switching source so a paused engine can't
  // resume on the wrong source). Metronome is a global setting now — not forced
  // per source.
  function fullStop() {
    cancelCountIn()
    if (usingBacking) stopBacking()
    if (usingMidi) stopMidi()
    playing.value = false
  }
  watch(source, () => { fullStop() })
  // binding / unbinding an MP3 override changes which synth channels must be muted
  // (and which MP3s play) — re-apply the MIDI mix, which also re-syncs overrides.
  watch(overrideOf, () => { applyMidiMix() })

  const barDur = () => (60 / trackBpm.value) * beatsPerBar.value
  // Raw anchors (no offset): bar 1 at 0 by tempo, plus each section marker pinning
  // its bar to a tapped time. `offset` is then a GLOBAL shift applied on top, so it
  // always moves the whole grid — with or without markers.
  // a marker keyed one past the LAST bar pins the song's END (the sync
  // editor's END line), stretching the final segment to the real audio end.
  function anchorIdxOf(bar) {
    const i = idxOfBar(bar)
    if (i >= 0) return i
    const fb = flatBars.value
    if (fb.length && bar === fb[fb.length - 1].absBar + 1) return fb.length
    return -1
  }
  function rawAnchors() {
    const a = []
    const hasBar0 = Object.keys(markers).some((b) => anchorIdxOf(Number(b)) === 0)
    if (!hasBar0) a.push({ time: 0, idx: 0 })
    for (const bar of Object.keys(markers)) {
      const i = anchorIdxOf(Number(bar))
      if (i >= 0) a.push({ time: markers[bar], idx: i })
    }
    a.sort((x, y) => x.time - y.time)
    if (!a.length) a.push({ time: 0, idx: 0 })
    return a
  }
  // offset shifts the MP3 vs the bar/click grid: negative = the audio runs ahead
  // of the clicks, positive = behind. The grid (bars + metronome) stays in sync
  // with itself; only the audio slides.
  function timeToIndex(tAudio) {
    const a = rawAnchors()
    const bd = barDur()
    const t = tAudio + offset.value
    if (t <= a[0].time) return a[0].idx - (a[0].time - t) / bd
    for (let i = 0; i < a.length - 1; i++) {
      if (t <= a[i + 1].time) {
        const s = a[i]
        const e = a[i + 1]
        const f = (t - s.time) / Math.max(0.001, e.time - s.time)
        return s.idx + f * (e.idx - s.idx)
      }
    }
    const last = a[a.length - 1]
    return last.idx + (t - last.time) / bd
  }
  function indexToTime(idx) {
    const a = rawAnchors()
    const bd = barDur()
    let raw
    if (idx <= a[0].idx) raw = a[0].time - (a[0].idx - idx) * bd
    else {
      raw = a[a.length - 1].time + (idx - a[a.length - 1].idx) * bd
      for (let i = 0; i < a.length - 1; i++) {
        if (idx <= a[i + 1].idx) {
          const s = a[i]
          const e = a[i + 1]
          const f = (idx - s.idx) / Math.max(0.0001, e.idx - s.idx)
          raw = s.time + f * (e.time - s.time)
          break
        }
      }
    }
    return raw - offset.value
  }

  // metronome layered over the backing track, scheduled on the SAME AudioContext
  // clock as the stems with look-ahead (rAF would be too jittery).
  let schedTimer = null
  let lastScheduled = -Infinity // highest beat index already scheduled
  // Woodblock-style click: a pitched "tock" (triangle partials with a fast pitch
  // drop) plus a short noise transient for the attack edge, run through a bandpass
  // so it stays present in a dense mix without the buzzy "digital" square-wave beep.
  function scheduleClick(when, accent) {
    const ctx = actx
    const base = accent ? 1100 : 820 // body pitch; downbeat a touch higher
    const vol = Math.pow(10, (metroVol.value || -14) / 20) * (accent ? 1 : 0.6)
    const tail = accent ? 0.09 : 0.07

    const g = ctx.createGain()
    g.gain.setValueAtTime(0.0001, when)
    g.gain.exponentialRampToValueAtTime(vol, when + 0.002)
    g.gain.exponentialRampToValueAtTime(0.0001, when + tail)

    // bandpass keeps the click in the presence band so it cuts through the mix
    const bp = ctx.createBiquadFilter()
    bp.type = 'bandpass'
    bp.frequency.value = base * 1.8
    bp.Q.value = 1.2
    // Feed the shared brickwall (post masterGain) so clicks sum with the music
    // safely AND survive master-mute (which only zeroes masterGain).
    bp.connect(g).connect(masterLimiter || ctx.destination)

    // two triangle partials with a quick downward pitch sweep → wooden "tock"
    for (const mult of [1, 2]) {
      const o = ctx.createOscillator()
      o.type = 'triangle'
      o.frequency.setValueAtTime(base * mult * 1.5, when)
      o.frequency.exponentialRampToValueAtTime(base * mult, when + 0.012)
      o.connect(bp)
      o.start(when)
      o.stop(when + 0.12)
    }

    // noise burst for the attack "click" edge (fast decay)
    const dur = 0.05
    const nb = ctx.createBuffer(1, Math.max(1, Math.floor(ctx.sampleRate * dur)), ctx.sampleRate)
    const nd = nb.getChannelData(0)
    for (let i = 0; i < nd.length; i++) nd[i] = (Math.random() * 2 - 1) * Math.pow(1 - i / nd.length, 8)
    const noise = ctx.createBufferSource()
    noise.buffer = nb
    noise.connect(bp)
    noise.start(when)
    noise.stop(when + dur)
  }
  // Shared metronome scheduler for backing-track AND MIDI sources: schedules each
  // upcoming beat at its exact AudioContext time (same approach the synth uses via
  // Tone). Per-source: position + beat<->time mapping + playback-rate scaling.
  function clickScheduler() {
    const midi = source.value === 'midi' && !!midiPlayer
    if (!playing.value || !(usingBacking || midi)) { schedTimer = null; return }
    if (metronome.value && actx) {
      const bpb = beatsPerBar.value
      let now, rate, firstBeat
      let beatTimeOf
      if (midi) {
        now = midiPlayer.currentTime
        // with the tempo-map warp active the sequencer runs at the warped rate,
        // not the plain knob factor — use the live rate so clicks stay on beat.
        rate = (warpActive() && lastWarpRate > 0) ? lastWarpRate
          : midiTempo.value > 0 ? midiTempo.value / midiBpm.value : 1
        // beat times come from the MIDI tick map (same as the bars) so clicks
        // align with the actual music, not a constant-tempo guess.
        const bt = midiBeatTimes
        if (bt.length) {
          beatTimeOf = (b) => (b >= 0 && b < bt.length ? bt[b] : Infinity)
          firstBeat = 0
          while (firstBeat < bt.length && bt[firstBeat] < now - 0.03) firstBeat++
        } else {
          const spb = 60 / midiBpm.value
          beatTimeOf = (b) => b * spb
          firstBeat = Math.floor(now / spb)
        }
      } else {
        now = currentPos()
        rate = curSpeed
        beatTimeOf = (b) => indexToTime(b / bpb)
        firstBeat = Math.ceil(timeToIndex(now) * bpb)
      }
      const horizon = now + 0.15
      // derive the beat range from the *current* position each tick (so seeks /
      // pauses never leave a stale counter), skipping beats already scheduled.
      let beat = Math.max(firstBeat, lastScheduled + 1)
      for (let guard = 0; guard < 64; guard++) {
        const beatTime = beatTimeOf(beat)
        if (!(beatTime <= horizon)) break // also breaks on NaN
        if (beatTime >= now - 0.03) {
          const bib = ((beat % bpb) + bpb) % bpb
          const mode = clicks.value[bib] != null ? clicks.value[bib] : bib === 0 ? 2 : 1
          if (mode > 0) scheduleClick(actx.currentTime + Math.max(0, (beatTime - now) / rate), mode === 2)
        }
        lastScheduled = beat
        beat++
      }
    }
    schedTimer = setTimeout(clickScheduler, 25)
  }
  function startClicks() {
    lastScheduled = -Infinity
    clearTimeout(schedTimer)
    ensureCtx().resume().then(() => {
      if (playing.value && (usingBacking || (source.value === 'midi' && midiPlayer))) clickScheduler()
    })
  }
  function stopClicks() { clearTimeout(schedTimer); schedTimer = null }
  function resyncClicks() { lastScheduled = -Infinity } // after a seek

  // --- count-in: one bar of drum-stick clicks at tempo before playback ------ //
  const countIn = ref(localStorage.getItem('countIn') !== '0') // default on
  watch(countIn, (v) => localStorage.setItem('countIn', v ? '1' : '0'))
  let countTimer = null
  function cancelCountIn() { if (countTimer) { clearTimeout(countTimer); countTimer = null } }
  // A short hand-clap (filtered noise burst with a fast decay), identical on every
  // counted beat — like a real count-in — scheduled at AudioContext time `when`.
  function countStick(when) {
    const ctx = actx
    const dur = 0.06
    const buf = ctx.createBuffer(1, Math.max(1, Math.floor(ctx.sampleRate * dur)), ctx.sampleRate)
    const d = buf.getChannelData(0)
    for (let i = 0; i < d.length; i++) d[i] = (Math.random() * 2 - 1) * Math.pow(1 - i / d.length, 2)
    const src = ctx.createBufferSource(); src.buffer = buf
    const bp = ctx.createBiquadFilter(); bp.type = 'bandpass'; bp.frequency.value = 1500; bp.Q.value = 1.0
    const g = ctx.createGain(); g.gain.value = 0.3 // softer than before
    src.connect(bp).connect(g).connect(masterLimiter || ctx.destination)
    src.start(when); src.stop(when + dur)
  }
  // Schedules a fixed 4-click count-in at the playback tempo, then calls done()
  // on the beat after the 4th click (regardless of meter). Skips straight to
  // done() when disabled.
  function runCountIn(done) {
    cancelCountIn()
    if (!countIn.value) { done(); return }
    ensureCtx()
    const go = () => {
      const spb = 60 / Math.max(20, Math.round(tempo.value) || 90)
      const t0 = actx.currentTime + 0.12
      const total = 4
      for (let k = 0; k < total; k++) countStick(t0 + k * spb)
      const ms = Math.max(0, (t0 + total * spb - actx.currentTime) * 1000)
      countTimer = setTimeout(() => { countTimer = null; done() }, ms)
    }
    actx.resume().then(go, go)
  }

  // start (or restart) all stems playing from a position, sample-accurately synced
  async function playFrom(offset) {
    ensureCtx()
    try { await actx.resume() } catch (e) { /* ignore */ }
    if (!buffersReady.value) await loadBuffers()
    startSources(offset)
    playing.value = true
    usingBacking = true
    resyncClicks()
    startClicks()
    loopBacking()
  }
  async function startBacking() {
    const bar = hasLoop.value ? loopStart.value : startBar.value
    let t0 = bar ? Math.max(0, indexToTime(Math.max(0, idxOfBar(bar)))) : 0
    // an explicit seek while stopped (ruler / transport click) wins over the
    // bar-quantized start — resume exactly where the user pointed.
    if (!hasLoop.value && pausedAt > 0) t0 = pausedAt
    playing.value = true // show "playing" while loading + during the count-in
    // Decode the mp3 BEFORE the count-in so playback starts the instant the
    // count-in ends — otherwise the buffer load lands between the count-in and
    // bar 1, leaving an audible dead gap.
    ensureCtx()
    try { await actx.resume() } catch (e) { /* ignore */ }
    if (!buffersReady.value) await loadBuffers()
    if (!playing.value) return // user hit stop while loading
    runCountIn(() => { if (playing.value) playFrom(t0) })
  }
  function loopBacking() {
    if (!playing.value) return
    const pos = currentPos()
    // loop region: jump back to the region start once we pass its end (start of
    // the bar after loopEnd). seekTo restarts the stems from there.
    if (hasLoop.value) {
      const endT = indexToTime(idxOfBar(loopEnd.value) + 1)
      if (pos >= endT - 0.01) {
        seekTo(indexToTime(idxOfBar(loopStart.value)))
        raf = requestAnimationFrame(loopBacking)
        return
      }
    }
    if (masterDur.value && pos >= masterDur.value) {
      if (isPattern.value) { seekTo(0); raf = requestAnimationFrame(loopBacking); return } // patterns never stop
      stopBacking(); return // reached the end
    }
    const idxF = timeToIndex(pos)
    posIdxF.value = idxF
    posAudio.value = pos
    masterCur.value = pos
    // floor (not round) so a bar lights up exactly on its downbeat — in sync with
    // the metronome's accented click — and stays lit until the next bar starts.
    const idx = Math.floor(idxF + 1e-3)
    playheadFrac.value = Math.min(1, Math.max(0, idxF - idx))
    currentBarIdx.value = idx
    const fb = flatBars.value
    if (idx >= 0 && idx < fb.length) {
      const ab = fb[idx].absBar
      if (ab !== currentBar.value) {
        currentBar.value = ab
        if (autoscroll.value) scrollToBar(ab)
      }
    }
    // sample per-stem VU levels only while the mixer panel is open (keeps the
    // tab cursor smooth when it's closed).
    if (cfgOpen.value) {
      const lv = {}
      for (const tid of trackGains.keys()) lv[tid] = trackLevel(tid)
      trackLevels.value = lv
    }
    raf = requestAnimationFrame(loopBacking)
  }
  function stopBacking() {
    cancelCountIn()
    stopSources()
    pausedAt = 0
    playing.value = false
    usingBacking = false
    if (raf) cancelAnimationFrame(raf)
    stopClicks()
    trackLevels.value = {}
    currentBar.value = 0
    masterCur.value = 0
    posAudio.value = 0
  }

  // mark a section's start at the current playback time
  function markSection(absBar) {
    markers[absBar] = +currentPos().toFixed(2)
  }
  function clearMarker(absBar) { delete markers[absBar] }
  // set a marker by hand (original-timeline seconds); negative/NaN clears it
  function setMarker(absBar, t) {
    if (t == null || !isFinite(t) || t < 0) { delete markers[absBar]; return }
    markers[absBar] = +t.toFixed(2)
  }
  function fmtTime(t) {
    if (t == null) return '—'
    const m = Math.floor(t / 60)
    const s = Math.floor(t % 60)
    const d = Math.floor((t % 1) * 10)
    return `${m}:${String(s).padStart(2, '0')}.${d}`
  }
  // theoretical time of a bar from the tempo, with bar 1 at 0s
  function theoTime(absBar) {
    const i = idxOfBar(absBar)
    return i < 0 ? 0 : i * (60 / trackBpm.value) * beatsPerBar.value
  }

  // persist sync (debounced)
  let syncTimer = null
  let gridResyncTimer = null
  watch([offset, trackBpm, masterVol, masterMuted, variants, activeVariant, () => ({ ...markers })], () => {
    // a grid change (offset/tempo/markers) moves the audio↔bar mapping: re-anchor
    // any live MP3 overrides. Debounced: dragging a grid line in the sync editor
    // fires this per mousemove, and restarting the sources that often crackles.
    clearTimeout(gridResyncTimer)
    gridResyncTimer = setTimeout(resyncOverrides, 150)
    if (!hasBacking.value || props.songId == null) return
    clearTimeout(syncTimer)
    syncTimer = setTimeout(() => {
      const data = {
        offset: offset.value,
        bpm: trackBpm.value,
        master_vol: masterVol.value,
        master_muted: masterMuted.value,
        variants: variants.value,
        activeVariant: activeVariant.value,
        markers: Object.keys(markers).map((b) => ({ bar: Number(b), time: markers[b] })),
      }
      setBackingSync(props.songId, data).catch(() => {})
    }, 600)
  })

  async function onLoadTrack(e) {
    const files = e.target.files ? Array.from(e.target.files) : []
    e.target.value = '' // allow re-picking the same file
    if (!files.length) return
    // one loader for both kinds: a .mid becomes the song's MIDI backing, audio
    // files become backing-track stems.
    const isMidi = (f) => /\.midi?$/i.test(f.name) || f.type === 'audio/midi' || f.type === 'audio/x-midi'
    const mids = files.filter(isMidi)
    const audio = files.filter((f) => !isMidi(f))
    try {
      for (const file of audio) {
        await addBackingTrack(props.songId, file, file.name.replace(/\.[^.]+$/, ''))
      }
      for (const file of mids) { // one MIDI per song — the last wins
        await uploadMidi(props.songId, file)
        if (midiPlayer) { midiPlayer.destroy(); midiPlayer = null }
        hasMidi.value = true
      }
      if (mids.length && !audio.length) source.value = 'midi'
      emit('changed') // reload to pick up the new track(s)
    } catch (err) { alert(String(err)) }
  }
  async function removeTrack(tid) {
    if (usingBacking) stopBacking()
    try { await deleteBackingTrack(props.songId, tid); emit('changed') } catch (err) { alert(String(err)) }
  }
  // --- MP3 channel overrides (bind an EXISTING backing stem to a MIDI channel) -
  // Override reuses an already-uploaded backing stem: binding sets its
  // midi_channel so it replaces that channel's synth sound during MIDI playback.
  // Unbinding returns it to the standalone backing-tracks panel. No new upload.
  function bindOverride(g, tid) {
    if (trackById.value[tid] == null) return
    seededOverride.add(tid)     // local state now owns this binding
    overrideCh[tid] = g         // reactive → mutes the channel + starts the MP3 if playing
    ensureBuffer(tid)           // decode on demand in case it wasn't loaded yet
    refreshMidiChannels()
    if (!pubTok && props.songId != null) updateBackingTrack(props.songId, tid, { midi_channel: g }).catch(() => {})
  }
  function unbindOverride(tid) {
    delete overrideCh[tid]      // reactive → unmutes the channel, stops the MP3
    refreshMidiChannels()
    if (!pubTok && props.songId != null) updateBackingTrack(props.songId, tid, { midi_channel: null }).catch(() => {})
  }
  async function detectTempo() {
    const t0 = backingStems.value[0]
    if (!t0) return
    try {
      if (!buffersReady.value) await loadBuffers()
      const buf = buffers.get(t0.id)
      if (!buf) return
      const res = await guess(buf)
      if (res && res.bpm) trackBpm.value = Math.round(res.bpm)
    } catch (err) { alert('Tempo detection failed: ' + err) }
  }

  // --- MIDI engine -------------------------------------------------------- //
  // currentTime is the song-timeline position (seconds at the file's base
  // tempo), so the bar grid maps with the file's own bpm regardless of the
  // playback-rate (tempo) override.
  function secPerBar() { return (60 / midiBpm.value) * beatsPerBar.value }
  // Precompute each play-order bar's start time (seconds) from the MIDI's own
  // ticks + tempo map, so the bar highlight follows the file exactly (not an
  // approximate constant-tempo guess).
  function buildMidiBarTimes() {
    midiBarTimes = []
    midiBeatTimes = []
    if (!midiPlayer || !midiPlayer.ppq) return
    const ppq = midiPlayer.ppq
    const fb = flatBars.value
    // Accumulate ticks bar by bar so each bar's own time signature is honoured
    // (a 2/4 bar is half a 4/4 bar); the bar grid + metronome stay in sync.
    // Empty sig means 4/4 (the parser leaves the default empty).
    let tick = 0
    for (let k = 0; k < fb.length; k++) {
      midiBarTimes.push(midiPlayer.ticksToSeconds(tick))
      const [num, den] = parseSig(fb[k].sig || '4/4')
      const beatTicks = ppq * 4 / den
      for (let j = 0; j < num; j++) midiBeatTimes.push(midiPlayer.ticksToSeconds(tick + j * beatTicks))
      tick += num * beatTicks
    }
  }
  function midiBarTime(absBar) {
    const i = Math.max(0, idxOfBar(absBar))
    if (midiBarTimes.length) return midiBarTimes[Math.min(i, midiBarTimes.length - 1)] || 0
    return i * secPerBar()
  }
  function midiBarFromTime(t) {
    const fb = flatBars.value
    if (!fb.length) return 0
    if (midiBarTimes.length) {
      let idx = 0
      for (let k = 0; k < midiBarTimes.length; k++) {
        if (midiBarTimes[k] <= t + 1e-3) idx = k; else break
      }
      return fb[Math.min(idx, fb.length - 1)].absBar
    }
    const idx = Math.min(fb.length - 1, Math.max(0, Math.floor(t / secPerBar() + 1e-3)))
    return fb[idx].absBar
  }
  // fractional play-order bar index at MIDI song-time t (for mapping to audio time
  // via the backing sync map indexToTime, so overrides follow the same grid).
  function midiFracIndex(t) {
    const bt = midiBarTimes
    if (!bt.length) return 0
    for (let k = 0; k < bt.length; k++) {
      const t0 = bt[k]
      const t1 = (k + 1 < bt.length) ? bt[k + 1] : midiDur.value
      if (t < t1 || k === bt.length - 1) {
        const f = t1 > t0 ? (t - t0) / (t1 - t0) : 0
        return k + Math.max(0, Math.min(1, f))
      }
    }
    return 0
  }
  // MIDI-file time (s) of a fractional play-order bar index — inverse of
  // midiFracIndex, for seeking the sequencer from an audio-timeline position.
  function midiTimeOfIndex(i) {
    const bt = midiBarTimes
    if (!bt.length) return 0
    const k = Math.max(0, Math.min(bt.length - 1, Math.floor(i)))
    const t0 = bt[k]
    const t1 = (k + 1 < bt.length) ? bt[k + 1] : midiDur.value
    return t0 + Math.max(0, Math.min(1, i - k)) * (t1 - t0)
  }
  // Seek from a position on the AUDIO timeline (the sync editor's clock),
  // whatever the active source: direct for the backing stems, mapped through
  // the tempo map for the MIDI sequencer.
  function seekAudio(t) {
    const tt = Math.max(0, t || 0)
    if (source.value === 'midi') seekSong(midiTimeOfIndex(Math.max(0, timeToIndex(tt))))
    else seekTo(tt)
  }
  // Seek to a fractional play-order bar index (a click INSIDE a tab bar:
  // index + fraction of the bar), live or paused, on either source.
  function seekIndex(fi) {
    const f = Math.max(0, fi || 0)
    if (source.value === 'midi') seekSong(midiTimeOfIndex(f))
    else seekTo(Math.max(0, indexToTime(f)))
  }

  // --- global tempo map applied to MIDI playback ----------------------------
  // When the song has backing audio, its sync map (offset/trackBpm/markers) is
  // the ONE timeline of the song: the MIDI sequencer is rate-warped so every
  // bar spans the same wall-clock time as that bar in the audio. An MP3 channel
  // override can then play at the plain user speed and stays in sync by
  // construction (no per-segment tempo guessing).
  function warpActive() {
    return hasBacking.value && midiBarTimes.length > 0 && trackBpm.value > 0 && isFinite(trackBpm.value)
  }
  // Sequencer rate for the bar under MIDI-time t: (MIDI bar duration) / (audio
  // bar duration). >1 = the file's bar is longer than the audio's, so run faster.
  function midiWarpRate(t) {
    const i = midiFracIndex(t)
    const k = Math.max(0, Math.min(midiBarTimes.length - 1, Math.floor(i)))
    const m0 = midiBarTimes[k]
    const m1 = (k + 1 < midiBarTimes.length) ? midiBarTimes[k + 1] : midiDur.value
    const ad = indexToTime(k + 1) - indexToTime(k)
    const md = m1 - m0
    if (!(md > 0.001) || !(ad > 0.001) || !isFinite(ad)) return 1
    return md / ad
  }
  // the user's tempo knob as a plain factor (1 = original speed)
  function midiUserFactor() {
    return (midiTempo.value > 0 && midiBpm.value > 0) ? midiTempo.value / midiBpm.value : 1
  }
  function startMidiClock() { if (!midiRaf) midiRaf = requestAnimationFrame(midiClock) }
  function stopMidiClock() { if (midiRaf) { cancelAnimationFrame(midiRaf); midiRaf = null } }
  function midiClock() {
    if (!midiPlayer || !playing.value) { midiRaf = null; return }
    midiCur.value = midiPlayer.currentTime
    // tempo-map warp: re-aim the sequencer rate at the current bar's ratio.
    // Cheap (one map lookup); only pushed to the worklet on a real change.
    if (warpActive()) {
      const r = midiUserFactor() * midiWarpRate(midiCur.value)
      if (!(Math.abs(r - lastWarpRate) < 0.002)) { midiPlayer.setTempo(r); lastWarpRate = r }
      // drift guard for MP3 overrides: the warp is exact per bar but rate
      // changes land on frame boundaries, so tiny errors can accumulate on long
      // songs. Compare where the override audio IS vs where the map says it
      // SHOULD be, and re-anchor past 60ms (at most once per second).
      if (ovAnchor && overrideNodes.size && actx && actx.currentTime - lastDriftFix > 1) {
        const exp = indexToTime(midiFracIndex(midiCur.value))
        const act = ovAnchor.audioAt + (actx.currentTime - ovAnchor.ctxT) * ovAnchor.rate
        if (isFinite(exp) && Math.abs(act - exp) > 0.06) { lastDriftFix = actx.currentTime; startOverrides() }
      } else if (!overrideNodes.size && overrideOf.value.size && actx && actx.currentTime - lastDriftFix > 1) {
        // watchdog: overrides are bound but NOTHING is playing — e.g. the start
        // was anchored on a stale sequencer position and skipped past the buffer
        // end. Restart as long as an audible binding should be sounding here.
        const anySolo = midiSoloSet.size > 0
        const exp = indexToTime(midiFracIndex(midiCur.value))
        for (const [g, t] of overrideOf.value) {
          if (midiMute.has(g) || (anySolo && !midiSoloSet.has(g))) continue
          const buf = buffers.get(t.id)
          if (buf && isFinite(exp) && exp >= -0.5 && exp < buf.duration - 0.25) {
            lastDriftFix = actx.currentTime
            startOverrides()
            break
          }
        }
      }
    }
    // loop region: seek back to the region start once past its end.
    if (hasLoop.value) {
      const ei = idxOfBar(loopEnd.value)
      const endT = (ei + 1 < midiBarTimes.length) ? midiBarTimes[ei + 1] : midiDur.value
      if (midiCur.value >= endT - 0.01) {
        const lt = midiBarTime(loopStart.value)
        midiPlayer.seq.currentTime = lt
        midiCur.value = lt // the getter lags the seek (worklet round-trip)
        resyncClicks()
        resyncOverrides(lt)
      }
    } else if (isPattern.value && midiDur.value > 0 && midiCur.value >= midiDur.value - 0.08) {
      // patterns loop the whole file forever — seek back just before the end so
      // the sequencer doesn't pause on reaching it.
      midiPlayer.seq.currentTime = 0
      midiCur.value = 0
      resyncClicks()
      resyncOverrides(0)
    }
    const ab = midiBarFromTime(midiCur.value)
    if (ab !== currentBar.value) {
      currentBar.value = ab
      if (autoscroll.value) scrollToBar(ab)
    }
    // play-order index + fraction through the current bar, for the tab cursor
    if (midiBarTimes.length) {
      const bi = Math.max(0, idxOfBar(ab))
      currentBarIdx.value = bi
      const t0 = midiBarTimes[bi] || 0
      const t1 = (bi + 1 < midiBarTimes.length) ? midiBarTimes[bi + 1] : midiDur.value
      playheadFrac.value = t1 > t0 ? Math.min(1, Math.max(0, (midiCur.value - t0) / (t1 - t0))) : 0
    }
    // sample per-channel VU levels only while the mixer panel is open (saves
    // per-frame work so the tab cursor stays smooth when it's closed).
    if (cfgOpen.value && midiPlayer.channelLevel) {
      const lv = {}
      for (const g of midiPlayer.channels) lv[g] = midiPlayer.channelLevel(g)
      midiLevels.value = lv
    }
    // metronome handled by the shared clickScheduler (same as synth/track).
    midiRaf = requestAnimationFrame(midiClock)
  }

  // Mixer intent (separate from the effective per-channel mute spessasynth gets):
  // mute is per channel; solo too. With ≥1 solo, only soloed channels sound.
  const midiMute = new Set()
  const midiSoloSet = new Set()
  const midiOrder = ref([]) // custom row order (array of channel g); [] = by name
  const midiRev = {}    // g -> reverb send 0..127
  const midiChorusCh = {} // g -> chorus send 0..127
  const midiVol = {}    // g -> channel gain
  const midiPan = {}    // g -> pan -1..1 (auto-spread default)
  const midiOct = {}    // g -> octave shift (-2..2)
  const midiProg = {}   // g -> instrument program override (0..127, main font)
  const midiPatch = {}  // g -> { font, bank, program, name } — instrument from ANY font
  const midiBright = {} // g -> brightness / filter cutoff CC74 (0..127, 64 = neutral)
  const midiDecay = {}  // g -> release time CC72 (0..127, 64 = neutral)
  // g -> pedalboard { drive: {on,drive,tone,level}, comp: {on,amount,sustain},
  // delay: {on,time,fb,mix} } — per-channel insert chain (all knobs 0..100)
  const midiPedal = {}
  const PEDAL_DEFAULTS = {
    comp: { on: false, amount: 50, sustain: 40 },
    drive: { on: false, drive: 50, tone: 60, level: 50 },
    tube: { on: false, drive: 50, tone: 60, level: 50 },
    vol: { on: false, level: 50 },
    delay: { on: false, time: 45, fb: 35, mix: 35 },
    reverb: { on: false, size: 50, mix: 35 },
  }
  function normPedal(cfg) {
    if (!cfg) return null
    const out = {}
    for (const k of Object.keys(PEDAL_DEFAULTS)) {
      out[k] = { ...PEDAL_DEFAULTS[k], ...(cfg[k] || {}), on: !!(cfg[k] && cfg[k].on) }
    }
    return out
  }
  const MIDI_BRIGHT_DEF = 64
  const MIDI_DECAY_DEF = 64
  // default stereo position: spread melodic instruments across the field.
  function autoPan(i, n) { return n <= 1 ? 0 : -0.6 + 1.2 * (i / (n - 1)) }
  function applyMidiMix() {
    if (!midiPlayer) return
    // keep GP helper-track channels (@$Chords$@ / @$Strumming$@) silent — they're
    // excluded from the mixer rows but still exist in the synth.
    for (const g of (midiPlayer.mutedChannels || [])) midiPlayer.setMute(g, true)
    const anySolo = midiSoloSet.size > 0
    const rows = midiPlayer.channelInfo()
    const melodic = rows.filter((r) => !r.drum)
    midiChannels.value = rows.map((r) => {
      const userEff = midiMute.has(r.g) || (anySolo && !midiSoloSet.has(r.g))
      // a bound MP3 override always silences the synth channel (the MP3 plays in
      // its place); it stays silent too when the user muted/soloed-out the channel.
      const hasOverride = overrideOf.value.has(r.g)
      midiPlayer.setMute(r.g, userEff || hasOverride)
      // (re)post our per-channel sends: the file's own CCs (written by the
      // sequencer at t=0) can stomp ours, so we re-apply here (also ~300ms after play).
      const rev = midiRev[r.g] != null ? midiRev[r.g] : MIDI_REV_BASE
      const cho = midiChorusCh[r.g] != null ? midiChorusCh[r.g] : 0
      midiRev[r.g] = rev; midiChorusCh[r.g] = cho
      midiPlayer.setChannelReverb(r.g, rev)
      midiPlayer.setChannelChorus(r.g, cho)
      // brightness (filter cutoff) + decay (release): default neutral (64)
      const bright = midiBright[r.g] != null ? midiBright[r.g] : MIDI_BRIGHT_DEF
      const decay = midiDecay[r.g] != null ? midiDecay[r.g] : MIDI_DECAY_DEF
      midiBright[r.g] = bright; midiDecay[r.g] = decay
      midiPlayer.setChannelBrightness(r.g, bright)
      midiPlayer.setChannelDecay(r.g, decay)
      // pedal insert (boost/crunch) — re-applied so the routing survives rebuilds
      midiPlayer.setChannelPedal(r.g, midiPedal[r.g] || null)
      // pan (auto-spread default), octave shift, instrument override
      let pan = midiPan[r.g]
      if (pan == null) pan = r.drum ? 0 : autoPan(melodic.findIndex((m) => m.g === r.g), melodic.length)
      midiPan[r.g] = pan
      midiPlayer.setPan(r.g, pan)
      const oct = midiOct[r.g] || 0
      midiPlayer.setOctave(r.g, oct)
      const prog = midiProg[r.g] != null ? midiProg[r.g] : midiPlayer.programOf(r.g)
      if (midiProg[r.g] != null) midiPlayer.setProgram(r.g, prog)
      if (midiVol[r.g] == null) midiVol[r.g] = r.gain
      // cross-font instrument override (takes precedence over the GM program)
      const pt = !r.drum ? midiPatch[r.g] : null
      if (pt) applyChannelPatch(r.g)
      let name = r.drum ? 'Drums'
        : pt ? `${shortFont(pt.font)}: ${pt.name}`
          : (midiPlayer.gmNames[prog] || r.name)
      // channels moved to a secondary MIDI port by channel-separation can share a
      // name; tag them with the port so the rows stay distinct.
      const portTag = r.g >= 16 ? ` · P${Math.floor(r.g / 16) + 1}` : ''
      const trackName = (r.trackName || name) + portTag
      const ov = overrideOf.value.get(r.g) || null
      return {
        ...r, name, trackName, gain: midiVol[r.g], muted: midiMute.has(r.g), solo: midiSoloSet.has(r.g),
        reverb: rev, chorus: cho, pan, octave: oct, program: prog, bright, decay, patch: pt || null,
        pedal: midiPedal[r.g] || null,
        override: ov ? { id: ov.id, name: ov.name } : null,
      }
    }).sort((a, b) => {
      // custom drag order first (if set), else alphabetical by track name
      const ia = midiOrder.value.indexOf(a.g)
      const ib = midiOrder.value.indexOf(b.g)
      if (ia !== -1 || ib !== -1) return (ia === -1 ? 1e9 : ia) - (ib === -1 ? 1e9 : ib)
      return a.trackName.localeCompare(b.trackName) || a.g - b.g
    })
    // keep the MP3 overrides lined up with whatever the mute/solo/tempo state is now.
    resyncOverrides()
  }
  function refreshMidiChannels() { applyMidiMix() } // re-read names/gain + re-apply mix

  // --- per-song persistence of the MIDI mixer (master + per-channel) ---------
  function midiMixData() {
    const ch = {}
    // per-channel settings carry the GP track name so a later load can follow
    // the track if regeneration reshuffles the global channel numbers.
    const names = {}
    if (midiPlayer) for (const r of midiPlayer.channelInfo()) names[r.g] = r.trackName
    for (const g of (midiPlayer ? midiPlayer.channels : [])) {
      ch[g] = {
        tn: names[g] || undefined,
        m: midiMute.has(g) ? 1 : 0,
        s: midiSoloSet.has(g) ? 1 : 0,
        v: midiVol[g] != null ? midiVol[g] : 1,
        r: midiRev[g] != null ? midiRev[g] : MIDI_REV_BASE,
        c: midiChorusCh[g] != null ? midiChorusCh[g] : 0,
        pn: midiPan[g],
        o: midiOct[g] || 0,
        pg: midiProg[g],
        op: midiPatch[g] ? { f: midiPatch[g].font, b: midiPatch[g].bank, p: midiPatch[g].program, n: midiPatch[g].name } : undefined,
        br: midiBright[g] != null ? midiBright[g] : MIDI_BRIGHT_DEF,
        dc: midiDecay[g] != null ? midiDecay[g] : MIDI_DECAY_DEF,
        fxp: midiPedal[g] ? {
          dr: { o: midiPedal[g].drive.on ? 1 : 0, d: midiPedal[g].drive.drive, t: midiPedal[g].drive.tone, l: midiPedal[g].drive.level },
          co: { o: midiPedal[g].comp.on ? 1 : 0, a: midiPedal[g].comp.amount, s: midiPedal[g].comp.sustain },
          dl: { o: midiPedal[g].delay.on ? 1 : 0, t: midiPedal[g].delay.time, f: midiPedal[g].delay.fb, m: midiPedal[g].delay.mix },
          rv: { o: midiPedal[g].reverb.on ? 1 : 0, s: midiPedal[g].reverb.size, m: midiPedal[g].reverb.mix },
          tb: { o: midiPedal[g].tube.on ? 1 : 0, d: midiPedal[g].tube.drive, t: midiPedal[g].tube.tone, l: midiPedal[g].tube.level },
          vl: { o: midiPedal[g].vol.on ? 1 : 0, l: midiPedal[g].vol.level },
        } : undefined,
      }
    }
    return { master: { ...midiFx }, ch, order: midiOrder.value }
  }
  // reorder mixer rows (drag) by their displayed index; persisted in midi_mix.
  function moveMidiChannel(fromIdx, toIdx) {
    const rows = midiChannels.value
    if (fromIdx < 0 || toIdx < 0 || fromIdx >= rows.length || toIdx >= rows.length || fromIdx === toIdx) return
    const order = rows.map((r) => r.g)
    const [x] = order.splice(fromIdx, 1)
    order.splice(toIdx, 0, x)
    midiOrder.value = order
    applyMidiMix(); persistMidiMix()
  }
  function applyMidiMixData(d) {
    // reset everything to defaults first, so nothing leaks between songs
    midiMute.clear(); midiSoloSet.clear()
    for (const m of [midiRev, midiChorusCh, midiVol, midiPan, midiOct, midiProg, midiPatch, midiBright, midiDecay, midiPedal]) {
      for (const k of Object.keys(m)) delete m[k]
    }
    Object.assign(midiFx, MIDI_FX_DEFAULTS)
    midiOrder.value = []
    if (!d) return
    if (d.master && typeof d.master === 'object') Object.assign(midiFx, d.master)
    // Reconcile saved channels with the CURRENT layout: regeneration can move a
    // track to another global channel (port separation), so follow the saved
    // track name (tn) when the channel under a key no longer matches it.
    let chMap = d.ch || {}
    const orderMap = {} // saved g -> current g
    if (midiPlayer) {
      const nameOfG = {}
      const gOfName = {}
      for (const r of midiPlayer.channelInfo()) {
        nameOfG[r.g] = r.trackName
        if (gOfName[r.trackName] == null) gOfName[r.trackName] = r.g
      }
      const remapped = {}
      for (const k of Object.keys(chMap)) {
        const c = chMap[k] || {}
        let g = Number(k)
        if (c.tn && nameOfG[g] !== c.tn && gOfName[c.tn] != null) g = gOfName[c.tn]
        orderMap[Number(k)] = g
        if (remapped[g] == null) remapped[g] = c
      }
      chMap = remapped
    }
    if (Array.isArray(d.order)) {
      midiOrder.value = d.order.map((g) => (orderMap[g] != null ? orderMap[g] : g))
    }
    for (const k of Object.keys(chMap)) {
      const g = Number(k); const c = chMap[k] || {}
      if (c.m) midiMute.add(g)
      if (c.s) midiSoloSet.add(g)
      // channel volume: 100% is the ceiling now (old saves could carry boosts)
      if (c.v != null) { const v = Math.min(1, c.v); midiVol[g] = v; midiPlayer.setVolume(g, v) }
      if (c.r != null) midiRev[g] = c.r
      if (c.c != null) midiChorusCh[g] = c.c
      if (c.pn != null) midiPan[g] = c.pn
      if (c.o != null) midiOct[g] = c.o
      if (c.pg != null) midiProg[g] = c.pg
      if (c.op && c.op.f) midiPatch[g] = { font: c.op.f, bank: c.op.b || 0, program: c.op.p || 0, name: c.op.n || '' }
      if (c.br != null) midiBright[g] = c.br
      if (c.dc != null) midiDecay[g] = c.dc
      if (c.fxp) {
        const f = c.fxp
        midiPedal[g] = (f.dr || f.co || f.dl || f.rv || f.tb || f.vl)
          ? normPedal({
            drive: f.dr ? { on: !!f.dr.o, drive: f.dr.d, tone: f.dr.t, level: f.dr.l } : null,
            comp: f.co ? { on: !!f.co.o, amount: f.co.a, sustain: f.co.s } : null,
            delay: f.dl ? { on: !!f.dl.o, time: f.dl.t, fb: f.dl.f, mix: f.dl.m } : null,
            reverb: f.rv ? { on: !!f.rv.o, size: f.rv.s, mix: f.rv.m } : null,
            tube: f.tb ? { on: !!f.tb.o, drive: f.tb.d, tone: f.tb.t, level: f.tb.l } : null,
            vol: f.vl ? { on: !!f.vl.o, level: f.vl.l } : null,
          })
          // legacy flat shape (drive-only pedal)
          : normPedal({ drive: { on: !!f.o, drive: f.d, tone: f.t, level: f.l } })
      }
    }
  }
  let midiMixTimer = null
  function persistMidiMix() {
    if (!midiPlayer || props.songId == null || pubTok) return // read-only public view never persists
    clearTimeout(midiMixTimer)
    midiMixTimer = setTimeout(() => { setMidiMix(props.songId, midiMixData()).catch(() => {}) }, 500)
  }

  function toggleMidiMute(g) {
    midiMute.has(g) ? midiMute.delete(g) : midiMute.add(g)
    applyMidiMix(); persistMidiMix()
  }
  function toggleMidiSolo(g) {
    midiSoloSet.has(g) ? midiSoloSet.delete(g) : midiSoloSet.add(g)
    applyMidiMix(); persistMidiMix()
  }
  function midiUnmuteAll() {
    midiMute.clear()
    midiSoloSet.clear()
    applyMidiMix(); persistMidiMix()
  }
  function setMidiVolume(g, v) {
    if (!midiPlayer) return
    v = Math.min(1, Math.max(0, v)) // unity is the ceiling: cut yes, boost no
    midiVol[g] = v
    midiPlayer.setVolume(g, v)
    const row = midiChannels.value.find((r) => r.g === g)
    if (row) row.gain = v // update the slider without a full refresh
    persistMidiMix()
  }
  function setMidiReverb(g, v) {
    if (!midiPlayer) return
    const val = Math.max(0, Math.min(127, Math.round(v)))
    midiRev[g] = val
    midiPlayer.setChannelReverb(g, val)
    const row = midiChannels.value.find((r) => r.g === g)
    if (row) row.reverb = val
    persistMidiMix()
  }
  function setMidiChorus(g, v) {
    if (!midiPlayer) return
    const val = Math.max(0, Math.min(127, Math.round(v)))
    midiChorusCh[g] = val
    midiPlayer.setChannelChorus(g, val)
    const row = midiChannels.value.find((r) => r.g === g)
    if (row) row.chorus = val
    persistMidiMix()
  }
  function setMidiBrightness(g, v) {
    if (!midiPlayer) return
    const val = Math.max(0, Math.min(127, Math.round(v)))
    midiBright[g] = val
    midiPlayer.setChannelBrightness(g, val)
    const row = midiChannels.value.find((r) => r.g === g)
    if (row) row.bright = val
    persistMidiMix()
  }
  function setMidiDecay(g, v) {
    if (!midiPlayer) return
    const val = Math.max(0, Math.min(127, Math.round(v)))
    midiDecay[g] = val
    midiPlayer.setChannelDecay(g, val)
    const row = midiChannels.value.find((r) => r.g === g)
    if (row) row.decay = val
    persistMidiMix()
  }
  // --- global channel presets: named instrument+fx bundles ------------------
  // A preset carries the SOUND of a row (cross-font patch or GM program,
  // sends, brightness/decay, pedalboard) — not its mix (volume/pan/mute) —
  // and is stored server-side, reusable on every song.
  const channelPresets = ref([])
  async function loadChannelPresets() {
    if (pubTok) return
    try { channelPresets.value = (await listChannelPresets()).presets || [] } catch { /* ignore */ }
  }
  function captureChannelPreset(g) {
    return {
      patch: midiPatch[g] ? { ...midiPatch[g] } : null,
      program: midiProg[g] != null ? midiProg[g] : null,
      rev: midiRev[g] != null ? midiRev[g] : MIDI_REV_BASE,
      cho: midiChorusCh[g] != null ? midiChorusCh[g] : 0,
      br: midiBright[g] != null ? midiBright[g] : MIDI_BRIGHT_DEF,
      dc: midiDecay[g] != null ? midiDecay[g] : MIDI_DECAY_DEF,
      pedal: midiPedal[g] ? JSON.parse(JSON.stringify(midiPedal[g])) : null,
    }
  }
  async function saveChannelPresetAs(name, g, id = '') {
    const r = await saveChannelPreset(name, captureChannelPreset(g), id)
    channelPresets.value = r.presets || []
  }
  async function removeChannelPreset(id) {
    const r = await deleteChannelPreset(id)
    channelPresets.value = r.presets || []
  }
  async function applyChannelPreset(g, preset) {
    if (!midiPlayer || !preset) return
    const d = preset.data || {}
    if (d.patch && d.patch.font) {
      midiPatch[g] = { font: d.patch.font, bank: d.patch.bank || 0, program: d.patch.program || 0, name: d.patch.name || '' }
      delete midiProg[g]
    } else {
      delete midiPatch[g]
      if (d.program != null) midiProg[g] = d.program
      else delete midiProg[g]
      midiPlayer.clearChannelPatch(g)
    }
    midiRev[g] = d.rev != null ? d.rev : MIDI_REV_BASE
    midiChorusCh[g] = d.cho != null ? d.cho : 0
    midiBright[g] = d.br != null ? d.br : MIDI_BRIGHT_DEF
    midiDecay[g] = d.dc != null ? d.dc : MIDI_DECAY_DEF
    if (d.pedal) midiPedal[g] = normPedal(d.pedal)
    else delete midiPedal[g]
    // the patch's font may not be loaded yet (font load resets the synth)
    if (await ensureFonts()) reapplyEverything()
    else applyMidiMix()
    persistMidiMix()
  }

  // Reset ONE channel to its defaults: file instrument (patch/program), unity
  // volume, auto pan, base sends, neutral brightness/decay, octave 0, pedal
  // off, unmuted/unsoloed. applyMidiMix re-seeds the defaults for the deleted
  // keys and pushes everything to the synth.
  function resetMidiChannel(g) {
    if (!midiPlayer) return
    midiMute.delete(g)
    midiSoloSet.delete(g)
    for (const m of [midiVol, midiPan, midiRev, midiChorusCh, midiOct, midiProg, midiPatch, midiBright, midiDecay, midiPedal]) delete m[g]
    midiVol[g] = 1
    midiPlayer.setVolume(g, 1)
    midiPlayer.setOctave(g, 0)
    midiPlayer.clearChannelPatch(g)
    midiPlayer.setChannelPedal(g, null)
    applyMidiMix()
    persistMidiMix()
  }
  function setMidiPedal(g, cfg) {
    if (!midiPlayer) return
    if (cfg) midiPedal[g] = normPedal(cfg)
    else delete midiPedal[g]
    midiPlayer.setChannelPedal(g, midiPedal[g] || null)
    const row = midiChannels.value.find((r) => r.g === g)
    if (row) row.pedal = midiPedal[g] || null
    persistMidiMix()
  }
  function setMidiPan(g, v) {
    if (!midiPlayer) return
    const val = Math.max(-1, Math.min(1, v))
    midiPan[g] = val
    midiPlayer.setPan(g, val)
    const row = midiChannels.value.find((r) => r.g === g)
    if (row) row.pan = val
    persistMidiMix()
  }
  function setMidiOctave(g, o) {
    if (!midiPlayer) return
    const val = Math.max(-2, Math.min(2, Math.round(o)))
    midiOct[g] = val
    midiPlayer.setOctave(g, val)
    const row = midiChannels.value.find((r) => r.g === g)
    if (row) row.octave = val
    persistMidiMix()
  }
  function setMidiProgram(g, p) {
    if (!midiPlayer) return
    const val = Math.max(0, Math.min(127, p | 0))
    midiProg[g] = val
    midiPlayer.setProgram(g, val)
    const row = midiChannels.value.find((r) => r.g === g)
    if (row) { row.program = val; row.name = midiPlayer.gmNames[val] || row.name }
    persistMidiMix()
  }

  // --- cross-font instruments: pick any preset from any uploaded soundfont ----- //
  // Short label for a font filename, for the "Font: Instrument" mixer labels.
  function shortFont(name) {
    const base = String(name || '').replace(/\.(sf2|sf3|dls)$/i, '')
    if (base.length <= 10) return base
    const words = base.split(/[\s_\-.]+/).filter(Boolean)
    if (words.length > 1) return words.map((w) => w[0].toUpperCase()).join('').slice(0, 4)
    return base.slice(0, 10)
  }
  // Load the preset list of every uploaded soundfont (names only; cheap, cached).
  async function loadCatalog() {
    try {
      const info = await soundfontInfo()
      const files = info.files || []
      const out = []
      for (const f of files) {
        const tags = (info.tags || {})[f] || [] // user tags, fed to the fuzzy search
        try {
          const d = await soundfontPresets(f)
          out.push({ font: f, tags, presets: (d.presets || []).filter((p) => !p.drum) })
        } catch { out.push({ font: f, tags, presets: [] }) }
      }
      soundfontCatalog.value = out
    } catch { /* ignore */ }
  }
  // Select a channel's stored patch on the synth. Assumes the patch's font is
  // ALREADY loaded (see ensureFonts) — selecting a preset never resets the synth,
  // only addFont does. Drops back to the file/GM instrument when there's no patch.
  function applyChannelPatch(g) {
    if (!midiPlayer) return
    const pt = midiPatch[g]
    if (!pt) { midiPlayer.clearChannelPatch(g); return }
    const offset = pt.font === soundfontSel.value ? 0 : midiPlayer.fontOffset(pt.font)
    midiPlayer.setChannelPatch(g, pt.bank || 0, 0, pt.program || 0, offset)
  }
  // Load every secondary font referenced by a channel patch that isn't loaded yet.
  // Each addFont triggers a full synth reset, so returns true if anything loaded
  // (the caller must then re-apply the whole mix).
  async function ensureFonts() {
    if (!midiPlayer || pubTok) return false // cross-font fonts need the authed library
    const needed = new Set()
    for (const g of Object.keys(midiPatch)) {
      const f = midiPatch[g] && midiPatch[g].font
      if (f && f !== soundfontSel.value) needed.add(f)
    }
    let loaded = false
    for (const f of needed) {
      if (midiPlayer.hasFont(f)) continue
      try { await midiPlayer.addFont(f, await fetchSoundfontByName(f)); loaded = true } catch { /* skip */ }
    }
    return loaded
  }
  // Re-push the full player state after a synth reset (adding a soundfont resets
  // every channel): master fx that live on the synth, transpose, then the per-
  // channel mix (mute/sends/pan/octave/program + cross-font patches).
  function reapplyEverything() {
    if (!midiPlayer) return
    midiPlayer.setMasterChorus(midiFx.chorus)
    midiPlayer.setTranspose((props.song && props.song.transpose) || 0)
    applyMidiMix()
  }
  // Assign a channel an instrument from any font (preset = {name,program,bank}), or
  // clear it back to the file's own GM instrument when preset is null.
  async function setChannelInstrument(g, font, preset) {
    if (!midiPlayer) return
    const row = midiChannels.value.find((r) => r.g === g)
    if (!preset) {
      delete midiPatch[g]
      midiPlayer.clearChannelPatch(g)
      if (row) { row.patch = null; row.name = midiPlayer.gmNames[midiPlayer.programOf(g)] || row.name }
    } else {
      midiPatch[g] = { font, bank: preset.bank || 0, program: preset.program || 0, name: preset.name }
    }
    // Loading a new font resets the synth, wiping every channel — so re-apply the
    // whole mix in that case; otherwise just (re)select this one channel.
    if (await ensureFonts()) reapplyEverything()
    else {
      applyChannelPatch(g)
      if (preset && row) { row.patch = midiPatch[g]; row.name = `${shortFont(font)}: ${preset.name}` }
    }
    persistMidiMix()
  }
  watch(midiTempo, (v) => {
    if (midiPlayer && v > 0) {
      midiPlayer.setTempo(v / midiBpm.value)
      lastWarpRate = 0 // let the next midiClock frame re-apply the warped rate
      resyncOverrides()
    }
  })
  watch([cfgOpen, source], async () => {
    if (cfgOpen.value && source.value === 'midi') {
      try { await ensureMidi() } catch (e) { midiErr.value = String(e?.message || e) }
      refreshMidiChannels()
    }
  })

  // Unified playback tempo (bpm) shared across sources: synth -> generator bpm,
  // midi -> playback rate, track -> pitch-preserving speed relative to its own bpm.
  const tempo = computed({
    get() {
      if (source.value === 'midi') return midiTempo.value || Math.round(bpm.value)
      if (source.value === 'track' && hasBacking.value) return Math.round(trackBpm.value * speed.value)
      return bpm.value
    },
    set(v) {
      v = Math.max(20, Math.min(300, Math.round(Number(v)) || 0))
      if (!v) return
      if (source.value === 'midi') midiTempo.value = v
      else if (source.value === 'track' && hasBacking.value) setSpeed(v / (trackBpm.value || v))
      else bpm.value = v
    },
  })
  // the source's "original" tempo, for the reset button.
  const tempoBase = computed(() => {
    if (source.value === 'midi') return Math.round(midiBpm.value)
    if (source.value === 'track' && hasBacking.value) return Math.round(trackBpm.value)
    return meta.value.tempo_bpm || 90
  })
  function resetTempo() { tempo.value = tempoBase.value }
  function stepTempo(d) { tempo.value = tempo.value + d }

  // Build the spessasynth player once (fetches the global sf2 + this song's .mid).
  // Guarded by a shared promise so concurrent callers (a background warm + a Play
  // click) await the SAME build instead of racing two AudioContexts.
  let midiBuildPromise = null
  async function ensureMidi() {
    if (midiPlayer) return
    if (midiBuildPromise) return midiBuildPromise
    midiBuildPromise = buildMidiPlayer()
    try { await midiBuildPromise } finally { midiBuildPromise = null }
  }
  async function buildMidiPlayer() {
    midiErr.value = ''
    midiLoading.value = true
    try {
      ensureCtx()
      try { await actx.resume() } catch { /* ignore */ }
      const [sf2Buf, midiBuf] = await Promise.all([
        pubTok ? fetchPublicSoundfont() : fetchSoundfont(),
        fetch(pubTok ? publicMidiUrl(pubTok) : songMidiUrl(props.songId)).then((r) => {
          if (!r.ok) throw new Error('no MIDI for this song')
          return r.arrayBuffer()
        }),
      ])
      // Feed the shared final limiter (not actx.destination) so the MIDI mix sums
      // with the metronome through one brickwall instead of clipping the hardware.
      midiPlayer = await createMidiPlayer(midiBuf, sf2Buf, actx, masterLimiter)
      // restore the per-song saved mixer (master + per-channel), then push master
      // settings to the fresh player.
      applyMidiMixData(props.song && props.song.midi_mix)
      midiPlayer.setMasterGain(midiFx.gain)
      midiPlayer.setMasterReverb(midiFx.reverb)
      midiPlayer.setMasterChorus(midiFx.chorus)
      midiPlayer.setMasterTone(midiFx.tone)
      midiPlayer.setMasterBass(midiFx.bass)
      midiPlayer.setTranspose((props.song && props.song.transpose) || 0) // match the chart
      midiDur.value = midiPlayer.duration
      midiBpm.value = midiPlayer.midiBpm || 120
      // Default the playback tempo to the SONG's tempo (the .mid is generated from
      // the .gp, so they should match); playback rate then maps it onto the file's
      // own embedded tempo. Falls back to the file tempo if the song has none.
      // honour an active tempo snapshot when the player is (re)built
      if (!midiTempo.value) midiTempo.value = Math.round(midiBpm.value * (speed.value || 1))
      buildMidiBarTimes()
      // load any cross-font instruments this song uses (resets the synth), then
      // (re)apply the full mix so nothing is left on the reset defaults.
      await ensureFonts()
      reapplyEverything()
      if (!pubTok) { loadSoundfonts(); loadCatalog(); loadChannelPresets() } // owner-only extras
    } finally {
      midiLoading.value = false
    }
  }

  // Soundfont switcher: lists the server library and switches the global default,
  // rebuilding the current player with the new soundfont (mix preserved).
  async function loadSoundfonts() {
    try {
      const i = await soundfontInfo()
      soundfontList.value = i.files || []
      soundfontSel.value = i.selected || ''
    } catch { /* ignore */ }
  }
  async function switchSoundfont(name) {
    if (!name || name === soundfontSel.value) return
    soundfontBusy.value = true
    try {
      await selectSoundfont(name)
      soundfontSel.value = name
      prefetchSoundfont()
      if (midiPlayer) {
        const snap = midiMixData() // keep the live mix across the rebuild
        try { midiPlayer.destroy() } catch { /* ignore */ }
        midiPlayer = null
        playing.value = false; usingMidi = false; stopMidiClock(); stopClicks()
        await ensureMidi()
        applyMidiMixData(snap)
        if (await ensureFonts()) reapplyEverything()
        else refreshMidiChannels()
      }
    } catch (e) {
      midiErr.value = String(e?.message || e)
    } finally {
      soundfontBusy.value = false
    }
  }

  async function startMidi() {
    if (usingBacking) stopBacking()
    // MIDI is the default playback for a song; generate it on first play if the
    // .mid doesn't exist yet (needs a configured MuseScore). In the public share
    // view the server generates it on demand when fetched, so skip the owner-only
    // generate call and let ensureMidi pull it.
    if (!hasMidi.value && !pubTok) {
      if (midiGenFailed) return // already failed this session — use the panel to retry
      await genMidi({ silent: true })
      if (!hasMidi.value) { midiGenFailed = true; return } // generation failed — midiErr is set
    }
    try {
      await ensureMidi()
      if (pubTok) hasMidi.value = true // the server generated/served it on demand
    } catch (e) {
      midiErr.value = String(e?.message || e)
      return
    }
    playing.value = true // show "playing" during the count-in
    runCountIn(() => { if (playing.value) beginMidiPlayback() })
  }
  function beginMidiPlayback() {
    // patterns loop forever, handled explicitly in midiClock (native loop proved
    // unreliable); keep the sequencer's own loop off here.
    midiPlayer.setLoop(false)
    lastWarpRate = 0 // force the first midiClock frame to push the warped rate
    if (midiTempo.value > 0) midiPlayer.setTempo(midiTempo.value / midiBpm.value)
    midiPlayer.play()
    // seek AFTER play (live seek is robust; seeking while paused then playing can
    // schedule a buffer in the past -> "start time outside valid range").
    const t = midiBarTime(hasLoop.value ? loopStart.value : startBar.value)
    if (t > 0.05) midiPlayer.seq.currentTime = t
    usingMidi = true
    playing.value = true
    startMidiClock()
    resyncClicks()
    startClicks()
    // MP3 channel overrides — anchor them on the seek TARGET, not the sequencer
    // getter (stale right after the seek above)
    startOverrides(t > 0.05 ? t : 0)
    // instrument names resolve once the synth has processed the file's program
    // changes — refresh the mixer rows shortly after playback starts.
    setTimeout(refreshMidiChannels, 300)
  }
  function startOrResumeMidi() {
    if (midiPlayer && usingMidi && !playing.value) {
      midiPlayer.play(); playing.value = true; startMidiClock(); resyncClicks(); startClicks(); startOverrides(); return
    }
    startMidi()
  }
  function pauseMidi() {
    midiPlayer?.pause()
    playing.value = false
    stopMidiClock()
    stopClicks()
    stopOverrides()
    midiLevels.value = {}
  }
  function stopMidi() {
    cancelCountIn()
    midiPlayer?.stop()
    playing.value = false
    usingMidi = false
    stopMidiClock()
    stopClicks()
    stopOverrides()
    currentBar.value = 0
    midiCur.value = 0
    midiLevels.value = {}
  }

  async function onLoadMidi(e) {
    const file = e.target.files && e.target.files[0]
    e.target.value = ''
    if (!file) return
    try {
      await uploadMidi(props.songId, file)
      // drop any built player so the next play fetches the new file
      if (midiPlayer) { midiPlayer.destroy(); midiPlayer = null }
      hasMidi.value = true
      source.value = 'midi'
    } catch (err) { alert(String(err)) }
  }
  async function genMidi(opts = {}) {
    // stop playback before (re)generating: the .mid is being replaced, so the
    // user must press Play again to hear the new render.
    if (usingMidi) stopMidi()
    if (usingBacking) stopBacking()
    midiErr.value = ''
    midiGenFailed = false // an explicit attempt clears the auto-retry guard
    midiLoading.value = true
    try {
      const gen = {}
      if (opts.engine) gen.engine = opts.engine
      if (opts.humanizer) gen.humanizer = opts.humanizer
      await generateMidi(props.songId, gen)
      if (midiPlayer) { midiPlayer.destroy(); midiPlayer = null }
      hasMidi.value = true
      source.value = 'midi'
    } catch (err) {
      midiErr.value = String(err)
      if (!opts.silent) alert(String(err))
    } finally {
      midiLoading.value = false
    }
  }
  async function removeMidi() {
    stopMidi()
    if (midiPlayer) { midiPlayer.destroy(); midiPlayer = null }
    try { await deleteMidi(props.songId) } catch (err) { alert(String(err)) }
    hasMidi.value = false
    if (source.value === 'midi') source.value = hasBacking.value ? 'track' : 'midi'
  }

  function togglePlay() {
    if (playing.value) { pausePlayback(); return }
    if (source.value === 'midi') { startOrResumeMidi(); return }
    // resume if already engaged, else start fresh
    if (usingBacking) {
      playFrom(pausedAt) // resume all stems together from where we paused
    } else if (source.value === 'track' && hasBacking.value) {
      startBacking()
    }
  }
  // Rewind to the very start of the song WITHOUT auto-starting: stop playback and
  // point the start at bar 1, so the next Play begins from the top (with count-in).
  function restart() {
    const first = flatBars.value[0] ? flatBars.value[0].absBar : 0
    if (source.value === 'midi') stopMidi()
    else if (usingBacking) stopBacking()
    startBar.value = first
    currentBar.value = first
  }
  function pausePlayback() {
    cancelCountIn()
    if (source.value === 'midi') { pauseMidi(); return }
    if (usingBacking) {
      pausedAt = currentPos() // capture before clearing playing
      stopSources()
      playing.value = false
      if (raf) cancelAnimationFrame(raf)
      stopClicks()
    } else {
      playing.value = false
    }
  }

  function onBarClick(absBar) {
    startBar.value = absBar
    currentBar.value = absBar
    // move the tab cursor to the clicked bar immediately (incl. when paused).
    currentBarIdx.value = Math.max(0, idxOfBar(absBar))
    playheadFrac.value = 0
    if (source.value === 'midi') {
      // live-seek only while playing; otherwise startBar drives the next play
      if (midiPlayer && playing.value) {
        const mt = midiBarTime(absBar)
        midiPlayer.seq.currentTime = mt
        resyncClicks(); resyncOverrides(mt)
      }
      return
    }
    if (source.value === 'track' && hasBacking.value) {
      // jump to that bar (keeps playing if it was)
      seekTo(Math.max(0, indexToTime(Math.max(0, idxOfBar(absBar)))))
    }
  }

  // keyboard navigation (ignored while typing in a field)
  function curIdx() {
    const b = currentBar.value || startBar.value
    const i = idxOfBar(b)
    return i < 0 ? 0 : i
  }
  function jumpTo(absBar) {
    if (absBar == null) return
    onBarClick(absBar)
    scrollToBar(absBar)
  }
  function navBar(d) {
    const fb = flatBars.value
    if (!fb.length) return
    jumpTo(fb[Math.min(fb.length - 1, Math.max(0, curIdx() + d))].absBar)
  }
  function navSection(d) {
    const starts = (view.value.sections || []).map((s) => s.start_bar)
    if (!starts.length) return
    const cur = currentBar.value || startBar.value
    if (d > 0) jumpTo(starts.find((s) => s > cur) ?? starts[starts.length - 1])
    else { const p = starts.filter((s) => s < cur); jumpTo(p.length ? p[p.length - 1] : starts[0]) }
  }
  function onKey(e) {
    const el = document.activeElement
    if (el && /^(INPUT|TEXTAREA|SELECT|VIDEO)$/.test(el.tagName)) return
    // a video "cinema" overlay owns the keyboard while open (its own play/space)
    if (document.querySelector('.cinema')) return
    switch (e.code) {
      case 'Space': e.preventDefault(); togglePlay(); break
      case 'ArrowRight': e.preventDefault(); navBar(1); break
      case 'ArrowLeft': e.preventDefault(); navBar(-1); break
      case 'ArrowDown': e.preventDefault(); navSection(1); break
      case 'ArrowUp': e.preventDefault(); navSection(-1); break
      case 'Home': e.preventDefault(); jumpTo(flatBars.value[0] && flatBars.value[0].absBar); break
      case 'KeyM': metronome.value = !metronome.value; break
    }
  }
  onMounted(() => {
    if (meta.value.tempo_bpm) {
      bpm.value = meta.value.tempo_bpm
      if (!(props.song.backing_sync && props.song.backing_sync.bpm)) trackBpm.value = meta.value.tempo_bpm
    }
    // Warm playback for a near-instant first Play, in two safe steps:
    //  1) now: prefetch the (large) soundfont BYTES — pure network, no AudioContext
    //     (a context created before a user gesture is suspended, and the worklet's
    //     isReady never resolves while suspended, which would hang the build).
    //  2) on the first user gesture anywhere: build the full player (context can
    //     resume then), so by the time Play is clicked it's ready. One-shot.
    if (pubTok) fetchPublicSoundfont().catch(() => { /* none / not shared */ })
    else prefetchSoundfont()
    const warmEvents = ['pointerdown', 'keydown', 'touchstart']
    const warm = () => {
      warmEvents.forEach((e) => window.removeEventListener(e, warm))
      ensureMidi().catch(() => { /* no midi yet / will generate on play */ })
    }
    warmEvents.forEach((e) => window.addEventListener(e, warm, { passive: true }))
    window.addEventListener('keydown', onKey)
  })
  onUnmounted(() => {
    if (midiPlayer) { try { midiPlayer.destroy() } catch { /* ignore */ } }
    stopMidiClock()
    if (raf) cancelAnimationFrame(raf)
    stopClicks()
    stopSources()
    if (actx) { actx.close().catch(() => {}); actx = null; masterGain = null; masterLimiter = null; safetyClip = null; ovrBus = null; ovrGains.clear() }
    window.removeEventListener('keydown', onKey)
  })

  return {
    // transport state
    playing, source, bpm, trackBpm, metronome, autoscroll, startBar, currentBar,
    countIn, // drum-stick count-in before playback
    tempo, tempoBase, resetTempo, stepTempo, // unified tempo across sources
    // loop region (shared across all sources)
    loopEnabled, loopStart, loopEnd, hasLoop, setLoopRegion, clearLoop, toggleLoop,
    // single config panel toggle
    cfgOpen,
    // unified transport time (file position for MIDI, audio clock for track)
    songCur, songDur,
    // unified master (volume/mute/seek) for the floating-bar second line
    songVol, setSongVol, songMuted, toggleSongMuted, seekSong,
    // metronome
    metroVol, clicks, cycleClick,
    // backing tracks
    hasBacking, tracks, backingStems, overrideCandidates, offset, posText, markers, buffersReady, loading,
    // MP3 channel overrides (bind an existing backing stem to a MIDI mixer row)
    bindOverride, unbindOverride, isOverrideTid,
    trackName, trackVol, trackMuted, setTrackVolume, toggleTrackMuted, renameTrack,
    trackSolo, toggleTrackSolo, trackLevels, colorFor,
    moveTrack, colorFor,
    masterVol, masterMuted, setMasterVolume, toggleMasterMuted,
    masterDur, masterCur, seekMaster,
    // tempo snapshots (pitch-preserving)
    speed, setSpeed, tabs, activeVariant, selectVariant, addVariant, removeVariant,
    detectTempo, onLoadTrack, removeTrack, markSection, clearMarker, setMarker,
    theoTime, fmtTime, stopBacking, resyncClicks,
    // sync editor: audio-timeline position (any source), the grid mapping, and
    // access to the decoded stems for the spectrogram.
    audioPos, indexToTime, timeToIndex, beatsPerBar, seekAudio, seekIndex, seekPeaks,
    // section labels on the transport timeline + loop-as-time-range helpers
    sectionMarks, sectionColors, loopRange, loopFromRange, loopFromBars, jumpTo,
    getBuffer: (tid) => buffers.get(tid) || null,
    ensureBuffers: () => loadBuffers(),
    // MIDI backing
    hasMidi, midiCur, midiDur, midiLoading, midiErr, onLoadMidi, removeMidi, genMidi,
    midiChannels, midiLevels, toggleMidiMute, toggleMidiSolo, midiUnmuteAll,
    setMidiVolume, setMidiReverb, setMidiChorus, setMidiPan, setMidiOctave, setMidiProgram, refreshMidiChannels, moveMidiChannel,
    setMidiBrightness, setMidiDecay, setMidiPedal, resetMidiChannel,
    channelPresets, saveChannelPresetAs, removeChannelPreset, applyChannelPreset,
    soundfontList, soundfontSel, soundfontBusy, loadSoundfonts, switchSoundfont,
    soundfontCatalog, loadCatalog, setChannelInstrument, shortFont,
    playheadFrac, currentBarIdx, flatBars,
    gmInstruments: GM_NAMES,
    midiFx, // master mastering: gain / reverb / chorus
    // transport actions
    togglePlay, restart, onBarClick, navBar, navSection,
  }
}
