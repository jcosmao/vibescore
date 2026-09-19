import { ref, watch } from 'vue'

// Metronome + count-in: the per-beat click pattern, the look-ahead click
// scheduler shared by the backing-track and MIDI sources, and the one-bar
// drum-stick count-in run before playback starts.
export function createMetronome(pb) {
  // metronome: volume + per-beat click pattern (0 off, 1 click, 2 accent)
  const metroVol = ref(Number(localStorage.getItem('metroVol') ?? -14))
  watch(metroVol, (v) => localStorage.setItem('metroVol', v))
  const clicks = ref([])
  watch(pb.beatsPerBar, () => {
    const n = pb.beatsPerBar.value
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
  // drop) plus a short noise transient for the attack edge, run through a bandpass
  // so it stays present in a dense mix without the buzzy "digital" square-wave beep.
  function scheduleClick(when, accent) {
    const ctx = pb.actx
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
    bp.connect(g).connect(pb.masterLimiter || ctx.destination)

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
    const midi = pb.source.value === 'midi' && !!pb.midiPlayer
    if (!pb.playing.value || !(pb.usingBacking || midi)) { schedTimer = null; return }
    if (pb.metronome.value && pb.actx) {
      const bpb = pb.beatsPerBar.value
      let now, rate, firstBeat
      let beatTimeOf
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
        }
      } else {
        now = pb.currentPos()
        rate = pb.curSpeed
        beatTimeOf = (b) => pb.indexToTime(b / bpb)
        firstBeat = Math.ceil(pb.timeToIndex(now) * bpb)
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
    clearTimeout(schedTimer)
    pb.ensureCtx().resume().then(() => {
      if (pb.playing.value && (pb.usingBacking || (pb.source.value === 'midi' && pb.midiPlayer))) clickScheduler()
    })
  }
  function stopClicks() { clearTimeout(schedTimer); schedTimer = null }
  function resyncClicks() { lastScheduled = -Infinity } // after a seek

  // --- count-in: one bar of drum-stick clicks at tempo before playback ------ //
  const countIn = ref(localStorage.getItem('countIn') !== '0') // default on
  watch(countIn, (v) => localStorage.setItem('countIn', v ? '1' : '0'))
  let countTimer = null
  function cancelCountIn() { if (countTimer) { clearTimeout(countTimer); countTimer = null } }
  // A closed hi-hat (highpass + bandpass noise burst, fast decay), identical on
  // every counted beat — like a real count-in — scheduled at AudioContext time `when`.
  function countStick(when) {
    const ctx = pb.actx
    const dur = 0.05
    const buf = ctx.createBuffer(1, Math.max(1, Math.floor(ctx.sampleRate * dur)), ctx.sampleRate)
    const d = buf.getChannelData(0)
    for (let i = 0; i < d.length; i++) d[i] = (Math.random() * 2 - 1) * Math.pow(1 - i / d.length, 3)
    const src = ctx.createBufferSource(); src.buffer = buf
    const hp = ctx.createBiquadFilter(); hp.type = 'highpass'; hp.frequency.value = 7000
    const bp = ctx.createBiquadFilter(); bp.type = 'bandpass'; bp.frequency.value = 10000; bp.Q.value = 0.7
    const g = ctx.createGain(); g.gain.value = 0.3
    src.connect(hp).connect(bp).connect(g).connect(pb.masterLimiter || ctx.destination)
    src.start(when); src.stop(when + dur)
  }
  // Schedules a fixed 4-click count-in at the playback tempo, then calls done()
  // on the beat after the 4th click (regardless of meter). Skips straight to
  // done() when disabled, or when `atStart` is false — the count-in only makes
  // sense from the top of the piece, not when starting mid-song.
  function runCountIn(done, atStart = true) {
    cancelCountIn()
    if (!countIn.value || !atStart) { done(); return }
    pb.ensureCtx()
    const go = () => {
      const spb = 60 / Math.max(20, Math.round(pb.tempo.value) || 90)
      const t0 = pb.actx.currentTime + 0.12
      const total = 4
      for (let k = 0; k < total; k++) countStick(t0 + k * spb)
      // The downbeat is the beat AFTER the 4th click — playback must sound there.
      const downbeat = t0 + total * spb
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
