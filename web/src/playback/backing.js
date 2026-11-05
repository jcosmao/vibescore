import { computed, reactive, ref, watch } from 'vue'
import { guess } from 'web-audio-beat-detector'
import { PitchShifter } from 'soundtouchjs'
import {
  addBackingTrack, deleteBackingTrack, updateBackingTrack, reorderBackingTracks,
  setBackingSync, backingTrackAudioUrl,
} from '../api.js'
import { uploadMidi, publicBackingAudioUrl } from '../api.js'
import { computeMakeup, fmtTime, sigPulses } from './utils.js'
import { showAlert } from '../dialog.js'

// Backing tracks: one or more real-audio stems synced to the bar grid. Every
// stem of a song shares the same timeline (offset/bpm/markers); they play
// together. The first stem is the "master" that drives the bar grid + metronome;
// the others are kept in lock-step and drift-corrected each frame. Also owns the
// pitch-preserving speed control and its tempo snapshots ("tabs").
export function createBacking(pb) {
  // local display order (tids) so drag-reordering reflects instantly; persisted.
  const trackOrder = ref([])
  const trackById = computed(() => {
    const m = {}
    for (const t of (pb.props.song?.backing_tracks || [])) m[t.id] = t
    return m
  })
  const tracks = computed(() => trackOrder.value.map((id) => trackById.value[id]).filter(Boolean))
  // A bound track stays a FIRST-CLASS backing stem; binding only ADDS a
  // MIDI-channel role (see overrides). So backing stems = all tracks.
  const backingStems = tracks
  const hasBacking = computed(() => tracks.value.length > 0)

  // Every stem is decoded into an AudioBuffer and played through its own
  // GainNode from a SINGLE AudioContext clock, so all stems are sample-accurate
  // in sync (separate <audio> elements inevitably drift).
  const buffers = new Map()    // tid -> AudioBuffer
  const trackGains = new Map() // tid -> GainNode
  const sources = new Map()    // tid -> AudioBufferSourceNode (only while playing, speed === 1)
  const shifters = new Map()   // tid -> PitchShifter (only while playing, speed !== 1)
  const buffersReady = ref(false)
  const loading = ref(false) // true only while loadBuffers is actually fetching/decoding
  let startCtxTime = 0         // actx time when the running sources were started
  let startOffset = 0          // playback position (s) at that moment

  // Playback tempo factor (1 = original). Pitch-preserving: the audio is stretched
  // by SoundTouch, NOT resampled, so pitch stays put. `trackBpm`/offset/markers all
  // describe the ORIGINAL audio timeline and are unaffected by `speed`.
  const speed = ref(1)
  // Tempo snapshots ("tabs"): the original is implicit; user variants store a name
  // + speed only. Persisted inside backing_sync (no schema change).
  const variants = ref([])      // [{ id, name, speed }]
  const activeVariant = ref('original')

  function gainFor(tid) {
    let g = trackGains.get(tid)
    if (!g) {
      g = pb.ensureCtx().createGain(); g.connect(pb.masterGain); trackGains.set(tid, g)
      // tap the stem with an analyser for its VU meter (metering-only sink).
      const an = pb.actx.createAnalyser(); an.fftSize = 256; an.smoothingTimeConstant = 0.2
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
  // fetch + decode one stem into `buffers`, computing its loudness makeup and
  // wiring its gain node. No-op if already decoded. Callers ensureCtx() first.
  async function decodeStem(tid) {
    if (buffers.has(tid)) return
    const res = await fetch(pb.pubTok ? publicBackingAudioUrl(pb.pubTok, tid) : backingTrackAudioUrl(pb.props.songId, tid))
    const buf = await pb.actx.decodeAudioData(await res.arrayBuffer())
    buffers.set(tid, buf)
    pb.ovrMakeup.set(tid, computeMakeup(buf))
    gainFor(tid)
    applyTrackAudio(tid)
  }
  async function loadBuffers() {
    if (!tracks.value.length) return
    pb.ensureCtx()
    loading.value = true
    try {
      await Promise.all(tracks.value.map((t) => decodeStem(t.id)))
      applyMaster()
      recomputeDur()
      buffersReady.value = true
      // a freshly decoded override buffer can now play; line it up if MIDI is live.
      pb.resyncOverrides()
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
    pb.ensureCtx()
    try {
      await decodeStem(tid)
      pb.resyncOverrides()
    } catch { /* leave it silent rather than break playback */ }
  }
  function pruneBuffers() {
    const live = new Set(tracks.value.map((t) => t.id))
    for (const tid of [...buffers.keys()]) if (!live.has(tid)) { buffers.delete(tid); pb.ovrMakeup.delete(tid) }
    for (const tid of [...trackGains.keys()]) if (!live.has(tid)) { trackGains.get(tid).disconnect(); trackGains.delete(tid) }
    for (const tid of [...pb.ovrGains.keys()]) if (!live.has(tid)) { pb.ovrGains.get(tid).disconnect(); pb.ovrGains.delete(tid) }
    recomputeDur()
  }
  // current playback position in seconds
  function currentPos() {
    // source-time advances at `curSpeed` per wall-clock second (SoundTouch eats the
    // buffer at `tempo`); at speed 1 this is plain elapsed time as before.
    if (pb.playing.value && pb.usingBacking && pb.actx) return startOffset + (pb.actx.currentTime - startCtxTime) * pb.curSpeed
    return pb.pausedAt
  }
  function startSources(offset, startAt) {
    stopSources()
    pb.ensureCtx()
    pb.curSpeed = speed.value
    const semis = pb.transposeSemis()
    const stretch = pb.curSpeed !== 1 || semis !== 0
    // Start all stems together: after a count-in, `startAt` is the exact downbeat
    // ctx time so the buffer lands on the beat; otherwise a tiny shared lead.
    const when = (startAt && startAt > pb.actx.currentTime) ? startAt : pb.actx.currentTime + 0.04
    for (const t of backingStems.value) {
      const buf = buffers.get(t.id)
      if (!buf || offset >= buf.duration) continue
      if (stretch) {
        // pitch-preserving time-stretch and/or pitch-shift (transpose). The
        // ScriptProcessor adds a little latency, so this path only runs when a
        // non-1 tempo or a transposition is actually active. soundtouchjs's
        // PitchShifter has no sample-accurate start(when) equivalent -- it
        // starts producing audio as soon as it's connected -- so the best we
        // can do is delay the connect with a timer keyed to `when`, trading
        // sample accuracy for "close, via the event loop" instead of
        // "whatever the JS engine was doing when this ran".
        const startShifter = () => {
          const sh = new PitchShifter(pb.actx, buf, 4096)
          sh.tempo = pb.curSpeed
          sh.pitch = 1
          if (semis) sh.pitchSemitones = semis
          sh.percentagePlayed = Math.max(0, Math.min(0.999999, offset / buf.duration))
          sh.connect(gainFor(t.id))
          shifters.set(t.id, sh)
        }
        const leadMs = (when - pb.actx.currentTime) * 1000
        if (leadMs > 4) setTimeout(startShifter, leadMs)
        else startShifter()
      } else {
        const src = pb.actx.createBufferSource()
        src.buffer = buf
        src.connect(gainFor(t.id))
        src.start(when, Math.max(0, offset))
        sources.set(t.id, src)
      }
    }
    startCtxTime = when
    startOffset = offset
  }
  function stopSources() {
    for (const s of sources.values()) { try { s.stop() } catch (e) { /* already stopped */ } s.disconnect() }
    sources.clear()
    for (const sh of shifters.values()) { try { sh.disconnect() } catch (e) { /* already gone */ } }
    shifters.clear()
  }

  // live-editable per-track mix (seeded from the server, persisted on change)
  const trackName = reactive({})
  const trackVol = reactive({})   // linear gain 0..1
  const trackMuted = reactive({})
  const trackSolo = reactive({})  // per-stem solo (personal, persisted in the user's overlay)
  const trackLevels = ref({})     // tid -> output level 0..1, for the VU meters
  const trackAnalysers = new Map() // tid -> AnalyserNode
  const trackLevelBufs = new Map() // tid -> Float32Array
  function anyTrackSolo() { return Object.values(trackSolo).some(Boolean) }
  // move a stem from one position to another; first stem becomes the master
  function moveTrack(fromIdx, toIdx) {
    const o = trackOrder.value.slice()
    if (fromIdx < 0 || fromIdx >= o.length || toIdx < 0 || toIdx >= o.length || fromIdx === toIdx) return
    const [x] = o.splice(fromIdx, 1)
    o.splice(toIdx, 0, x)
    trackOrder.value = o
    if (pb.props.songId != null) reorderBackingTracks(pb.props.songId, o).catch(() => {})
  }
  function applyTrackAudio(tid) {
    // the override-role node follows the volume slider live too (its mute is
    // the MIDI row's mute, not the backing stem's)
    const og = pb.ovrGains.get(tid)
    if (og) og.gain.value = pb.ovrGainValue(tid)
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
    if (pb.masterGain) pb.masterGain.gain.value = masterMuted.value ? 0 : Math.max(0, masterVol.value)
  }
  const persistTimers = {}
  // withName is only set by a rename: the name is library structure (writer +
  // owner gated), the levels are personal, so a reader tweaking their own mix
  // must not send a name and get a 403 for the whole patch.
  function persistTrack(tid, withName) {
    if (pb.pubTok) return // shared read-only view: live tweaks, never persisted
    clearTimeout(persistTimers[tid])
    persistTimers[tid] = setTimeout(() => {
      const patch = { volume: trackVol[tid], muted: trackMuted[tid], solo: !!trackSolo[tid] }
      if (withName) patch.name = trackName[tid]
      updateBackingTrack(pb.props.songId, tid, patch).catch(() => {})
    }, 400)
  }
  function setTrackVolume(tid, v) { trackVol[tid] = v; applyTrackAudio(tid); persistTrack(tid) }
  function toggleTrackMuted(tid) { trackMuted[tid] = !trackMuted[tid]; applyTrackAudio(tid); persistTrack(tid) }
  // solo is personal state like volume/mute; toggling re-applies every stem
  // since solo on one channel silences the others.
  function toggleTrackSolo(tid) { trackSolo[tid] = !trackSolo[tid]; applyAllTrackAudio(); persistTrack(tid) }
  function renameTrack(tid, name) { trackName[tid] = name; persistTrack(tid, true) }

  const posIdxF = ref(0) // live fractional bar index (for the position readout)
  const posAudio = ref(0) // live audio time
  const posText = computed(() => {
    const i = Math.max(0, posIdxF.value)
    const bar = Math.floor(i) + 1
    const fb = pb.flatBars.value[Math.floor(i)]
    const beat = Math.floor((i - Math.floor(i)) * sigPulses(fb && fb.sig)) + 1
    return `bar ${bar} · beat ${beat} · ${fmtTime(posAudio.value)}`
  })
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

  // --- seek-bar waveform (SoundCloud-style vertical bars) --------------------
  // Peak buckets over the SONG timeline for the transport's seek bar, built from
  // the decoded backing stems. In MIDI mode each bucket's window is mapped
  // through the tempo map, so the waveform is drawn in sequencer time and lines
  // up with the seek position. null when no audio is decoded (plain slider).
  const seekPeaks = ref(null)
  let seekPeaksTimer = null
  function rebuildSeekPeaks() {
    const stems = backingStems.value.map((t) => buffers.get(t.id)).filter(Boolean)
    const dur = pb.source.value === 'midi' ? pb.midiDur.value : masterDur.value
    if (!stems.length || !(dur > 0)) { seekPeaks.value = null; return }
    const N = 500
    const midi = pb.source.value === 'midi'
    // bucket edges on the audio timeline (identity for the track source)
    const edges = new Array(N + 1)
    for (let k = 0; k <= N; k++) {
      const t = (k / N) * dur
      edges[k] = midi ? pb.indexToTime(pb.midiFracIndex(t)) : t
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
  watch([buffersReady, pb.source, pb.midiDur, masterDur, pb.offset, pb.trackBpm, () => ({ ...pb.markers })], () => {
    clearTimeout(seekPeaksTimer)
    seekPeaksTimer = setTimeout(rebuildSeekPeaks, 200)
  })

  function seekTo(t) {
    const v = Math.max(0, Math.min(masterDur.value || t, t))
    pb.pausedAt = v
    masterCur.value = v
    posAudio.value = v
    posIdxF.value = pb.timeToIndex(v)
    // keep the bar cursor + next-play start in step with the seek, so a seek
    // while STOPPED sticks (startBacking resumes from pausedAt / startBar).
    const idx = Math.max(0, Math.floor(posIdxF.value + 1e-3))
    const fb = pb.flatBars.value
    if (idx < fb.length) {
      pb.startBar.value = fb[idx].absBar
      if (!pb.playing.value) {
        pb.currentBar.value = fb[idx].absBar
        pb.currentBarIdx.value = idx
        pb.playheadFrac.value = Math.min(1, Math.max(0, posIdxF.value - idx))
      }
    }
    if (pb.playing.value && pb.usingBacking) { startSources(v); pb.resyncClicks() }
  }
  function seekMaster(v) { seekTo(v) }

  // Seed the per-track mix state from the song prop, and (re)load audio buffers
  // whenever the set of tracks changes. Registered AFTER every declaration these
  // immediate callbacks touch: the pre-split code had them earlier in the closure
  // and the very first (immediate) run died on a masterDur TDZ — silently
  // swallowed by Vue in production, so the initial buffer load never actually
  // ran until the track list changed again.
  watch(() => pb.props.song?.backing_tracks, (ts) => {
    const list = (ts || []).slice().sort((a, b) => a.sort - b.sort)
    trackOrder.value = list.map((t) => t.id)
    for (const t of list) {
      if (trackName[t.id] == null) trackName[t.id] = t.name
      if (trackVol[t.id] == null) trackVol[t.id] = t.volume
      if (trackMuted[t.id] == null) trackMuted[t.id] = t.muted
      if (trackSolo[t.id] == null) trackSolo[t.id] = !!t.solo
      // seed the override binding ONCE from server data; local state owns it after
      // (so an unbind isn't re-seeded from a stale prop before the next full reload).
      if (!pb.seededOverride.has(t.id)) {
        pb.seededOverride.add(t.id)
        if (t.midi_channel != null) pb.overrideCh[t.id] = t.midi_channel
      }
    }
  }, { immediate: true, deep: true })
  watch(() => tracks.value.map((t) => t.id).join(','), () => {
    buffersReady.value = false
    pruneBuffers()
    loadBuffers().catch(() => {})
  }, { immediate: true })

  // Reset + seed all per-song backing state (offset/bpm/markers/mix/variants/speed)
  // from the current song's saved sync. Called by the global player on every song
  // swap (the engine is a singleton now, so this can't be a one-time construction
  // IIFE any more). pb.markers is already cleared by usePlayback.resetSongState.
  function resetBackingSong() {
    for (const k in trackName) delete trackName[k]
    for (const k in trackVol) delete trackVol[k]
    for (const k in trackMuted) delete trackMuted[k]
    for (const k in trackSolo) delete trackSolo[k]
    // Seed the track list from the NEW song synchronously (the seeding watch only
    // flushes later): loadSong picks the source right after this reset, and an
    // empty trackOrder here made hasBacking read false — so a queued/play-now song
    // with a backing track started MIDI while the bar showed Track.
    const list = (pb.props.song?.backing_tracks || []).slice().sort((a, b) => a.sort - b.sort)
    trackOrder.value = list.map((t) => t.id)
    for (const t of list) {
      trackName[t.id] = t.name
      trackVol[t.id] = t.volume
      trackMuted[t.id] = t.muted
      trackSolo[t.id] = !!t.solo
    }
    pb.offset.value = 0
    pb.trackBpm.value = 120
    masterVol.value = 1
    masterMuted.value = false
    variants.value = []
    activeVariant.value = 'original'
    pb.start.value = null
    const s = pb.props.song?.backing_sync
    if (s) {
      const syncData = typeof s === 'string' ? JSON.parse(s) : s
      if (typeof syncData.offset === 'number') pb.offset.value = syncData.offset
      if (typeof syncData.bpm === 'number') pb.trackBpm.value = syncData.bpm
      if (typeof syncData.master_vol === 'number') masterVol.value = syncData.master_vol
      if (typeof syncData.master_muted === 'boolean') masterMuted.value = syncData.master_muted
      if (Array.isArray(syncData.variants)) variants.value = syncData.variants
      if (typeof syncData.activeVariant === 'string') activeVariant.value = syncData.activeVariant
      for (const m of syncData.markers || []) pb.markers[m.bar] = m.time
      if (typeof syncData.start === 'number') pb.start.value = syncData.start
    }
    // seed the playback speed from the active tab (no playback running yet)
    speed.value = (variantById(activeVariant.value) || { speed: 1 }).speed
    seededSync = JSON.stringify(syncPayload())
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
    if (pb.playing.value && pb.usingBacking) {
      const pos = currentPos()
      speed.value = nv
      startSources(pos)
      pb.resyncClicks()
    } else {
      speed.value = nv
    }
  }
  function selectVariant(id) {
    const v = variantById(id)
    if (!v) return
    activeVariant.value = id
    setSpeed(v.speed)               // backing stems (pitch-preserving)
    pb.applyMidiSpeedFactor(v.speed) // MIDI tempo (also re-anchors overrides via its watch)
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

  // start (or restart) all stems playing from a position, sample-accurately synced
  async function playFrom(offset, startAt) {
    pb.ensureCtx()
    try { await pb.actx.resume() } catch (e) { /* ignore */ }
    if (!buffersReady.value) await loadBuffers()
    startSources(offset, startAt)
    pb.playing.value = true
    pb.usingBacking = true
    pb.resyncClicks()
    pb.startClicks()
    loopBacking()
  }
  async function startBacking() {
    const epoch = ++pb.playEpoch // invalidate any other in-flight start
    const bar = pb.hasLoop.value ? pb.loopStart.value : pb.startBar.value
    // "From the top" now means the explicit start marker when one is pinned,
    // else the grid's own bar 1 (unchanged default). `first` catches both the
    // "nothing selected" (bar falsy) and the "restart()/click landed on bar 1"
    // cases — both mean the same thing here, so both honor the start marker.
    const first = pb.flatBars.value[0] ? pb.flatBars.value[0].absBar : 0
    const topT = pb.start.value != null ? Math.max(0, pb.start.value) : Math.max(0, pb.indexToTime(0))
    let t0 = (bar && bar !== first) ? Math.max(0, pb.indexToTime(Math.max(0, pb.idxOfBar(bar)))) : topT
    // an explicit seek while stopped (ruler / transport click) wins over the
    // bar-quantized start — resume exactly where the user pointed.
    if (!pb.hasLoop.value && pb.pausedAt > 0) t0 = pb.pausedAt
    pb.playing.value = true // show "playing" while loading + during the count-in
    // Decode the mp3 BEFORE the count-in so playback starts the instant the
    // count-in ends — otherwise the buffer load lands between the count-in and
    // bar 1, leaving an audible dead gap.
    pb.ensureCtx()
    try { await pb.actx.resume() } catch (e) { /* ignore */ }
    if (!buffersReady.value) await loadBuffers()
    if (!pb.playing.value) return // user hit stop while loading
    // abandoned while decoding (stop / source switch / another start)
    if (epoch !== pb.playEpoch || pb.source.value !== 'track') return
    // count-in only from the very top — a mid-song start (or paused resume)
    // begins straight away. Measured against the grid's own start, so a song
    // whose bar 1 sits at 5s still gets its count-in.
    pb.runCountIn((downbeat) => { if (epoch === pb.playEpoch && pb.playing.value) playFrom(t0, downbeat) },
      Math.abs(t0 - topT) <= 0.05)
  }
  function loopBacking() {
    if (!pb.playing.value) return
    const pos = currentPos()
    // loop region: jump back to the region start once we pass its end (start of
    // the bar after loopEnd). seekTo restarts the stems from there.
    if (pb.hasLoop.value) {
      const endT = pb.indexToTime(pb.idxOfBar(pb.loopEnd.value) + 1)
      if (pos >= endT - 0.01) {
        seekTo(pb.indexToTime(pb.idxOfBar(pb.loopStart.value)))
        raf = requestAnimationFrame(loopBacking)
        return
      }
    }
    // End of the song: the sync map's END line when it has one (the audio can
    // carry a tail the grid does not cover), else the file's own duration.
    const endT = pb.endMarkerTime()
    const stopAt = endT != null && masterDur.value ? Math.min(endT, masterDur.value)
      : endT != null ? endT : masterDur.value
    if (stopAt && pos >= stopAt) {
      if (pb.isPattern.value) { seekTo(0); raf = requestAnimationFrame(loopBacking); return } // patterns never stop
      stopBacking(); return // reached the end
    }
    // Clamp to the last bar: past the end of the grid timeToIndex keeps
    // extrapolating, which swept the playhead through the final bar again and
    // again (it read as the grid looping on it).
    const fbLen = pb.flatBars.value.length
    const idxF = fbLen ? Math.min(pb.timeToIndex(pos), fbLen - 1e-4) : pb.timeToIndex(pos)
    posIdxF.value = idxF
    posAudio.value = pos
    masterCur.value = pos
    // floor (not round) so a bar lights up exactly on its downbeat — in sync with
    // the metronome's accented click — and stays lit until the next bar starts.
    const idx = Math.floor(idxF + 1e-3)
    pb.playheadFrac.value = Math.min(1, Math.max(0, idxF - idx))
    pb.currentBarIdx.value = idx
    const fb = pb.flatBars.value
    if (idx >= 0 && idx < fb.length) {
      const ab = fb[idx].absBar
      if (ab !== pb.currentBar.value) {
        pb.currentBar.value = ab
        if (pb.autoscroll.value) pb.scrollToBar(ab)
      }
    }
    // sample per-stem VU levels only while the mixer panel is open (keeps the
    // tab cursor smooth when it's closed).
    if (pb.cfgOpen.value) {
      const lv = {}
      for (const tid of trackGains.keys()) lv[tid] = trackLevel(tid)
      trackLevels.value = lv
    }
    raf = requestAnimationFrame(loopBacking)
  }
  function stopBacking() {
    pb.cancelCountIn()
    stopSources()
    pb.pausedAt = 0
    pb.playing.value = false
    pb.usingBacking = false
    if (raf) cancelAnimationFrame(raf)
    pb.stopClicks()
    trackLevels.value = {}
    pb.currentBar.value = 0
    masterCur.value = 0
    posAudio.value = 0
  }
  // pause the backing stems in place (position kept in pausedAt for the resume)
  function pauseBacking() {
    pb.pausedAt = currentPos() // capture before clearing playing
    stopSources()
    pb.playing.value = false
    if (raf) cancelAnimationFrame(raf)
    pb.stopClicks()
  }
  // teardown on unmount: stop the rAF clock and the running sources
  function destroyBacking() {
    if (raf) cancelAnimationFrame(raf)
    stopSources()
  }

  // persist sync (debounced). Seeding a song fires the watcher too: without the
  // seededSync check every load wrote the shared default back as the user's
  // personal overlay (freezing it), and an admin ?as= preview into the admin's.
  let seededSync = ''
  function syncPayload() {
    return {
      offset: pb.offset.value,
      bpm: pb.trackBpm.value,
      master_vol: masterVol.value,
      master_muted: masterMuted.value,
      variants: variants.value,
      activeVariant: activeVariant.value,
      markers: Object.keys(pb.markers).map((b) => ({ bar: Number(b), time: pb.markers[b] })),
      start: pb.start.value,
    }
  }
  let syncTimer = null
  let gridResyncTimer = null
  watch([pb.offset, pb.trackBpm, masterVol, masterMuted, variants, activeVariant, () => ({ ...pb.markers }), pb.start], () => {
    // a grid change (offset/tempo/markers) moves the audio↔bar mapping: re-anchor
    // any live MP3 overrides. Debounced: dragging a grid line in the sync editor
    // fires this per mousemove, and restarting the sources that often crackles.
    clearTimeout(gridResyncTimer)
    gridResyncTimer = setTimeout(pb.resyncOverrides, 150)
    if (!hasBacking.value || pb.props.songId == null) return
    clearTimeout(syncTimer)
    syncTimer = setTimeout(() => {
      const data = syncPayload()
      const js = JSON.stringify(data)
      if (js === seededSync) return
      seededSync = js
      setBackingSync(pb.props.songId, data).catch(() => {})
    }, 600)
  })

  // Upload in progress (one batch at a time): drives the status chip and
  // disables the file inputs. phase 'upload' = sending (pct), 'process' = the
  // server is storing / splitting the file.
  const upload = reactive({ active: false, idx: 0, count: 0, name: '', pct: 0, phase: '' })
  async function onLoadTrack(e) {
    const files = e.target.files ? Array.from(e.target.files) : []
    e.target.value = '' // allow re-picking the same file
    if (!files.length || upload.active) return
    // one loader for both kinds: a .mid becomes the song's MIDI backing, audio
    // files become backing-track stems.
    const isMidi = (f) => /\.midi?$/i.test(f.name) || f.type === 'audio/midi' || f.type === 'audio/x-midi'
    const mids = files.filter(isMidi)
    const audio = files.filter((f) => !isMidi(f))
    Object.assign(upload, { active: true, idx: 0, count: files.length })
    const step = (file) => Object.assign(upload, { idx: upload.idx + 1, name: file.name, pct: 0, phase: 'upload' })
    try {
      for (const file of audio) {
        step(file)
        await addBackingTrack(pb.props.songId, file, file.name.replace(/\.[^.]+$/, ''), (f) => {
          upload.pct = Math.round(f * 100)
          if (f >= 1) upload.phase = 'process'
        })
      }
      for (const file of mids) { // one MIDI per song — the last wins
        step(file)
        upload.phase = 'process'
        await uploadMidi(pb.props.songId, file)
        pb.dropMidiPlayer()
        pb.hasMidi.value = true
      }
      if (mids.length && !audio.length) pb.source.value = 'midi'
      pb.emit('changed') // reload to pick up the new track(s)
    } catch (err) {
      showAlert(String(err))
    } finally {
      upload.active = false
    }
  }
  async function removeTrack(tid) {
    if (pb.usingBacking) stopBacking()
    try { await deleteBackingTrack(pb.props.songId, tid); pb.emit('changed') } catch (err) { showAlert(String(err)) }
  }
  async function detectTempo() {
    const t0 = backingStems.value[0]
    if (!t0) return
    try {
      if (!buffersReady.value) await loadBuffers()
      const buf = buffers.get(t0.id)
      if (!buf) return
      const res = await guess(buf)
      if (res && res.bpm) pb.trackBpm.value = Math.round(res.bpm)
    } catch (err) { showAlert('Tempo detection failed: ' + err) }
  }

  return {
    trackById, tracks, backingStems, hasBacking, buffers, buffersReady, loading, upload,
    speed, setSpeed, variants, activeVariant, tabs, selectVariant, addVariant, removeVariant,
    currentPos, startSources, seekTo, seekMaster,
    masterVol, masterMuted, setMasterVolume, toggleMasterMuted, masterDur, masterCur,
    posAudio, posText, seekPeaks,
    trackName, trackVol, trackMuted, trackSolo, trackLevels,
    setTrackVolume, toggleTrackMuted, toggleTrackSolo, renameTrack, moveTrack,
    playFrom, startBacking, stopBacking, pauseBacking, destroyBacking,
    ensureBuffer, loadBuffers,
    getBuffer: (tid) => buffers.get(tid) || null,
    onLoadTrack, removeTrack, detectTempo,
    resetBackingSong,
  }
}
