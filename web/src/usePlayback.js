import { computed, ref, watch, onMounted, onUnmounted } from 'vue'
import { prefetchSoundfont, fetchPublicSoundfont } from './api.js'
import { GM_NAMES } from './midiPlayer.js'
import { fmtTime, colorFor, shortFont, parseSig } from './playback/utils.js'
import { createEngine } from './playback/engine.js'
import { createTimeline } from './playback/timeline.js'
import { createMetronome } from './playback/metronome.js'
import { createCues } from './playback/cues.js'
import { createOverrides } from './playback/overrides.js'
import { createMidi } from './playback/midi.js'
import { createBacking } from './playback/backing.js'

// usePlayback owns the whole playback subsystem of the song sheet: the synth
// engine, the real backing-track player, the metronome, transport state and
// keyboard navigation. It is intentionally split out of SongSheet.vue so the
// component itself only orchestrates rendering.
//
// `view` is the (transposed) song computed, `meta` its metadata computed. The
// returned refs/functions are destructured in SongSheet's <script setup> so the
// template binds them exactly as before.
//
// The subsystems live in ./playback/* as factories sharing one mutable context
// object `pb`: each factory reads what it needs from pb (late-bound at call
// time for anything a later module provides) and its exports are assigned back
// onto pb. Creation order matters only for state touched during setup:
// engine -> timeline -> metronome -> overrides -> midi -> backing.
export function usePlayback({ props, view, meta, emit }) {
  const pb = {
    props, view, meta, emit,
    // Public read-only share: when set, all data is fetched via /api/public/<token>
    // and every write (mix persist, midi generate, soundfont switch) is disabled.
    pubTok: props.publicToken || '',
    // Two playback sources: a real backing track (audio, uses `trackBpm` for the
    // mapping/metronome) or a per-song MIDI file (spessasynth). The metronome is
    // independent and can play over either. (The old generated-drone "synth" source
    // was removed — imported songs use MIDI/track.)
    playing: ref(false),
    source: ref('midi'),    // 'track' | 'midi'
    bpm: ref(90),           // generic tempo fallback (no dedicated source)
    metronome: ref(false),
    autoscroll: ref(true),
    startBar: ref(0),
    currentBar: ref(0),
    // Fraction [0,1) of the way through currentBar, for the tab cursor (smooth glide
    // between bars). Updated by whichever playback loop is active.
    playheadFrac: ref(0),
    // Play-order bar index (0-based, matches the GP master-bar / tab beat index),
    // distinct from currentBar which is the displayed absBar. Drives the tab cursor.
    currentBarIdx: ref(0),
    // single config panel: metronome settings, or the backing mixer when
    // source==='track', or the MIDI mixer when source==='midi'.
    cfgOpen: ref(false),
    // true while a channel's FX pedalboard is expanded. The pedalboard holds
    // native <select> popups (mod/reverb type, presets). Autoscroll's per-bar
    // scrollIntoView (smooth) dismisses an open native popup, so playback pauses
    // autoscroll while a pedalboard is open (see midi.js) — that's what actually
    // stops the dropdown flicker.
    fxEditing: ref(false),
    // engine-owned Web Audio nodes (see playback/engine.js)
    actx: null, masterGain: null, masterIn: null, masterLimiter: null, safetyClip: null,
    // cross-module playback state
    usingBacking: false,   // backing stems engaged (playing or paused mid-song)
    usingMidi: false,      // MIDI sequencer engaged
    // Play generation. startMidi/startBacking have LONG awaits (synth boot can
    // take 10-30s on a phone); every stop/pause/source-switch/new start bumps
    // this, and an in-flight start that sees a different epoch after an await
    // ABANDONS instead of firing playback over whatever the user started since
    // (the bug: MIDI booting in the background began playing while the bar
    // showed Track — and Stop, routed by the visible source, couldn't kill it).
    playEpoch: 0,
    pausedAt: 0,           // backing position (s) while paused / before first play
    midiSeekAt: null,      // MIDI seek made while paused/stopped, applied on the next play
    curSpeed: 1,           // speed captured when the running stems were started
    midiPlayer: null,      // the spessasynth player (built lazily)
    midiBarTimes: [],      // start time (s) of each play-order bar, from MIDI ticks
    midiBeatTimes: [],     // start time (s) of each metronome pulse, from MIDI ticks
    // Global tempo-map warp: when the song has backing audio, its sync map
    // (offset/trackBpm/markers) is the master timeline and the MIDI sequencer is
    // rate-warped bar by bar to follow it (see midiWarpRate). These track the live
    // warp state so the metronome and the MP3 overrides can stay locked to it.
    lastWarpRate: 0,   // last playbackRate pushed to the sequencer (0 = none yet)
    lastDriftFix: 0,   // actx time of the last override drift correction
    ovAnchor: null,    // { ctxT, audioAt, rate } — where the overrides were anchored
    ovrBus: null,      // the overrides' own gain bus (rides the MIDI master volume)
  }
  // Patterns (bass/drum exercises) always loop and never stop on their own.
  pb.isPattern = computed(() => props.song && props.song.category === 'pattern')
  // the chart's transposition (semitones): the audio follows it via SoundTouch
  // pitch-shifting so the stems stay in the displayed key.
  pb.transposeSemis = () => (props.song && props.song.transpose) || 0

  Object.assign(pb, createEngine(pb))
  Object.assign(pb, createTimeline(pb))
  Object.assign(pb, createMetronome(pb))
  Object.assign(pb, createCues(pb))
  Object.assign(pb, createOverrides(pb))
  Object.assign(pb, createMidi(pb))
  Object.assign(pb, createBacking(pb))

  // keep MIDI playback pitch in step with the (semitone) chart transposition;
  // the backing audio follows too (SoundTouch pitch-shift), so restart live
  // stems / re-anchor overrides for the new key.
  watch(() => props.song && props.song.transpose, (n) => {
    if (pb.midiPlayer) pb.midiPlayer.setTranspose(n || 0)
    if (pb.playing.value && pb.usingBacking) { pb.startSources(pb.currentPos()); pb.resyncClicks() }
    pb.resyncOverrides()
  })
  // opening the config panel over a backing track disables auto-scroll (user is
  // editing the mix, not following along), re-enables it on close
  watch(pb.cfgOpen, (open) => { if (pb.source.value === 'track') pb.autoscroll.value = !open })

  // unified transport readout: audio clock for the backing track, file position
  // for MIDI.
  const songCur = computed(() => (
    pb.source.value === 'midi' ? pb.midiCur.value
      : pb.source.value === 'track' && pb.hasBacking.value ? pb.masterCur.value
        : 0))
  const songDur = computed(() => (
    pb.source.value === 'midi' ? pb.midiDur.value
      : pb.source.value === 'track' && pb.hasBacking.value ? pb.masterDur.value
        : 0))
  pb.songCur = songCur
  pb.songDur = songDur // the timeline's sectionMarks/loopRange read this

  // Position on the AUDIO timeline whatever the source: the sync editor draws its
  // playhead over the spectrogram with this. For MIDI, map the sequencer position
  // through the tempo map (same path the overrides use).
  const audioPos = computed(() => {
    if (pb.source.value === 'midi') {
      const t = pb.indexToTime(pb.midiFracIndex(pb.midiCur.value))
      return isFinite(t) ? Math.max(0, t) : 0
    }
    return pb.posAudio.value
  })

  // Live fractional play-order bar index from the ACTIVE source's SMOOTHED clock,
  // read imperatively (no reactive refs). The tab cursor drives its own rAF from
  // this so it glides frame-perfect off the audio clock, instead of stepping on
  // Vue's flush cadence when it reads the per-frame playheadFrac ref through a
  // prop (the reactive round-trip is what made the cursor stutter). Returns
  // idx+frac; callers take Math.floor for the bar and the remainder for the
  // fraction through it.
  function livePosIndex() {
    if (pb.source.value === 'midi') {
      if (pb.midiPlayer && pb.midiBarTimes.length) return pb.midiFracIndex(pb.midiPlayer.visualTime)
      return (pb.currentBarIdx.value || 0) + (pb.playheadFrac.value || 0)
    }
    const fi = pb.timeToIndex(pb.posAudio.value || 0)
    return isFinite(fi) ? Math.max(0, fi) : 0
  }

  // --- unified master (volume + mute + seek) for the floating transport bar -----
  // Both sources have a master output; expose one control that dispatches to the
  // MIDI master gain or the backing master bus depending on the active source.
  let midiPrevGain = 0.8
  const songVol = computed(() => (pb.source.value === 'midi' ? pb.midiFx.gain : pb.masterVol.value))
  function setSongVol(v) {
    const vv = Math.max(0, v)
    if (pb.source.value === 'midi') pb.midiFx.gain = vv
    else pb.setMasterVolume(vv)
  }
  const songMuted = computed(() => (pb.source.value === 'midi' ? pb.midiFx.gain === 0 : pb.masterMuted.value))
  function toggleSongMuted() {
    if (pb.source.value === 'midi') {
      if (pb.midiFx.gain > 0) { midiPrevGain = pb.midiFx.gain; pb.midiFx.gain = 0 }
      else pb.midiFx.gain = midiPrevGain || 0.8
    } else pb.toggleMasterMuted()
  }
  // seek the active source to song-time t (seconds). Live while playing; when the
  // MIDI is paused/unbuilt, it moves the start bar so the next play begins there.
  function seekSong(t) {
    if (pb.source.value === 'midi') {
      const tt = Math.max(0, Math.min(pb.midiDur.value || t, t))
      if (pb.midiPlayer && pb.playing.value) {
        pb.midiLiveSeek(tt)
      } else {
        const ab = pb.midiBarFromTime(tt)
        pb.startBar.value = ab; pb.currentBar.value = ab
        const f = pb.midiFracIndex(tt)
        pb.currentBarIdx.value = Math.max(0, Math.floor(f + 1e-3))
        pb.playheadFrac.value = Math.min(1, Math.max(0, f - Math.floor(f + 1e-3)))
        pb.midiCur.value = tt
        pb.midiSeekAt = tt
      }
    } else if (pb.source.value === 'track' && pb.hasBacking.value) {
      pb.seekTo(t)
    }
  }
  // Seek from a position on the AUDIO timeline (the sync editor's clock),
  // whatever the active source: direct for the backing stems, mapped through
  // the tempo map for the MIDI sequencer.
  function seekAudio(t) {
    const tt = Math.max(0, t || 0)
    if (pb.source.value === 'midi') seekSong(pb.midiTimeOfIndex(Math.max(0, pb.timeToIndex(tt))))
    else pb.seekTo(tt)
  }
  // Seek to a fractional play-order bar index (a click INSIDE a tab bar:
  // index + fraction of the bar), live or paused, on either source.
  function seekIndex(fi) {
    const f = Math.max(0, fi || 0)
    if (pb.source.value === 'midi') seekSong(pb.midiTimeOfIndex(f))
    else pb.seekTo(Math.max(0, pb.indexToTime(f)))
  }

  // default to the backing track when one exists, else MIDI.
  watch(pb.hasBacking, (h) => {
    pb.source.value = h ? 'track' : 'midi'
  }, { immediate: true })
  // fully stop any playback (used when switching source so a paused engine can't
  // resume on the wrong source). Metronome is a global setting now — not forced
  // per source.
  function fullStop() {
    pb.playEpoch++ // abandon any start still awaiting its engine boot
    pb.cancelCountIn()
    if (pb.usingBacking) pb.stopBacking()
    if (pb.usingMidi) pb.stopMidi()
    pb.playing.value = false
  }
  // A song swap (loadSong) sets the source synchronously and may start playback
  // before this watcher flushes — don't let the deferred callback kill it.
  let skipSourceStop = false
  watch(pb.source, () => { if (skipSourceStop) { skipSourceStop = false; return } fullStop() })
  // binding / unbinding an MP3 override changes which synth channels must be muted
  // (and which MP3s play) — re-apply the MIDI mix, which also re-syncs overrides.
  watch(pb.overrideOf, () => { pb.applyMidiMix() })

  // When the song has a backing tempo map, that map is the ONE timeline (the
  // MIDI is warped to follow it), so its average tempo is the song's real tempo —
  // for BOTH sources — overriding the GP's embedded tempo. Falls back to trackBpm
  // (no markers) then 0.
  const mapBpm = computed(() => (pb.hasBacking.value ? (pb.avgBpm.value || pb.trackBpm.value) : 0))
  // the MIDI playback-rate factor (1 = the file's own tempo); when a map is active
  // it's what the map's average is scaled by.
  const midiFactor = () => (pb.midiTempo.value > 0 && pb.midiBpm.value > 0 ? pb.midiTempo.value / pb.midiBpm.value : (pb.speed.value || 1))
  // Unified playback tempo (bpm) shown in the transport. Track: the map average ×
  // the pitch-preserving speed. MIDI: with a map, the map average × the play
  // factor (so the number matches the warped playback, not the GP tempo); without
  // a map, the file's playback bpm.
  const tempo = computed({
    get() {
      if (pb.source.value === 'midi') {
        if (mapBpm.value > 0) return Math.round(mapBpm.value * midiFactor())
        return pb.midiTempo.value || Math.round(pb.bpm.value)
      }
      if (pb.source.value === 'track' && pb.hasBacking.value) return Math.round((mapBpm.value || pb.trackBpm.value) * pb.speed.value)
      return pb.bpm.value
    },
    set(v) {
      v = Math.max(20, Math.min(300, Math.round(Number(v)) || 0))
      if (!v) return
      if (pb.source.value === 'midi') {
        // with a map, scale the play factor so map-average × factor = v; the warp
        // keeps the timeline, this just rides on top. Without a map, set the bpm.
        if (mapBpm.value > 0) pb.midiTempo.value = Math.round(pb.midiBpm.value * (v / mapBpm.value))
        else pb.midiTempo.value = v
      } else if (pb.source.value === 'track' && pb.hasBacking.value) {
        pb.setSpeed(v / (mapBpm.value || pb.trackBpm.value || v))
      } else pb.bpm.value = v
    },
  })
  pb.tempo = tempo // the metronome's count-in clicks at this rate
  // Tap tempo: the tapped bpm is what the user hears at the CURRENT bar. With
  // a tempo map (sync markers, or tempo changes in the MIDI file) that bar's
  // own tempo differs from the song average the transport tempo is expressed
  // in, so scale by average/local: every section keeps its ratio to the others.
  function tapTempo(bpm) {
    const fb = pb.flatBars.value
    const i = Math.max(0, Math.min(fb.length - 1, pb.currentBarIdx.value || 0))
    const beats = fb.length ? parseSig(fb[i].sig || '4/4')[0] : 0
    let avg = 0
    let barSec = 0
    if (mapBpm.value > 0) {
      avg = mapBpm.value
      barSec = pb.indexToTime(i + 1) - pb.indexToTime(i)
    } else if (pb.source.value === 'midi' && pb.midiBarTimes.length > i) {
      avg = pb.midiBpm.value
      barSec = (i + 1 < pb.midiBarTimes.length ? pb.midiBarTimes[i + 1] : pb.midiDur.value) - pb.midiBarTimes[i]
    }
    const local = barSec > 0 && beats ? beats * 60 / barSec : 0
    tempo.value = avg > 0 && local > 0 ? bpm * avg / local : bpm
  }
  // the source's "original" tempo, for the reset button.
  const tempoBase = computed(() => {
    if (pb.source.value === 'midi') return Math.round(mapBpm.value > 0 ? mapBpm.value : pb.midiBpm.value)
    if (pb.source.value === 'track' && pb.hasBacking.value) return Math.round(mapBpm.value || pb.trackBpm.value)
    return meta.value.tempo_bpm || 90
  })

  function togglePlay() {
    // FIRST, before any branch or await: the gesture is only good for as long as
    // this call stack runs, and the MIDI path awaits a generation before it
    // would otherwise get round to starting the context. See unlockCtx.
    pb.unlockCtx()
    if (pb.playing.value) { pausePlayback(); return }
    if (pb.source.value === 'midi') { pb.startOrResumeMidi(); return }
    // resume if already engaged, else start fresh
    if (pb.usingBacking) {
      pb.playFrom(pb.pausedAt) // resume all stems together from where we paused
    } else if (pb.source.value === 'track' && pb.hasBacking.value) {
      pb.startBacking()
    }
  }
  // Rewind to the very start of the song WITHOUT auto-starting: stop playback and
  // point the start at bar 1, so the next Play begins from the top (with count-in).
  // Stop/pause act on the engines that are ACTUALLY engaged, not on the visible
  // source: a start still booting in the background could otherwise leave an
  // orphan engine playing that the routed stop can never reach.
  function restart() {
    pb.playEpoch++
    const first = pb.flatBars.value[0] ? pb.flatBars.value[0].absBar : 0
    if (pb.usingMidi || pb.source.value === 'midi') pb.stopMidi()
    if (pb.usingBacking) pb.stopBacking()
    pb.playing.value = false
    pb.startBar.value = first
    pb.currentBar.value = first
    // stopBacking() only clears this when backing was actually engaged; a stale
    // seek (bar click, ruler drag) made while already stopped survives otherwise
    // and overrides the start marker on the next Play (see startBacking's
    // pausedAt override) — restart must always drop it, not just on that path.
    pb.pausedAt = 0
    pb.midiSeekAt = null
  }
  // Stop button: halt and park the cursor on the selection (the loop start, else
  // the highlighted start bar), or on bar 1 when nothing is selected, and bring
  // that bar into view.
  function stop() {
    const first = pb.flatBars.value[0] ? pb.flatBars.value[0].absBar : 0
    const target = pb.hasLoop.value ? pb.loopStart.value : (pb.startBar.value || first)
    restart()
    pb.currentBarIdx.value = Math.max(0, pb.idxOfBar(target))
    pb.playheadFrac.value = 0
    if (target !== first) {
      onBarClick(target)
      if (pb.source.value === 'midi') pb.midiCur.value = pb.midiBarTime(target)
    }
    pb.scrollToBar(target)
  }
  function pausePlayback() {
    pb.playEpoch++
    pb.cancelCountIn()
    if (pb.usingMidi) pb.pauseMidi()
    if (pb.usingBacking) pb.pauseBacking()
    if (!pb.usingMidi && !pb.usingBacking) pb.playing.value = false
  }

  function onBarClick(absBar) {
    pb.midiSeekAt = null
    pb.startBar.value = absBar
    pb.currentBar.value = absBar
    // move the tab cursor to the clicked bar immediately (incl. when paused).
    pb.currentBarIdx.value = Math.max(0, pb.idxOfBar(absBar))
    pb.playheadFrac.value = 0
    if (pb.source.value === 'midi') {
      // live-seek only while playing; otherwise startBar drives the next play
      if (pb.midiPlayer && pb.playing.value) {
        pb.midiLiveSeek(pb.midiBarTime(absBar))
      }
      return
    }
    if (pb.source.value === 'track' && pb.hasBacking.value) {
      // jump to that bar (keeps playing if it was)
      pb.seekTo(Math.max(0, pb.indexToTime(Math.max(0, pb.idxOfBar(absBar)))))
    }
  }

  // keyboard navigation (ignored while typing in a field)
  function curIdx() {
    const b = pb.currentBar.value || pb.startBar.value
    const i = pb.idxOfBar(b)
    return i < 0 ? 0 : i
  }
  function jumpTo(absBar) {
    if (absBar == null) return
    onBarClick(absBar)
    pb.scrollToBar(absBar)
  }
  function navBar(d) {
    const fb = pb.flatBars.value
    if (!fb.length) return
    jumpTo(fb[Math.min(fb.length - 1, Math.max(0, curIdx() + d))].absBar)
  }
  function navSection(d) {
    const starts = (view.value.sections || []).map((s) => s.start_bar)
    if (!starts.length) return
    const cur = pb.currentBar.value || pb.startBar.value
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
      case 'Home': e.preventDefault(); jumpTo(pb.flatBars.value[0] && pb.flatBars.value[0].absBar); break
      case 'KeyM': pb.metronome.value = !pb.metronome.value; break
    }
  }
  // Seed the transport tempo from the current song's metadata. Was inline in
  // onMounted (once per SongSheet); now called on every song swap by loadSong.
  function initTempoFromMeta() {
    if (!props.song) return
    if (meta.value.tempo_bpm) {
      pb.bpm.value = meta.value.tempo_bpm
      if (!(props.song.backing_sync && props.song.backing_sync.bpm)) pb.trackBpm.value = meta.value.tempo_bpm
    }
  }
  // Reset the per-song engine state that modules seed once at construction, so a
  // song swap starts clean (no leaked bars/markers, no stale mix/bindings). Order
  // mirrors construction: overrides/backing/midi, then tempo (backing seeds
  // trackBpm from its saved sync; tempo only fills in when there's no sync bpm).
  function resetSongState() {
    for (const k in pb.markers) delete pb.markers[k]
    pb.startBar.value = 0; pb.currentBar.value = 0
    pb.currentBarIdx.value = 0; pb.playheadFrac.value = 0
    pb.loopEnabled.value = false; pb.loopStart.value = 0; pb.loopEnd.value = 0 // bars of the old song
    pb.midiBarTimes = []; pb.midiBeatTimes = []
    if (pb.resetOverridesSong) pb.resetOverridesSong()
    if (pb.resetBackingSong) pb.resetBackingSong()
    if (pb.resetMidiSong) pb.resetMidiSong()
    pb.resetCuesSong()
    initTempoFromMeta()
  }
  // Swap the current song: stop + tear down the previous song's engine state, point
  // the reactive inputs at the new song (so view/meta/tracks/hasBacking recompute),
  // then reseed the per-song state. The engine (AudioContext, master, soundfont,
  // metronome) lives on. `props` is the singleton's reactive input object.
  function loadSong(song, songId = null, publicToken = '') {
    fullStop()
    pb.dropMidiPlayer()
    pb.destroyBacking()
    pb.stopClicks()
    props.song = song
    props.songId = songId
    props.publicToken = publicToken || ''
    pb.pubTok = publicToken || ''
    resetSongState()
    // Pick the source for the new song NOW, not on the next watcher flush: playSong
    // calls togglePlay() synchronously right after loadSong, and the async
    // hasBacking watch would otherwise leave it starting the OLD song's source
    // (e.g. MIDI kicking in while the bar shows Track).
    const src = pb.hasBacking.value ? 'track' : 'midi'
    if (pb.source.value !== src) { skipSourceStop = true; pb.source.value = src }
  }

  // --- keep the screen on while playing ------------------------------------ //
  // A phone blanking its screen mid-song suspends playback, which for someone
  // reading the sheet while their hands are on the instrument means the song
  // stops exactly when they cannot reach the phone. Screen Wake Lock holds it
  // awake for as long as we are playing, and never longer — it is released on
  // pause/stop so a parked page cannot pin the screen on.
  //
  // The lock is dropped by the browser whenever the page is hidden, so it has to
  // be retaken on the way back. Absent on iOS before 16.4 and outside a secure
  // context: every call degrades to doing nothing.
  let wakeLock = null
  async function acquireWakeLock() {
    if (wakeLock || !navigator.wakeLock) return
    try {
      wakeLock = await navigator.wakeLock.request('screen')
      wakeLock.addEventListener('release', () => { wakeLock = null })
    } catch { /* denied (battery saver, not visible): playback continues anyway */ }
  }
  function releaseWakeLock() {
    if (!wakeLock) return
    const l = wakeLock
    wakeLock = null
    l.release().catch(() => { /* already gone */ })
  }
  watch(pb.playing, (on) => { if (on) acquireWakeLock(); else releaseWakeLock() })
  const onVisible = () => {
    if (document.visibilityState === 'visible' && pb.playing.value) acquireWakeLock()
  }

  onMounted(() => {
    document.addEventListener('visibilitychange', onVisible)
    // Warm playback for a near-instant first Play, in two safe steps:
    //  1) now: prefetch the (large) soundfont BYTES — pure network, no AudioContext
    //     (a context created before a user gesture is suspended, and the worklet's
    //     isReady never resolves while suspended, which would hang the build).
    //  2) on the first user gesture anywhere: build the full player (context can
    //     resume then), so by the time Play is clicked it's ready. One-shot.
    if (pb.pubTok) fetchPublicSoundfont().catch(() => { /* none / not shared */ })
    else prefetchSoundfont()
    const warmEvents = ['pointerdown', 'keydown', 'touchstart']
    const warm = () => {
      warmEvents.forEach((e) => window.removeEventListener(e, warm))
      pb.unlockCtx() // this IS a gesture — take the chance to start the context
      pb.ensureMidi().catch(() => { /* no midi yet / will generate on play */ })
    }
    warmEvents.forEach((e) => window.addEventListener(e, warm, { passive: true }))
    window.addEventListener('keydown', onKey)
  })
  onUnmounted(() => {
    releaseWakeLock()
    document.removeEventListener('visibilitychange', onVisible)
    pb.dropMidiPlayer()
    pb.stopMidiClock()
    pb.destroyBacking()
    pb.stopClicks()
    if (pb.actx) {
      pb.actx.close().catch(() => {})
      pb.actx = null; pb.masterGain = null; pb.masterIn = null; pb.masterLimiter = null; pb.safetyClip = null
      pb.ovrBus = null; pb.ovrGains.clear()
    }
    window.removeEventListener('keydown', onKey)
  })

  return {
    // transport state
    playing: pb.playing, source: pb.source, bpm: pb.bpm, trackBpm: pb.trackBpm,
    metronome: pb.metronome, autoscroll: pb.autoscroll, startBar: pb.startBar, currentBar: pb.currentBar,
    countIn: pb.countIn, // count-in before playback (drum sticks, or the pre-roll cues)
    refSig: pb.refSig, // the song's dominant meter (pre-roll bars are drawn in it)
    tempo, tempoBase, tapTempo, // unified tempo across sources
    // loop region (shared across all sources)
    loopEnabled: pb.loopEnabled, loopStart: pb.loopStart, loopEnd: pb.loopEnd, hasLoop: pb.hasLoop,
    setLoopRegion: pb.setLoopRegion, clearLoop: pb.clearLoop, toggleLoop: pb.toggleLoop,
    // single config panel toggle
    cfgOpen: pb.cfgOpen,
    fxEditing: pb.fxEditing, // pedalboard open → freeze VU (native-select flicker)
    // unified transport time (file position for MIDI, audio clock for track)
    songCur, songDur,
    // unified master (volume/mute/seek) for the floating-bar second line
    songVol, setSongVol, songMuted, toggleSongMuted, seekSong,
    // metronome
    metroVol: pb.metroVol, clicks: pb.clicks, cycleClick: pb.cycleClick,
    // sound cues pinned on the bar grid
    cues: pb.cues, cuesOn: pb.cuesOn, cueVol: pb.cueVol, cueEdit: pb.cueEdit, cueDiv: pb.cueDiv,
    toggleCue: pb.toggleCue, clearCues: pb.clearCues,
    // backing tracks
    hasBacking: pb.hasBacking, tracks: pb.tracks, backingStems: pb.backingStems,
    overrideCandidates: pb.overrideCandidates, offset: pb.offset, posText: pb.posText,
    markers: pb.markers, buffersReady: pb.buffersReady, loading: pb.loading,
    start: pb.start, setStart: pb.setStart,
    // MP3 channel overrides (bind an existing backing stem to a MIDI mixer row)
    bindOverride: pb.bindOverride, unbindOverride: pb.unbindOverride, isOverrideTid: pb.isOverrideTid,
    trackName: pb.trackName, trackVol: pb.trackVol, trackMuted: pb.trackMuted,
    setTrackVolume: pb.setTrackVolume, toggleTrackMuted: pb.toggleTrackMuted, renameTrack: pb.renameTrack,
    trackSolo: pb.trackSolo, toggleTrackSolo: pb.toggleTrackSolo, trackLevels: pb.trackLevels, colorFor,
    moveTrack: pb.moveTrack,
    masterVol: pb.masterVol, masterMuted: pb.masterMuted,
    setMasterVolume: pb.setMasterVolume, toggleMasterMuted: pb.toggleMasterMuted,
    masterDur: pb.masterDur, masterCur: pb.masterCur, seekMaster: pb.seekMaster,
    // tempo snapshots (pitch-preserving)
    speed: pb.speed, setSpeed: pb.setSpeed, tabs: pb.tabs, activeVariant: pb.activeVariant,
    selectVariant: pb.selectVariant, addVariant: pb.addVariant, removeVariant: pb.removeVariant,
    onLoadTrack: pb.onLoadTrack, upload: pb.upload, removeTrack: pb.removeTrack,
    markSection: pb.markSection, clearMarker: pb.clearMarker, setMarker: pb.setMarker,
    theoTime: pb.theoTime, fmtTime, stopBacking: pb.stopBacking, resyncClicks: pb.resyncClicks,
    // sync editor: audio-timeline position (any source), the grid mapping, and
    // access to the decoded stems for the spectrogram.
    audioPos, indexToTime: pb.indexToTime, timeToIndex: pb.timeToIndex, beatsPerBar: pb.beatsPerBar,
    seekAudio, seekIndex, seekPeaks: pb.seekPeaks,
    // section labels on the transport timeline + loop-as-time-range helpers
    sectionMarks: pb.sectionMarks, sectionColors: pb.sectionColors, loopRange: pb.loopRange,
    loopFromRange: pb.loopFromRange, loopFromBars: pb.loopFromBars, jumpTo,
    getBuffer: pb.getBuffer,
    ensureBuffers: () => pb.loadBuffers(),
    // MIDI backing
    hasMidi: pb.hasMidi, midiCur: pb.midiCur, midiDur: pb.midiDur, midiLoading: pb.midiLoading,
    midiErr: pb.midiErr, onLoadMidi: pb.onLoadMidi, removeMidi: pb.removeMidi, genMidi: pb.genMidi,
    midiChannels: pb.midiChannels, midiLevels: pb.midiLevels,
    toggleMidiMute: pb.toggleMidiMute, toggleMidiSolo: pb.toggleMidiSolo, midiUnmuteAll: pb.midiUnmuteAll,
    setMidiVolume: pb.setMidiVolume,
    setMidiPan: pb.setMidiPan, setMidiOctave: pb.setMidiOctave, setMidiProgram: pb.setMidiProgram,
    refreshMidiChannels: pb.refreshMidiChannels, moveMidiChannel: pb.moveMidiChannel,
    setMidiPedal: pb.setMidiPedal, resetMidiChannel: pb.resetMidiChannel,
    channelPresets: pb.channelPresets, saveChannelPresetAs: pb.saveChannelPresetAs,
    removeChannelPreset: pb.removeChannelPreset, applyChannelPreset: pb.applyChannelPreset,
    renameChannelPreset: pb.renameChannelPreset, midiDirty: pb.midiDirty, saveMidiMix: pb.saveMidiMix,
    soundfontSel: pb.soundfontSel, loadSoundfonts: pb.loadSoundfonts,
    soundfontCatalog: pb.soundfontCatalog, loadCatalog: pb.loadCatalog,
    setChannelInstrument: pb.setChannelInstrument, shortFont,
    playheadFrac: pb.playheadFrac, currentBarIdx: pb.currentBarIdx, flatBars: pb.flatBars,
    livePosIndex,
    gmInstruments: GM_NAMES,
    midiFx: pb.midiFx, // master mastering: gain / reverb / chorus
    masterEq: pb.masterEq, resetEq: pb.resetEq, // global 5-band master EQ
    // transport actions
    togglePlay, restart, stop, onBarClick, navBar, navSection,
    // song swap (global player): point the engine at a new current song
    loadSong,
  }
}
