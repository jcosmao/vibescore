import { reactive, ref, watch } from 'vue'
import {
  uploadMidi, deleteMidi, generateMidi, songMidiUrl, fetchSoundfont, setMidiMix,
  soundfontInfo, selectSoundfont, prefetchSoundfont, soundfontPresets, fetchSoundfontByName,
} from '../api.js'
import { listChannelPresets, saveChannelPreset, deleteChannelPreset } from '../api.js'
import { fetchPublicSoundfont, publicMidiUrl } from '../api.js'
import { createMidiPlayer, midiBoot } from '../midiPlayer.js'
import { parseSig, sigPulses, normPedal, shortFont, autoPan } from './utils.js'
import { showAlert } from '../dialog.js'

// The MIDI engine: the spessasynth player (build/teardown/clock/warp), its
// per-channel mixer (mutes, sends, instruments, pedalboard, persistence), the
// channel presets, and the soundfont library / cross-font instrument catalog.
export function createMidi(pb) {
  // --- MIDI backing (a .mid played in-browser by spessasynth via the global
  // soundfont). Exclusive with synth/track: the user picks one source. ----- //
  const hasMidi = ref(!!pb.props.song?.has_midi)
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
  let midiRaf = null
  let midiGenFailed = false // auto-generation crashed this session — don't retry on every Play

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
    if (pb.ovrBus) pb.ovrBus.gain.value = midiFx.gain // MP3 overrides ride the MIDI master
    if (pb.midiPlayer) pushMasterFx()
    markMixDirty()
  }, { deep: true })

  // --- MIDI timeline (bar/beat times from the file's own ticks) ------------ //
  // currentTime is the song-timeline position (seconds at the file's base
  // tempo), so the bar grid maps with the file's own bpm regardless of the
  // playback-rate (tempo) override.
  function secPerBar() { return (60 / midiBpm.value) * pb.beatsPerBar.value }
  // Precompute each play-order bar's start time (seconds) from the MIDI's own
  // ticks + tempo map, so the bar highlight follows the file exactly (not an
  // approximate constant-tempo guess).
  function buildMidiBarTimes() {
    pb.midiBarTimes = []
    pb.midiBeatTimes = []
    if (!pb.midiPlayer || !pb.midiPlayer.ppq) return
    const ppq = pb.midiPlayer.ppq
    const fb = pb.flatBars.value
    // Accumulate ticks bar by bar so each bar's own time signature is honoured
    // (a 2/4 bar is half a 4/4 bar); the bar grid + metronome stay in sync.
    // Empty sig means 4/4 (the parser leaves the default empty). midiBeatTimes
    // holds one entry per metronome pulse, parallel to pb.pulseGrid.
    let tick = 0
    for (let k = 0; k < fb.length; k++) {
      pb.midiBarTimes.push(pb.midiPlayer.ticksToSeconds(tick))
      const [num, den] = parseSig(fb[k].sig || '4/4')
      const barTicks = num * ppq * 4 / den
      const p = sigPulses(fb[k].sig)
      for (let j = 0; j < p; j++) pb.midiBeatTimes.push(pb.midiPlayer.ticksToSeconds(tick + j * barTicks / p))
      tick += barTicks
    }
  }
  function midiBarTime(absBar) {
    const i = Math.max(0, pb.idxOfBar(absBar))
    if (pb.midiBarTimes.length) return pb.midiBarTimes[Math.min(i, pb.midiBarTimes.length - 1)] || 0
    return i * secPerBar()
  }
  function midiBarFromTime(t) {
    const fb = pb.flatBars.value
    if (!fb.length) return 0
    if (pb.midiBarTimes.length) {
      let idx = 0
      for (let k = 0; k < pb.midiBarTimes.length; k++) {
        if (pb.midiBarTimes[k] <= t + 1e-3) idx = k; else break
      }
      return fb[Math.min(idx, fb.length - 1)].absBar
    }
    const idx = Math.min(fb.length - 1, Math.max(0, Math.floor(t / secPerBar() + 1e-3)))
    return fb[idx].absBar
  }
  // fractional play-order bar index at MIDI song-time t (for mapping to audio time
  // via the backing sync map indexToTime, so overrides follow the same grid).
  function midiFracIndex(t) {
    const bt = pb.midiBarTimes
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
    const bt = pb.midiBarTimes
    if (!bt.length) return 0
    const k = Math.max(0, Math.min(bt.length - 1, Math.floor(i)))
    const t0 = bt[k]
    const t1 = (k + 1 < bt.length) ? bt[k + 1] : midiDur.value
    return t0 + Math.max(0, Math.min(1, i - k)) * (t1 - t0)
  }

  // --- global tempo map applied to MIDI playback ----------------------------
  // When the song has backing audio, its sync map (offset/trackBpm/markers) is
  // the ONE timeline of the song: the MIDI sequencer is rate-warped so every
  // bar spans the same wall-clock time as that bar in the audio. An MP3 channel
  // override can then play at the plain user speed and stays in sync by
  // construction (no per-segment tempo guessing).
  function warpActive() {
    return pb.hasBacking.value && pb.midiBarTimes.length > 0 && pb.trackBpm.value > 0 && isFinite(pb.trackBpm.value)
  }
  // Sequencer rate for the bar under MIDI-time t: (MIDI bar duration) / (audio
  // bar duration). >1 = the file's bar is longer than the audio's, so run faster.
  function midiWarpRate(t) {
    const i = midiFracIndex(t)
    const k = Math.max(0, Math.min(pb.midiBarTimes.length - 1, Math.floor(i)))
    const m0 = pb.midiBarTimes[k]
    const m1 = (k + 1 < pb.midiBarTimes.length) ? pb.midiBarTimes[k + 1] : midiDur.value
    const ad = pb.indexToTime(k + 1) - pb.indexToTime(k)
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
    if (!pb.midiPlayer || !pb.playing.value) { midiRaf = null; return }
    // Two clocks: `auth` (audio-clock accurate) drives the sync/warp/loop logic
    // and the MP3-override anchoring; `vis` (smoothed with performance.now) drives
    // the on-screen bar highlight + tab cursor so they glide instead of stepping
    // in the worklet's coarse time updates. midiCur (the reactive the UI reads) is
    // the visual one — the sync-editor playhead should be smooth too.
    const auth = pb.midiPlayer.currentTime
    midiCur.value = pb.midiPlayer.visualTime
    // tempo-map warp: re-aim the sequencer rate at the current bar's ratio.
    // Cheap (one map lookup); only pushed to the worklet on a real change.
    if (warpActive()) {
      const r = midiUserFactor() * midiWarpRate(auth)
      if (!(Math.abs(r - pb.lastWarpRate) < 0.002)) { pb.midiPlayer.setTempo(r); pb.lastWarpRate = r }
      // drift guard for MP3 overrides: the warp is exact per bar but rate
      // changes land on frame boundaries, so tiny errors can accumulate on long
      // songs. Compare where the override audio IS vs where the map says it
      // SHOULD be, and re-anchor past 60ms (at most once per second).
      if (pb.ovAnchor && pb.overrideNodes.size && pb.actx && pb.actx.currentTime - pb.lastDriftFix > 1) {
        const exp = pb.indexToTime(midiFracIndex(auth))
        const act = pb.ovAnchor.audioAt + (pb.actx.currentTime - pb.ovAnchor.ctxT) * pb.ovAnchor.rate
        if (isFinite(exp) && Math.abs(act - exp) > 0.06) { pb.lastDriftFix = pb.actx.currentTime; pb.startOverrides() }
      } else if (!pb.overrideNodes.size && pb.overrideOf.value.size && pb.actx && pb.actx.currentTime - pb.lastDriftFix > 1) {
        // watchdog: overrides are bound but NOTHING is playing — e.g. the start
        // was anchored on a stale sequencer position and skipped past the buffer
        // end. Restart as long as an audible binding should be sounding here.
        const anySolo = midiSoloSet.size > 0
        const exp = pb.indexToTime(midiFracIndex(auth))
        for (const [g, t] of pb.overrideOf.value) {
          if (midiMute.has(g) || (anySolo && !midiSoloSet.has(g))) continue
          const buf = pb.buffers.get(t.id)
          if (buf && isFinite(exp) && exp >= -0.5 && exp < buf.duration - 0.25) {
            pb.lastDriftFix = pb.actx.currentTime
            pb.startOverrides()
            break
          }
        }
      }
    }
    // loop region: seek back to the region start once past its end (authoritative
    // time so the jump fires exactly at the boundary, not on the smoothed clock).
    if (pb.hasLoop.value) {
      const ei = pb.idxOfBar(pb.loopEnd.value)
      const endT = (ei + 1 < pb.midiBarTimes.length) ? pb.midiBarTimes[ei + 1] : midiDur.value
      if (auth >= endT - 0.01) {
        midiLiveSeek(midiBarTime(pb.loopStart.value))
      }
    } else if (pb.isPattern.value && midiDur.value > 0 && auth >= midiDur.value - 0.08) {
      // patterns loop the whole file forever — seek back just before the end so
      // the sequencer doesn't pause on reaching it.
      midiLiveSeek(0)
    }
    const ab = midiBarFromTime(midiCur.value)
    if (ab !== pb.currentBar.value) {
      pb.currentBar.value = ab
      // Don't autoscroll while a pedalboard is open: scrollIntoView's smooth
      // scroll dismisses the open native <select> popups (mod/reverb type,
      // presets) every bar — that was the real "flickering dropdown", not the VU.
      if (pb.autoscroll.value && !pb.fxEditing.value) pb.scrollToBar(ab)
    }
    // play-order index + fraction through the current bar, for the tab cursor
    if (pb.midiBarTimes.length) {
      const bi = Math.max(0, pb.idxOfBar(ab))
      pb.currentBarIdx.value = bi
      const t0 = pb.midiBarTimes[bi] || 0
      const t1 = (bi + 1 < pb.midiBarTimes.length) ? pb.midiBarTimes[bi + 1] : midiDur.value
      pb.playheadFrac.value = t1 > t0 ? Math.min(1, Math.max(0, (midiCur.value - t0) / (t1 - t0))) : 0
    }
    // sample per-channel VU levels only while the mixer panel is open (saves
    // per-frame work so the tab cursor stays smooth when it's closed).
    if (pb.cfgOpen.value && pb.midiPlayer.channelLevel) {
      const lv = {}
      for (const g of pb.midiPlayer.channels) lv[g] = pb.midiPlayer.channelLevel(g)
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
  const midiPedal = {}  // g -> pedalboard insert chain (see utils normPedal)
  const MIDI_BRIGHT_DEF = 64
  const MIDI_DECAY_DEF = 64
  function applyMidiMix() {
    if (!pb.midiPlayer) return
    // keep GP helper-track channels (@$Chords$@ / @$Strumming$@) silent — they're
    // excluded from the mixer rows but still exist in the synth.
    for (const g of (pb.midiPlayer.mutedChannels || [])) pb.midiPlayer.setMute(g, true)
    const anySolo = midiSoloSet.size > 0
    const rows = pb.midiPlayer.channelInfo()
    const melodic = rows.filter((r) => !r.drum)
    midiChannels.value = rows.map((r) => {
      const userEff = midiMute.has(r.g) || (anySolo && !midiSoloSet.has(r.g))
      // a bound MP3 override always silences the synth channel (the MP3 plays in
      // its place); it stays silent too when the user muted/soloed-out the channel.
      const hasOverride = pb.overrideOf.value.has(r.g)
      pb.midiPlayer.setMute(r.g, userEff || hasOverride)
      // (re)post our per-channel sends: the file's own CCs (written by the
      // sequencer at t=0) can stomp ours, so we re-apply here (also ~300ms after play).
      const rev = midiRev[r.g] != null ? midiRev[r.g] : MIDI_REV_BASE
      const cho = midiChorusCh[r.g] != null ? midiChorusCh[r.g] : 0
      midiRev[r.g] = rev; midiChorusCh[r.g] = cho
      pb.midiPlayer.setChannelReverb(r.g, rev)
      pb.midiPlayer.setChannelChorus(r.g, cho)
      // brightness (filter cutoff) + decay (release): default neutral (64)
      const bright = midiBright[r.g] != null ? midiBright[r.g] : MIDI_BRIGHT_DEF
      const decay = midiDecay[r.g] != null ? midiDecay[r.g] : MIDI_DECAY_DEF
      midiBright[r.g] = bright; midiDecay[r.g] = decay
      pb.midiPlayer.setChannelBrightness(r.g, bright)
      pb.midiPlayer.setChannelDecay(r.g, decay)
      // pedal insert (boost/crunch) — re-applied so the routing survives rebuilds
      pb.midiPlayer.setChannelPedal(r.g, midiPedal[r.g] || null)
      // pan (auto-spread default), octave shift, instrument override
      let pan = midiPan[r.g]
      if (pan == null) pan = r.drum ? 0 : autoPan(melodic.findIndex((m) => m.g === r.g), melodic.length)
      midiPan[r.g] = pan
      pb.midiPlayer.setPan(r.g, pan)
      const oct = midiOct[r.g] || 0
      pb.midiPlayer.setOctave(r.g, oct)
      const prog = midiProg[r.g] != null ? midiProg[r.g] : pb.midiPlayer.programOf(r.g)
      if (midiProg[r.g] != null) {
        pb.midiPlayer.setProgram(r.g, prog)
        // a GM program the file never used is outside the sequencer's preload
        pb.midiPlayer.primeChannel(r.g, `${r.g}|main|${prog}`)
      }
      if (midiVol[r.g] == null) midiVol[r.g] = r.gain
      // cross-font instrument override (takes precedence over the GM program)
      const pt = !r.drum ? midiPatch[r.g] : null
      if (pt) applyChannelPatch(r.g)
      let name = r.drum ? 'Drums'
        : pt ? `${shortFont(pt.font)}: ${pt.name}`
          : (pb.midiPlayer.gmNames[prog] || r.name)
      // channels moved to a secondary MIDI port by channel-separation can share a
      // name; tag them with the port so the rows stay distinct.
      const portTag = r.g >= 16 ? ` · P${Math.floor(r.g / 16) + 1}` : ''
      const trackName = (r.trackName || name) + portTag
      const ov = pb.overrideOf.value.get(r.g) || null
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
    pb.resyncOverrides()
  }
  function refreshMidiChannels() { applyMidiMix() } // re-read names/gain + re-apply mix

  // --- per-song persistence of the MIDI mixer (master + per-channel) ---------
  function midiMixData() {
    const ch = {}
    // per-channel settings carry the GP track name so a later load can follow
    // the track if regeneration reshuffles the global channel numbers.
    const names = {}
    if (pb.midiPlayer) for (const r of pb.midiPlayer.channelInfo()) names[r.g] = r.trackName
    for (const g of (pb.midiPlayer ? pb.midiPlayer.channels : [])) {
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
          dr: { o: midiPedal[g].drive.on ? 1 : 0, m: midiPedal[g].drive.model, d: midiPedal[g].drive.drive, t: midiPedal[g].drive.tone, l: midiPedal[g].drive.level },
          co: { o: midiPedal[g].comp.on ? 1 : 0, a: midiPedal[g].comp.amount, s: midiPedal[g].comp.sustain },
          dl: { o: midiPedal[g].delay.on ? 1 : 0, t: midiPedal[g].delay.time, f: midiPedal[g].delay.fb, m: midiPedal[g].delay.mix },
          rv: { o: midiPedal[g].reverb.on ? 1 : 0, ty: midiPedal[g].reverb.type, s: midiPedal[g].reverb.size, m: midiPedal[g].reverb.mix },
          tb: { o: midiPedal[g].tube.on ? 1 : 0, d: midiPedal[g].tube.drive, t: midiPedal[g].tube.tone, l: midiPedal[g].tube.level },
          mo: { o: midiPedal[g].mod.on ? 1 : 0, ty: midiPedal[g].mod.type, r: midiPedal[g].mod.rate, d: midiPedal[g].mod.depth, m: midiPedal[g].mod.mix },
          eq: { o: midiPedal[g].eq.on ? 1 : 0, b: midiPedal[g].eq.bass, md: midiPedal[g].eq.mid, t: midiPedal[g].eq.treble },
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
    applyMidiMix(); markMixDirty()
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
    if (pb.midiPlayer) {
      const nameOfG = {}
      const gOfName = {}
      for (const r of pb.midiPlayer.channelInfo()) {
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
        // regeneration can merge two saved channels onto one current channel
        // (port separation collapsing); prefer the first-seen channel's
        // fields on conflict but still bring over any field it left unset,
        // instead of silently discarding the second channel's saved mix.
        else remapped[g] = { ...c, ...remapped[g] }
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
      if (c.v != null) { const v = Math.min(1, c.v); midiVol[g] = v; pb.midiPlayer.setVolume(g, v) }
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
        midiPedal[g] = (f.dr || f.co || f.dl || f.rv || f.tb || f.mo || f.eq || f.vl)
          ? normPedal({
            drive: f.dr ? { on: !!f.dr.o, model: f.dr.m || 'deluxe', drive: f.dr.d, tone: f.dr.t, level: f.dr.l } : null,
            comp: f.co ? { on: !!f.co.o, amount: f.co.a, sustain: f.co.s } : null,
            delay: f.dl ? { on: !!f.dl.o, time: f.dl.t, fb: f.dl.f, mix: f.dl.m } : null,
            reverb: f.rv ? { on: !!f.rv.o, type: f.rv.ty || 'hall', size: f.rv.s, mix: f.rv.m } : null,
            tube: f.tb ? { on: !!f.tb.o, drive: f.tb.d, tone: f.tb.t, level: f.tb.l } : null,
            mod: f.mo ? { on: !!f.mo.o, type: f.mo.ty || 'chorus', rate: f.mo.r, depth: f.mo.d, mix: f.mo.m } : null,
            eq: f.eq ? { on: !!f.eq.o, bass: f.eq.b, mid: f.eq.md, treble: f.eq.t } : null,
            vol: f.vl ? { on: !!f.vl.o, level: f.vl.l } : null,
          })
          // legacy flat shape (drive-only pedal)
          : normPedal({ drive: { on: !!f.o, drive: f.d, tone: f.t, level: f.l } })
      }
    }
  }
  // The mix is saved explicitly (saveMidiMix), not on every change: edits stay
  // local until then, and a reload of the page/song brings back the saved mix.
  // midiDirty compares the live mix against the last saved one, so undoing an
  // edit by hand (or a load echoing through the midiFx watch) is not "dirty".
  const midiDirty = ref(false)
  let savedMixSnap = null // JSON of the saved mix, as midiMixData() renders it
  let unsavedMix = null   // live edits carried across a player rebuild (same song)
  function markMixDirty() {
    if (!pb.midiPlayer || pb.props.songId == null || pb.pubTok) return // read-only public view never saves
    midiDirty.value = JSON.stringify(midiMixData()) !== savedMixSnap
  }
  async function saveMidiMix() {
    if (!pb.midiPlayer || pb.props.songId == null || pb.pubTok) return
    const d = midiMixData()
    await setMidiMix(pb.props.songId, d)
    if (pb.props.song) pb.props.song.midi_mix = d // rebuilds (regenerate, font switch) start from it
    savedMixSnap = JSON.stringify(d)
    midiDirty.value = false
  }

  function toggleMidiMute(g) {
    midiMute.has(g) ? midiMute.delete(g) : midiMute.add(g)
    applyMidiMix(); markMixDirty()
  }
  function toggleMidiSolo(g) {
    midiSoloSet.has(g) ? midiSoloSet.delete(g) : midiSoloSet.add(g)
    applyMidiMix(); markMixDirty()
  }
  function midiUnmuteAll() {
    midiMute.clear()
    midiSoloSet.clear()
    applyMidiMix(); markMixDirty()
  }
  // One shape for every per-channel knob: clamp, remember in its map, push to
  // the synth, patch the mixer row in place (no full refresh), persist. `method`
  // is the midiPlayer method name; `rowKey` the midiChannels row field.
  function setChannelKnob(g, map, method, rowKey, val) {
    if (!pb.midiPlayer) return
    map[g] = val
    pb.midiPlayer[method](g, val)
    const row = midiChannels.value.find((r) => r.g === g)
    if (row) row[rowKey] = val
    markMixDirty()
  }
  const ccVal = (v) => Math.max(0, Math.min(127, Math.round(v))) // clamp to MIDI CC range
  function setMidiVolume(g, v) {
    // unity is the ceiling: cut yes, boost no
    setChannelKnob(g, midiVol, 'setVolume', 'gain', Math.min(1, Math.max(0, v)))
  }
  function setMidiReverb(g, v) { setChannelKnob(g, midiRev, 'setChannelReverb', 'reverb', ccVal(v)) }
  function setMidiChorus(g, v) { setChannelKnob(g, midiChorusCh, 'setChannelChorus', 'chorus', ccVal(v)) }
  function setMidiBrightness(g, v) { setChannelKnob(g, midiBright, 'setChannelBrightness', 'bright', ccVal(v)) }
  function setMidiDecay(g, v) { setChannelKnob(g, midiDecay, 'setChannelDecay', 'decay', ccVal(v)) }
  function setMidiPan(g, v) { setChannelKnob(g, midiPan, 'setPan', 'pan', Math.max(-1, Math.min(1, v))) }
  function setMidiOctave(g, o) { setChannelKnob(g, midiOct, 'setOctave', 'octave', Math.max(-2, Math.min(2, Math.round(o)))) }

  // --- global channel presets: named instrument+fx bundles ------------------
  // A preset carries the SOUND of a row (cross-font patch or GM program,
  // sends, brightness/decay, pedalboard) — not its mix (volume/pan/mute) —
  // and is stored server-side, reusable on every song.
  const channelPresets = ref([])
  async function loadChannelPresets() {
    if (pb.pubTok) return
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
  async function renameChannelPreset(preset, name) {
    const r = await saveChannelPreset(name, preset.data, preset.id)
    channelPresets.value = r.presets || []
  }
  async function removeChannelPreset(id) {
    const r = await deleteChannelPreset(id)
    channelPresets.value = r.presets || []
  }
  async function applyChannelPreset(g, preset) {
    if (!pb.midiPlayer || !preset) return
    const d = preset.data || {}
    if (d.patch && d.patch.font) {
      midiPatch[g] = { font: d.patch.font, bank: d.patch.bank || 0, program: d.patch.program || 0, name: d.patch.name || '' }
      delete midiProg[g]
    } else {
      delete midiPatch[g]
      if (d.program != null) midiProg[g] = d.program
      else delete midiProg[g]
      pb.midiPlayer.clearChannelPatch(g)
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
    markMixDirty()
  }

  // Reset ONE channel to its defaults: file instrument (patch/program), unity
  // volume, auto pan, base sends, neutral brightness/decay, octave 0, pedal
  // off, unmuted/unsoloed. applyMidiMix re-seeds the defaults for the deleted
  // keys and pushes everything to the synth.
  function resetMidiChannel(g) {
    if (!pb.midiPlayer) return
    midiMute.delete(g)
    midiSoloSet.delete(g)
    for (const m of [midiVol, midiPan, midiRev, midiChorusCh, midiOct, midiProg, midiPatch, midiBright, midiDecay, midiPedal]) delete m[g]
    midiVol[g] = 1
    pb.midiPlayer.setVolume(g, 1)
    pb.midiPlayer.setOctave(g, 0)
    pb.midiPlayer.clearChannelPatch(g)
    pb.midiPlayer.setChannelPedal(g, null)
    applyMidiMix()
    markMixDirty()
  }
  function setMidiPedal(g, cfg) {
    if (!pb.midiPlayer) return
    if (cfg) midiPedal[g] = normPedal(cfg)
    else delete midiPedal[g]
    pb.midiPlayer.setChannelPedal(g, midiPedal[g] || null)
    const row = midiChannels.value.find((r) => r.g === g)
    if (row) row.pedal = midiPedal[g] || null
    markMixDirty()
  }
  function setMidiProgram(g, p) {
    if (!pb.midiPlayer) return
    const val = Math.max(0, Math.min(127, p | 0))
    midiProg[g] = val
    pb.midiPlayer.setProgram(g, val)
    pb.midiPlayer.primeChannel(g, `${g}|main|${val}`) // same reason as applyChannelPatch
    const row = midiChannels.value.find((r) => r.g === g)
    if (row) { row.program = val; row.name = pb.midiPlayer.gmNames[val] || row.name }
    markMixDirty()
  }

  // --- cross-font instruments: pick any preset from any uploaded soundfont ----- //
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
    if (!pb.midiPlayer) return
    const pt = midiPatch[g]
    if (!pt) { pb.midiPlayer.clearChannelPatch(g); return }
    const offset = pt.font === soundfontSel.value ? 0 : pb.midiPlayer.fontOffset(pt.font)
    pb.midiPlayer.setChannelPatch(g, pt.bank || 0, 0, pt.program || 0, offset)
    // Cross-font patches are never part of the sequencer's preload, so decode
    // their samples now rather than on the first note. Keyed by the patch, so
    // re-applying the same mix (which happens on every applyMidiMix) primes once.
    pb.midiPlayer.primeChannel(g, `${g}|${pt.font}|${pt.bank || 0}|${pt.program || 0}`)
  }
  // Load every secondary font referenced by a channel patch that isn't loaded yet.
  // Each addFont triggers a full synth reset, so returns true if anything loaded
  // (the caller must then re-apply the whole mix).
  async function ensureFonts() {
    if (!pb.midiPlayer || pb.pubTok) return false // cross-font fonts need the authed library
    const needed = new Set()
    for (const g of Object.keys(midiPatch)) {
      const f = midiPatch[g] && midiPatch[g].font
      if (f && f !== soundfontSel.value) needed.add(f)
    }
    // download in parallel, then add one at a time (each add resets the synth)
    const missing = [...needed].filter((f) => !pb.midiPlayer.hasFont(f))
    const bufs = await Promise.all(missing.map((f) => fetchSoundfontByName(f).catch(() => null)))
    let loaded = false
    for (const [i, f] of missing.entries()) {
      if (!bufs[i]) continue
      try { await pb.midiPlayer.addFont(f, bufs[i]); loaded = true } catch { /* skip */ }
    }
    return loaded
  }
  // Re-push the full player state after a synth reset (adding a soundfont resets
  // every channel): master fx that live on the synth, transpose, then the per-
  // channel mix (mute/sends/pan/octave/program + cross-font patches).
  function reapplyEverything() {
    if (!pb.midiPlayer) return
    pb.midiPlayer.setMasterChorus(midiFx.chorus)
    pb.midiPlayer.setTranspose((pb.props.song && pb.props.song.transpose) || 0)
    applyMidiMix()
  }
  // Assign a channel an instrument from any font (preset = {name,program,bank}), or
  // clear it back to the file's own GM instrument when preset is null.
  async function setChannelInstrument(g, font, preset) {
    if (!pb.midiPlayer) return
    const row = midiChannels.value.find((r) => r.g === g)
    if (!preset) {
      delete midiPatch[g]
      pb.midiPlayer.clearChannelPatch(g)
      if (row) { row.patch = null; row.name = pb.midiPlayer.gmNames[pb.midiPlayer.programOf(g)] || row.name }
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
    markMixDirty()
  }
  watch(midiTempo, (v) => {
    if (pb.midiPlayer && v > 0) {
      pb.midiPlayer.setTempo(v / midiBpm.value)
      pb.lastWarpRate = 0 // let the next midiClock frame re-apply the warped rate
      pb.resyncOverrides()
    }
  })
  watch([pb.cfgOpen, pb.source], async () => {
    if (pb.cfgOpen.value && pb.source.value === 'midi') {
      try { await ensureMidi() } catch (e) { midiErr.value = String(e?.message || e) }
      refreshMidiChannels()
    }
    // VU taps follow the panel: the levels are only read while it is open, and
    // 16 analysers pulling audio every quantum is not free — least of all on
    // Firefox, where per-node cost is what separates it from Chrome.
    if (pb.midiPlayer && pb.midiPlayer.setMetering) {
      pb.midiPlayer.setMetering(pb.cfgOpen.value && pb.source.value === 'midi')
    }
  })

  // apply a speed factor (1 = original) to the MIDI tempo too, so tempo
  // snapshots are GLOBAL: one preset drives both the backing stems and the MIDI.
  // Before the file is loaded midiBpm is only the 120 placeholder: scaling it
  // would bake a wrong tempo that the build then keeps. Clear it instead, so
  // the build derives it from pb.speed (already set by selectVariant).
  function applyMidiSpeedFactor(s) {
    if (pb.midiPlayer && midiBpm.value > 0) midiTempo.value = Math.round(midiBpm.value * s)
    else midiTempo.value = 0
  }

  // Build the spessasynth player once (fetches the global sf2 + this song's .mid).
  // Guarded by a shared promise so concurrent callers (a background warm + a Play
  // click) await the SAME build instead of racing two AudioContexts.
  let midiBuildPromise = null
  // Drop the built player (destroy the synth + worklet) so the next
  // ensureMidi() fetches and builds fresh — after replacing the .mid or the
  // soundfont. Safe to call when nothing is built.
  function dropMidiPlayer() {
    if (!pb.midiPlayer) return
    unsavedMix = midiDirty.value ? midiMixData() : null
    try { pb.midiPlayer.destroy() } catch { /* ignore */ }
    pb.midiPlayer = null
  }
  // Push the master mastering knobs (gain/reverb/chorus/tone/bass) to the synth.
  function pushMasterFx() {
    pb.midiPlayer.setMasterGain(midiFx.gain)
    pb.midiPlayer.setMasterReverb(midiFx.reverb)
    pb.midiPlayer.setMasterChorus(midiFx.chorus)
    pb.midiPlayer.setMasterTone(midiFx.tone)
    pb.midiPlayer.setMasterBass(midiFx.bass)
  }
  // Live-seek the playing sequencer: mirror the target in midiCur (the getter
  // lags a seek — worklet round-trip) and re-anchor clicks + MP3 overrides.
  function midiLiveSeek(t) {
    pb.midiPlayer.seq.currentTime = t
    midiCur.value = t
    pb.resyncClicks()
    pb.resyncOverrides(t)
  }
  async function ensureMidi() {
    if (pb.midiPlayer) return
    if (midiBuildPromise) return midiBuildPromise
    midiBuildPromise = buildMidiPlayer()
    try { await midiBuildPromise } finally { midiBuildPromise = null }
  }
  async function buildMidiPlayer() {
    midiErr.value = ''
    midiLoading.value = true
    try {
      pb.ensureCtx()
      try { await pb.actx.resume() } catch { /* ignore */ }
      // start the song's per-channel fonts downloading alongside the main one;
      // ensureFonts picks up the same in-flight fetches once the player exists
      if (!pb.pubTok) {
        const ch = (pb.props.song && pb.props.song.midi_mix && pb.props.song.midi_mix.ch) || {}
        for (const c of Object.values(ch)) if (c && c.op && c.op.f) fetchSoundfontByName(c.op.f).catch(() => { /* retried by ensureFonts */ })
      }
      const [sf2Buf, midiBuf] = await Promise.all([
        pb.pubTok ? fetchPublicSoundfont() : fetchSoundfont(),
        fetch(pb.pubTok ? publicMidiUrl(pb.pubTok) : songMidiUrl(pb.props.songId)).then((r) => {
          // flagged so startMidi can tell "the file isn't there" (recoverable by
          // generating it) from a soundfont or worklet failure (not recoverable,
          // and not worth a 30 s MuseScore run)
          if (!r.ok) throw Object.assign(new Error('no MIDI for this song'), { missingMidi: true })
          return r.arrayBuffer()
        }),
      ])
      // Feed the master EQ + shared final limiter (not actx.destination) so the MIDI mix sums
      // with the metronome through one brickwall instead of clipping the hardware.
      // Watchdog: any synth-boot step can hang forever with NO error (dead
      // worklet, out-of-memory soundbank parse on a phone) — fail loudly with
      // the stage it died at instead of leaving a silent spinner.
      let watchdog
      const stuck = new Promise((_, reject) => {
        watchdog = setTimeout(() => reject(new Error(
          'synthé bloqué à l\'étape "' + (midiBoot.stage || 'boot') + '" (45s) — recharge la page, ou essaie un soundfont plus léger')), 45000)
      })
      try {
        pb.midiPlayer = await Promise.race([createMidiPlayer(midiBuf, sf2Buf, pb.actx, pb.masterIn), stuck])
      } finally {
        clearTimeout(watchdog)
        midiBoot.stage = ''
      }
      // restore the per-song saved mixer (master + per-channel), then push master
      // settings to the fresh player.
      const pending = unsavedMix
      unsavedMix = null
      applyMidiMixData(pending || (pb.props.song && pb.props.song.midi_mix))
      pushMasterFx()
      // A fresh player starts with its VU taps unpatched; if the mixer is
      // already open (song swap, soundfont change) the watcher above will not
      // fire, so seed it from the current state or the meters stay dead.
      pb.midiPlayer.setMetering(pb.cfgOpen.value && pb.source.value === 'midi')
      pb.midiPlayer.setTranspose((pb.props.song && pb.props.song.transpose) || 0) // match the chart
      midiDur.value = pb.midiPlayer.duration
      midiBpm.value = pb.midiPlayer.midiBpm || 120
      // Default the playback tempo to the SONG's tempo (the .mid is generated from
      // the .gp, so they should match); playback rate then maps it onto the file's
      // own embedded tempo. Falls back to the file tempo if the song has none.
      // honour an active tempo snapshot when the player is (re)built
      if (!midiTempo.value) midiTempo.value = Math.round(midiBpm.value * (pb.speed.value || 1))
      buildMidiBarTimes()
      // load any cross-font instruments this song uses (resets the synth), then
      // (re)apply the full mix so nothing is left on the reset defaults.
      await ensureFonts()
      reapplyEverything()
      // reference for midiDirty, taken once applyMidiMix has filled the defaults
      // (auto pan, base sends) so a freshly loaded mix does not read as edited
      if (!pending) savedMixSnap = JSON.stringify(midiMixData())
      markMixDirty()
      if (!pb.pubTok) { loadSoundfonts(); loadCatalog(); loadChannelPresets() } // owner-only extras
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
      if (pb.midiPlayer) {
        const snap = midiMixData() // keep the live mix across the rebuild
        dropMidiPlayer()
        pb.playing.value = false; pb.usingMidi = false; stopMidiClock(); pb.stopClicks()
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
    const epoch = ++pb.playEpoch // invalidate any other in-flight start
    if (pb.usingBacking) pb.stopBacking()
    // MIDI is the default playback for a song; generate it on first play if the
    // .mid doesn't exist yet (needs a configured MuseScore). In the public share
    // view the server generates it on demand when fetched, so skip the owner-only
    // generate call and let ensureMidi pull it.
    if (!hasMidi.value && !pb.pubTok) {
      if (midiGenFailed) return // already failed this session — use the panel to retry
      await genMidi({ silent: true })
      if (!hasMidi.value) { midiGenFailed = true; return } // generation failed — midiErr is set
    }
    try {
      await ensureMidi()
      if (pb.pubTok) hasMidi.value = true // the server generated/served it on demand
    } catch (e) {
      // The .mid can be missing even when hasMidi said otherwise: has_midi is a
      // fileExists check made when the song document was fetched, so any page
      // held open across a cleanup, a re-index or a delete carries a stale true
      // — and Play then reported "no MIDI for this song" for a file it was
      // perfectly able to produce. Generate once and retry.
      if (!e?.missingMidi || pb.pubTok || midiGenFailed) { midiErr.value = String(e?.message || e); return }
      await genMidi({ silent: true })
      if (!hasMidi.value) { midiGenFailed = true; return } // genMidi set midiErr
      try {
        await ensureMidi()
      } catch (e2) {
        midiErr.value = String(e2?.message || e2)
        return
      }
    }
    // the world may have moved on during the (long) synth boot: the user
    // stopped, switched source, or started something else — abandon silently
    if (epoch !== pb.playEpoch || pb.source.value !== 'midi') return
    pb.playing.value = true // show "playing" during the count-in
    // count-in only from the top of the piece — starting mid-song (or from a
    // loop region) plays straight away.
    const firstBar = pb.flatBars.value[0] ? pb.flatBars.value[0].absBar : 0
    const beginBar = pb.hasLoop.value ? pb.loopStart.value : pb.startBar.value
    pb.runCountIn(() => { if (epoch === pb.playEpoch && pb.playing.value) beginMidiPlayback() }, beginBar === firstBar)
  }
  function beginMidiPlayback() {
    // patterns loop forever, handled explicitly in midiClock (native loop proved
    // unreliable); keep the sequencer's own loop off here.
    pb.midiPlayer.setLoop(false)
    pb.lastWarpRate = 0 // force the first midiClock frame to push the warped rate
    if (midiTempo.value > 0) pb.midiPlayer.setTempo(midiTempo.value / midiBpm.value)
    pb.midiPlayer.play()
    // seek AFTER play (live seek is robust; seeking while paused then playing can
    // schedule a buffer in the past -> "start time outside valid range").
    const t = midiBarTime(pb.hasLoop.value ? pb.loopStart.value : pb.startBar.value)
    if (t > 0.05) pb.midiPlayer.seq.currentTime = t
    pb.usingMidi = true
    pb.playing.value = true
    startMidiClock()
    pb.resyncClicks()
    pb.startClicks()
    // MP3 channel overrides — anchor them on the seek TARGET, not the sequencer
    // getter (stale right after the seek above)
    pb.startOverrides(t > 0.05 ? t : 0)
    // instrument names resolve once the synth has processed the file's program
    // changes — refresh the mixer rows shortly after playback starts.
    setTimeout(refreshMidiChannels, 300)
    // Post-play watchdog: the synth can boot fine yet render NOTHING (a worklet
    // that loads but never processes audio — seen on mobile browsers). If the
    // sequencer clock hasn't moved a few seconds after play(), say so loudly
    // instead of a silent, frozen cursor. Reads the sequencer's own clock, not
    // midiCur: that one is driven by requestAnimationFrame, which the browser
    // suspends in a hidden tab while the audio keeps playing.
    const player = pb.midiPlayer
    const t0 = player.currentTime
    setTimeout(() => {
      if (pb.playing.value && pb.usingMidi && pb.midiPlayer === player && Math.abs(player.currentTime - t0) < 0.05) {
        midiErr.value = 'le synthé tourne mais ne produit rien (worklet audio muet ?) — essaie de recharger, ou reste en source Track'
      }
    }, 5000)
  }
  function startOrResumeMidi() {
    if (pb.midiPlayer && pb.usingMidi && !pb.playing.value) {
      pb.playEpoch++ // a resume also invalidates any start still in flight
      pb.midiPlayer.play(); pb.playing.value = true; startMidiClock(); pb.resyncClicks(); pb.startClicks(); pb.startOverrides(); return
    }
    startMidi()
  }
  function pauseMidi() {
    pb.midiPlayer?.pause()
    pb.playing.value = false
    stopMidiClock()
    pb.stopClicks()
    pb.stopOverrides()
    midiLevels.value = {}
  }
  function stopMidi() {
    pb.cancelCountIn()
    pb.midiPlayer?.stop()
    pb.playing.value = false
    pb.usingMidi = false
    stopMidiClock()
    pb.stopClicks()
    pb.stopOverrides()
    pb.currentBar.value = 0
    midiCur.value = 0
    midiLevels.value = {}
  }

  async function onLoadMidi(e) {
    const file = e.target.files && e.target.files[0]
    e.target.value = ''
    if (!file) return
    try {
      await uploadMidi(pb.props.songId, file)
      // drop any built player so the next play fetches the new file
      dropMidiPlayer()
      hasMidi.value = true
      pb.source.value = 'midi'
    } catch (err) { showAlert(String(err)) }
  }
  async function genMidi(opts = {}) {
    // stop playback before (re)generating: the .mid is being replaced, so the
    // user must press Play again to hear the new render.
    if (pb.usingMidi) stopMidi()
    if (pb.usingBacking) pb.stopBacking()
    midiErr.value = ''
    midiGenFailed = false // an explicit attempt clears the auto-retry guard
    midiLoading.value = true
    try {
      const gen = {}
      if (opts.engine) gen.engine = opts.engine
      if (opts.humanizer) gen.humanizer = opts.humanizer
      await generateMidi(pb.props.songId, gen)
      dropMidiPlayer()
      hasMidi.value = true
      pb.source.value = 'midi'
    } catch (err) {
      midiErr.value = String(err)
      if (!opts.silent) showAlert(String(err))
    } finally {
      midiLoading.value = false
    }
  }
  async function removeMidi() {
    stopMidi()
    dropMidiPlayer()
    try { await deleteMidi(pb.props.songId) } catch (err) { showAlert(String(err)) }
    hasMidi.value = false
    if (pb.source.value === 'midi') pb.source.value = pb.hasBacking.value ? 'track' : 'midi'
  }

  // Reset per-song MIDI state on a song swap (the engine is a singleton now). The
  // player already called dropMidiPlayer() before this, so pb.midiPlayer is null —
  // which means the midiFx watch's markMixDirty() is a no-op here (it guards on a
  // live player), so resetting the master fx can't overwrite the new song's saved
  // mix before ensureMidi() loads it.
  function resetMidiSong() {
    hasMidi.value = !!pb.props.song?.has_midi
    midiCur.value = 0
    midiDur.value = 0
    midiLoading.value = false
    midiErr.value = ''
    midiChannels.value = []
    midiLevels.value = {}
    midiTempo.value = 0
    midiBpm.value = 120
    midiMute.clear()
    midiSoloSet.clear()
    midiOrder.value = []
    Object.assign(midiFx, MIDI_FX_DEFAULTS)
    midiGenFailed = false
    midiDirty.value = false
    savedMixSnap = null
    unsavedMix = null
  }

  return {
    resetMidiSong,
    hasMidi, midiCur, midiDur, midiLoading, midiErr, midiChannels, midiLevels,
    midiTempo, midiBpm, midiFx, midiMute, midiSoloSet,
    soundfontList, soundfontSel, soundfontBusy, soundfontCatalog,
    midiBarTime, midiBarFromTime, midiFracIndex, midiTimeOfIndex, warpActive,
    applyMidiMix, refreshMidiChannels, moveMidiChannel,
    toggleMidiMute, toggleMidiSolo, midiUnmuteAll,
    setMidiVolume, setMidiReverb, setMidiChorus, setMidiBrightness, setMidiDecay,
    setMidiPan, setMidiOctave, setMidiProgram, setMidiPedal, resetMidiChannel,
    channelPresets, saveChannelPresetAs, renameChannelPreset, removeChannelPreset, applyChannelPreset,
    midiDirty, saveMidiMix,
    loadSoundfonts, switchSoundfont, loadCatalog, setChannelInstrument,
    ensureMidi, dropMidiPlayer, stopMidiClock, midiLiveSeek, applyMidiSpeedFactor,
    startMidi, startOrResumeMidi, pauseMidi, stopMidi,
    onLoadMidi, genMidi, removeMidi,
  }
}
