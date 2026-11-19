import { computed, ref, watch } from 'vue'
import { parseSig, sigPulses } from './utils.js'

// Metronome + count-in: the per-beat click pattern, the look-ahead click
// scheduler shared by the backing-track and MIDI sources, and the count-in run
// before playback starts (one bar of drum sticks, or the user's pre-roll cues).
export function createMetronome(pb) {
  // metronome: volume + per-beat click pattern (0 off, 1 click, 2 accent)
  const metroVol = ref(Number(localStorage.getItem('metroVol') ?? -14))
  watch(metroVol, (v) => localStorage.setItem('metroVol', v))
  // the pattern covers the reference meter's pulses; bars in another meter
  // click their own pulses with the default accent-then-click pattern.
  const refPulses = computed(() => sigPulses(pb.refSig.value))
  const clicks = ref([])
  watch(refPulses, () => {
    const n = refPulses.value
    const cur = clicks.value
    clicks.value = Array.from({ length: n }, (_, i) => (cur[i] != null ? cur[i] : i === 0 ? 2 : 1))
  }, { immediate: true })
  function cycleClick(i) {
    const next = [...clicks.value]
    next[i] = (next[i] + 1) % 3
    clicks.value = next
  }

  // metronome layered over the backing track, scheduled on the SAME AudioContext
  // clock as the stems with look-ahead (rAF would be too jittery).
  let schedTimer = null
  let lastScheduled = -Infinity // highest beat index already scheduled
  // Woodblock-style click: a pitched "tock" (triangle partials with a fast pitch
  // drop) plus a highpassed noise snap for the attack edge. It taps the chain
  // AFTER the limiter (straight into the soft-clip ceiling): through the limiter
  // a louder click only made it duck the whole bus, click included, so the
  // volume knob never got it above the music.
  // `cue` = a user sound cue (playback/cues.js): same click, pitched well above
  // the metronome so the two read apart, at its own volume.
  function scheduleClick(when, accent, cue = false) {
    const ctx = pb.actx
    const out = pb.safetyClip || ctx.destination
    const base = cue ? 1900 : accent ? 1200 : 900 // body pitch; downbeat a touch higher
    const vol = cue ? Math.pow(10, (pb.cueVol.value ?? -8) / 20)
      : Math.pow(10, (metroVol.value ?? -14) / 20) * (accent ? 1 : 0.7)

    // body: bandpassed pitched tock
    const g = ctx.createGain()
    g.gain.setValueAtTime(0.0001, when)
    g.gain.exponentialRampToValueAtTime(vol, when + 0.001)
    g.gain.exponentialRampToValueAtTime(0.0001, when + (accent ? 0.07 : 0.05))
    const bp = ctx.createBiquadFilter()
    bp.type = 'bandpass'
    bp.frequency.value = base * 1.8
    bp.Q.value = 0.8
    bp.connect(g).connect(out)
    for (const mult of [1, 2]) {
      const o = ctx.createOscillator()
      o.type = 'triangle'
      o.frequency.setValueAtTime(base * mult * 1.5, when)
      o.frequency.exponentialRampToValueAtTime(base * mult, when + 0.01)
      o.connect(bp)
      o.start(when)
      o.stop(when + 0.1)
    }

    // snap: very short highpassed noise burst, louder than the body
    const dur = 0.02
    const nb = ctx.createBuffer(1, Math.max(1, Math.floor(ctx.sampleRate * dur)), ctx.sampleRate)
    const nd = nb.getChannelData(0)
    for (let i = 0; i < nd.length; i++) nd[i] = (Math.random() * 2 - 1) * Math.pow(1 - i / nd.length, 6)
    const noise = ctx.createBufferSource()
    noise.buffer = nb
    const hp = ctx.createBiquadFilter()
    hp.type = 'highpass'
    hp.frequency.value = 2500
    const ng = ctx.createGain()
    ng.gain.value = vol * 1.5
    noise.connect(hp).connect(ng).connect(out)
    noise.start(when)
    noise.stop(when + dur)
  }
  // Shared metronome scheduler for backing-track AND MIDI sources: schedules each
  // upcoming beat at its exact AudioContext time (same approach the synth uses via
  // Tone). Per-source: position + beat<->time mapping + playback-rate scaling.
  function clickScheduler() {
    const midi = pb.source.value === 'midi' && !!pb.midiPlayer
    if (!pb.playing.value || !(pb.usingBacking || midi)) { schedTimer = null; return }
    if (pb.actx) {
      // sound cues: independent of the metronome toggle
      const now = midi ? pb.midiPlayer.currentTime : pb.currentPos()
      const rate = !midi ? pb.curSpeed
        : (pb.warpActive() && pb.lastWarpRate > 0) ? pb.lastWarpRate
          : pb.midiTempo.value > 0 ? pb.midiTempo.value / pb.midiBpm.value : 1
      for (const t of pb.cuesDue(now, now + 0.15, midi)) {
        scheduleClick(pb.actx.currentTime + Math.max(0, (t - now) / rate), false, true)
      }
    }
    if (pb.metronome.value && pb.actx) {
      const grid = pb.pulseGrid.value
      const P = refPulses.value
      let now, rate, firstBeat
      let beatTimeOf
      let fromGrid = true
      if (midi) {
        now = pb.midiPlayer.currentTime
        // with the tempo-map warp active the sequencer runs at the warped rate,
        // not the plain knob factor — use the live rate so clicks stay on beat.
        rate = (pb.warpActive() && pb.lastWarpRate > 0) ? pb.lastWarpRate
          : pb.midiTempo.value > 0 ? pb.midiTempo.value / pb.midiBpm.value : 1
        // beat times come from the MIDI tick map (same as the bars) so clicks
        // align with the actual music, not a constant-tempo guess.
        const bt = pb.midiBeatTimes
        if (bt.length) {
          beatTimeOf = (b) => (b >= 0 && b < bt.length ? bt[b] : Infinity)
          firstBeat = 0
          while (firstBeat < bt.length && bt[firstBeat] < now - 0.03) firstBeat++
        } else {
          const spb = 60 / pb.midiBpm.value
          beatTimeOf = (b) => b * spb
          firstBeat = Math.floor(now / spb)
          fromGrid = false
        }
      } else {
        now = pb.currentPos()
        rate = pb.curSpeed
        // negative pulses = audio intro before bar 1, clicked in the reference meter
        beatTimeOf = (b) => (b < 0 ? pb.indexToTime(b / P) : b < grid.length ? pb.indexToTime(grid[b].pos) : Infinity)
        const ix = pb.timeToIndex(now)
        if (ix < 0) firstBeat = Math.ceil(ix * P)
        else {
          firstBeat = 0
          while (firstBeat < grid.length && grid[firstBeat].pos < ix) firstBeat++
        }
      }
      const horizon = now + 0.15
      // derive the beat range from the *current* position each tick (so seeks /
      // pauses never leave a stale counter), skipping beats already scheduled.
      let beat = Math.max(firstBeat, lastScheduled + 1)
      for (let guard = 0; guard < 64; guard++) {
        const beatTime = beatTimeOf(beat)
        if (!(beatTime <= horizon)) break // also breaks on NaN
        if (beatTime >= now - 0.03) {
          // place in its own bar, so the accent resets on every downbeat
          const { i, ref: inRef } = (fromGrid && grid[beat]) || { i: ((beat % P) + P) % P, ref: true }
          const mode = inRef && clicks.value[i] != null ? clicks.value[i] : i === 0 ? 2 : 1
          if (mode > 0) scheduleClick(pb.actx.currentTime + Math.max(0, (beatTime - now) / rate), mode === 2)
        }
        lastScheduled = beat
        beat++
      }
    }
    schedTimer = setTimeout(clickScheduler, 25)
  }
  function startClicks() {
    lastScheduled = -Infinity
    pb.resyncCues()
    clearTimeout(schedTimer)
    pb.ensureCtx().resume().then(() => {
      if (pb.playing.value && (pb.usingBacking || (pb.source.value === 'midi' && pb.midiPlayer))) clickScheduler()
    })
  }
  function stopClicks() { clearTimeout(schedTimer); schedTimer = null }
  function resyncClicks() { lastScheduled = -Infinity; pb.resyncCues() } // after a seek

  // --- count-in: one bar of drum-stick clicks at tempo before playback ------ //
  const countIn = ref(localStorage.getItem('countIn') !== '0') // default on
  watch(countIn, (v) => localStorage.setItem('countIn', v ? '1' : '0'))
  let countTimer = null
  function cancelCountIn() { if (countTimer) { clearTimeout(countTimer); countTimer = null } }
  // A short hand-clap (filtered noise burst with a fast decay), identical on every
  // counted beat — like a real count-in — scheduled at AudioContext time `when`.
  function countStick(when) {
    const ctx = pb.actx
    const dur = 0.06
    const buf = ctx.createBuffer(1, Math.max(1, Math.floor(ctx.sampleRate * dur)), ctx.sampleRate)
    const d = buf.getChannelData(0)
    for (let i = 0; i < d.length; i++) d[i] = (Math.random() * 2 - 1) * Math.pow(1 - i / d.length, 2)
    const src = ctx.createBufferSource(); src.buffer = buf
    const bp = ctx.createBiquadFilter(); bp.type = 'bandpass'; bp.frequency.value = 1500; bp.Q.value = 1.0
    const g = ctx.createGain(); g.gain.value = 0.3 // softer than before
    src.connect(bp).connect(g).connect(pb.masterLimiter || ctx.destination)
    src.start(when); src.stop(when + dur)
  }
  // Schedules one bar of the reference meter's pulses (3 in 3/4, 2 in 6/8) at
  // the playback tempo, then calls done() on the pulse after the last click.
  // When cues sit on the two pre-roll bars (cues.js preRoll), those play
  // instead, over as many bars (1 or 2) as the earliest one needs.
  // Skips straight to done() when disabled, or when `atStart` is false — the
  // count-in only makes sense from the top of the piece, not when starting
  // mid-song.
  function runCountIn(done, atStart = true) {
    cancelCountIn()
    if (!countIn.value || !atStart) { done(); return }
    pb.ensureCtx()
    const go = () => {
      const [num, den] = parseSig(pb.refSig.value)
      const total = refPulses.value
      // tempo counts quarters for a bare MIDI file, but the meter's own unit
      // when a sync map sets it (avgBpm sums each bar's numerator).
      const unit = pb.hasBacking.value ? 1 : 4 / den
      const spb = (60 / Math.max(20, Math.round(pb.tempo.value) || 90)) * unit * (num / total)
      const t0 = pb.actx.currentTime + 0.12
      const pre = pb.preRoll()
      const bars = pre.length ? Math.ceil(-Math.min(...pre)) : 1
      // The downbeat is the pulse AFTER the last click — playback must sound there.
      const downbeat = t0 + bars * total * spb
      if (pre.length) for (const p of pre) scheduleClick(downbeat + p * total * spb, false, true)
      else for (let k = 0; k < total; k++) countStick(t0 + k * spb)
      // Fire done() a hair EARLY so each engine's own start latency lands the
      // first note ON the downbeat, not a gap after it: backing pins its buffer
      // to `downbeat` exactly (sample-accurate); the synth can't be scheduled, so
      // the lead (~output latency) absorbs its play()→sound delay.
      const lead = Math.min(0.12, (pb.actx.outputLatency || pb.actx.baseLatency || 0.05) + 0.01)
      const ms = Math.max(0, (downbeat - lead - pb.actx.currentTime) * 1000)
      countTimer = setTimeout(() => { countTimer = null; done(downbeat) }, ms)
    }
    pb.actx.resume().then(go, go)
  }

  return {
    metroVol, clicks, cycleClick,
    startClicks, stopClicks, resyncClicks,
    countIn, cancelCountIn, runCountIn,
  }
}
