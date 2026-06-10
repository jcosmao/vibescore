import { computed, reactive, ref, watch, onMounted, onUnmounted } from 'vue'
import { createPlayer, previewSynth } from './playback.js'
import { guess } from 'web-audio-beat-detector'
import { uploadBacking, deleteBacking, setBackingSync, backingAudioUrl } from './api.js'

// usePlayback owns the whole playback subsystem of the song sheet: the synth
// engine, the real backing-track player, the metronome, transport state and
// keyboard navigation. It is intentionally split out of SongSheet.vue so the
// component itself only orchestrates rendering.
//
// `view` is the (transposed) song computed, `meta` its metadata computed. The
// returned refs/functions are destructured in SongSheet's <script setup> so the
// template binds them exactly as before.
export function usePlayback({ props, view, meta, emit }) {
  // Two independent sources: the synth (generated bass, uses `bpm`) or the
  // backing track (real audio, uses `trackBpm` for the mapping/metronome). The
  // metronome is independent of both and can play over either.
  const playing = ref(false)
  const source = ref('synth')   // 'synth' | 'track'
  const bpm = ref(90)           // synth-mode tempo
  const trackBpm = ref(120)     // backing-track tempo (metronome + time↔bar mapping)
  const metronome = ref(true)
  const autoscroll = ref(true)
  const startBar = ref(0)
  const currentBar = ref(0)
  const metroOpen = ref(false)
  let player = null

  // live-tunable synth params (persisted as one JSON blob)
  const synthOpen = ref(false)
  const SYNTH_DEFAULTS = {
    engine: 'Synth', wave: 'triangle', octave: 2, volume: -10, wet: 0.4,
    cutoff: 400, filterQ: 1, detune: 0, portamento: 0,
    harmonicity: 1, modIndex: 5,
    attack: 0.04, decay: 0.2, sustain: 0.7, release: 0.6,
  }
  const synth = reactive({ ...SYNTH_DEFAULTS, ...readSynth() })
  function readSynth() {
    try { return JSON.parse(localStorage.getItem('synth') || '{}') } catch { return {} }
  }
  watch(synth, () => localStorage.setItem('synth', JSON.stringify(synth)), { deep: true })

  const BUILTIN_PRESETS = {
    Piano: { engine: 'Synth', wave: 'triangle', octave: 4, attack: 0.005, decay: 1.2, sustain: 0.0, release: 0.5, cutoff: 1800, filterQ: 1, wet: 0.3, volume: -8 },
    Bass: { engine: 'Synth', wave: 'triangle', octave: 2, attack: 0.04, decay: 0.2, sustain: 0.7, release: 0.6, cutoff: 400, filterQ: 1, wet: 0.4, volume: -10 },
    Pad: { engine: 'Synth', wave: 'sawtooth', octave: 3, attack: 0.6, decay: 0.4, sustain: 0.8, release: 1.5, cutoff: 900, filterQ: 1, wet: 0.7, volume: -14 },
    EPiano: { engine: 'FM', wave: 'sine', octave: 4, harmonicity: 3, modIndex: 8, attack: 0.005, decay: 1.0, sustain: 0.1, release: 0.6, cutoff: 2500, filterQ: 1, wet: 0.35, volume: -10 },
  }
  // user-saved presets (persisted)
  const userPresets = reactive(readUserPresets())
  function readUserPresets() {
    try { return JSON.parse(localStorage.getItem('synthPresets') || '{}') } catch { return {} }
  }
  watch(userPresets, () => localStorage.setItem('synthPresets', JSON.stringify(userPresets)), { deep: true })

  function applyPreset(name) {
    const p = BUILTIN_PRESETS[name] || userPresets[name]
    if (p) Object.assign(synth, p)
  }
  function savePreset() {
    const name = prompt('Preset name?')
    if (!name) return
    userPresets[name] = { ...synth }
  }
  function deletePreset(name) { delete userPresets[name] }
  function testSynth() { previewSynth({ ...synth }) }

  const beatsPerBar = computed(() => {
    const ts = (meta.value.time_signatures || [])[0] || '4/4'
    const n = parseInt(ts, 10)
    return n > 0 ? n : 4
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
          chord: ch.length ? ch[0] : last,
          chords: ch.length ? ch : (last ? [last] : []),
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

  // --- backing track (real audio synced to the bar grid) ---
  const hasBacking = computed(() => !!props.song.backing)
  const trackOpen = ref(false)
  const audioEl = ref(null)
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

  // load saved sync (offset, trackBpm, markers)
  {
    const s = props.song.backing_sync
    if (s) {
      const syncData = typeof s === 'string' ? JSON.parse(s) : s
      if (typeof syncData.offset === 'number') offset.value = syncData.offset
      if (typeof syncData.bpm === 'number') trackBpm.value = syncData.bpm
      for (const m of syncData.markers || []) markers[m.bar] = m.time
    }
  }
  // default to the backing track when one exists, else the synth (which is also
  // the fallback if a track is later removed). Sync the metronome the same way
  // watch(source) does, since that watcher isn't registered yet on first run.
  watch(hasBacking, (h) => {
    source.value = h ? 'track' : 'synth'
    metronome.value = source.value === 'synth'
  }, { immediate: true })
  // fully stop any playback (used when switching source so a paused engine can't
  // resume on the wrong source)
  function fullStop() {
    if (usingBacking) stopBacking()
    if (player) { player.stop(); player = null }
    playing.value = false
  }
  watch(source, (s) => { fullStop(); metronome.value = s === 'synth' })

  const barDur = () => (60 / trackBpm.value) * beatsPerBar.value
  // Raw anchors (no offset): bar 1 at 0 by tempo, plus each section marker pinning
  // its bar to a tapped time. `offset` is then a GLOBAL shift applied on top, so it
  // always moves the whole grid — with or without markers.
  function rawAnchors() {
    const a = []
    const hasBar0 = Object.keys(markers).some((b) => idxOfBar(Number(b)) === 0)
    if (!hasBar0) a.push({ time: 0, idx: 0 })
    for (const bar of Object.keys(markers)) {
      const i = idxOfBar(Number(bar))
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

  // metronome layered over the backing track, scheduled on the audio clock with
  // look-ahead (rAF would be too jittery). clickCtx is the WebAudio clock.
  let clickCtx = null
  let schedTimer = null
  let lastScheduled = -Infinity // highest beat index already scheduled
  function scheduleClick(when, accent) {
    const o = clickCtx.createOscillator()
    const g = clickCtx.createGain()
    o.type = 'square'
    o.frequency.value = accent ? 1568 : 880
    const vol = Math.pow(10, (metroVol.value || -14) / 20) * (accent ? 1 : 0.6)
    g.gain.setValueAtTime(vol, when)
    g.gain.exponentialRampToValueAtTime(0.0001, when + 0.05)
    o.connect(g).connect(clickCtx.destination)
    o.start(when)
    o.stop(when + 0.06)
  }
  function clickScheduler() {
    if (!playing.value || !usingBacking) { schedTimer = null; return }
    const audio = audioEl.value
    if (metronome.value && audio && !audio.paused) {
      const bpb = beatsPerBar.value
      const now = audio.currentTime
      const horizon = now + 0.15
      // derive the beat range from the *current* audio time each tick (so seeks /
      // pauses never leave a stale counter), skipping beats already scheduled.
      let beat = Math.max(Math.ceil(timeToIndex(now) * bpb), lastScheduled + 1)
      for (let guard = 0; guard < 64; guard++) {
        const beatTime = indexToTime(beat / bpb)
        if (!(beatTime <= horizon)) break // also breaks on NaN
        if (beatTime >= now - 0.03) {
          const bib = ((beat % bpb) + bpb) % bpb
          const mode = clicks.value[bib] != null ? clicks.value[bib] : bib === 0 ? 2 : 1
          if (mode > 0) scheduleClick(clickCtx.currentTime + Math.max(0, beatTime - now), mode === 2)
        }
        lastScheduled = beat
        beat++
      }
    }
    schedTimer = setTimeout(clickScheduler, 25)
  }
  function startClicks() {
    if (!clickCtx) clickCtx = new (window.AudioContext || window.webkitAudioContext)()
    lastScheduled = -Infinity
    clearTimeout(schedTimer)
    clickCtx.resume().then(() => { if (playing.value && usingBacking) clickScheduler() })
  }
  function stopClicks() { clearTimeout(schedTimer); schedTimer = null }
  function resyncClicks() { lastScheduled = -Infinity } // after a seek

  function startBacking() {
    if (player) { player.stop(); player = null }
    const audio = audioEl.value
    if (!audio) return
    if (startBar.value) audio.currentTime = Math.max(0, indexToTime(Math.max(0, idxOfBar(startBar.value))))
    audio.play()
    playing.value = true
    usingBacking = true
    startClicks()
    loopBacking()
  }
  function loopBacking() {
    if (!playing.value) return
    const audio = audioEl.value
    const idxF = timeToIndex(audio.currentTime)
    posIdxF.value = idxF
    posAudio.value = audio.currentTime
    // floor (not round) so a bar lights up exactly on its downbeat — in sync with
    // the metronome's accented click — and stays lit until the next bar starts.
    const idx = Math.floor(idxF + 1e-3)
    const fb = flatBars.value
    if (idx >= 0 && idx < fb.length) {
      const ab = fb[idx].absBar
      if (ab !== currentBar.value) {
        currentBar.value = ab
        if (autoscroll.value) scrollToBar(ab)
      }
    }
    raf = requestAnimationFrame(loopBacking)
  }
  function stopBacking() {
    const audio = audioEl.value
    if (audio) audio.pause()
    playing.value = false
    usingBacking = false
    if (raf) cancelAnimationFrame(raf)
    stopClicks()
    currentBar.value = 0
  }

  // mark a section's start at the current audio time
  function markSection(absBar) {
    const audio = audioEl.value
    markers[absBar] = audio ? +audio.currentTime.toFixed(2) : 0
  }
  function clearMarker(absBar) { delete markers[absBar] }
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
  // align the whole grid by tempo using this tapped point, then drop the marker
  function offsetFromMarker(absBar) {
    const m = markers[absBar]
    if (m == null) return
    offset.value = +(theoTime(absBar) - m).toFixed(2)
    delete markers[absBar]
  }

  // persist sync (debounced)
  let syncTimer = null
  watch([offset, trackBpm, () => ({ ...markers })], () => {
    if (!hasBacking.value || props.songId == null) return
    clearTimeout(syncTimer)
    syncTimer = setTimeout(() => {
      const data = {
        offset: offset.value,
        bpm: trackBpm.value,
        markers: Object.keys(markers).map((b) => ({ bar: Number(b), time: markers[b] })),
      }
      setBackingSync(props.songId, data).catch(() => {})
    }, 600)
  })

  async function onLoadTrack(e) {
    const file = e.target.files && e.target.files[0]
    if (!file) return
    try {
      await uploadBacking(props.songId, file)
      emit('changed') // reload to pick up the backing url
    } catch (err) { alert(String(err)) }
  }
  async function removeTrack() {
    try { await deleteBacking(props.songId); emit('changed') } catch (err) { alert(String(err)) }
  }
  async function detectTempo() {
    try {
      const res = await fetch(backingAudioUrl(props.songId))
      const buf = await res.arrayBuffer()
      const ctx = new (window.AudioContext || window.webkitAudioContext)()
      const audioBuf = await ctx.decodeAudioData(buf)
      const t = await guess(audioBuf)
      ctx.close()
      if (t && t.bpm) trackBpm.value = Math.round(t.bpm)
    } catch (err) { alert('Tempo detection failed: ' + err) }
  }

  function startSynth() {
    if (usingBacking) stopBacking()
    let bars = flatBars.value
    if (!bars.length) return
    const from = bars.findIndex((b) => b.absBar === startBar.value)
    if (from > 0) bars = bars.slice(from)
    playing.value = true
    usingBacking = false
    player = createPlayer({
      bpm: () => bpm.value,
      beatsPerBar: beatsPerBar.value,
      bars,
      opts: () => ({
        metronome: metronome.value, bass: true,
        metroVol: metroVol.value, clicks: clicks.value,
        ...synth,
      }),
      onBar: (absBar) => { currentBar.value = absBar; if (autoscroll.value) scrollToBar(absBar) },
      onStop: () => { playing.value = false; player = null; currentBar.value = 0 },
    })
  }

  function togglePlay() {
    if (playing.value) { pausePlayback(); return }
    // resume if already engaged, else start fresh
    if (usingBacking) {
      const a = audioEl.value
      if (a) { a.play(); playing.value = true; startClicks(); loopBacking() }
    } else if (player) {
      player.resume(); playing.value = true
    } else if (source.value === 'track' && hasBacking.value) {
      startBacking()
    } else {
      startSynth()
    }
  }
  function pausePlayback() {
    playing.value = false
    if (usingBacking) { audioEl.value?.pause(); if (raf) cancelAnimationFrame(raf); stopClicks() }
    else player?.pause()
  }

  function onBarClick(absBar) {
    startBar.value = absBar
    currentBar.value = absBar
    if (source.value === 'track' && hasBacking.value && audioEl.value) {
      // jump the audio to that bar (keeps playing if it was)
      audioEl.value.currentTime = Math.max(0, indexToTime(Math.max(0, idxOfBar(absBar))))
      resyncClicks()
    } else {
      // synth mode: drop the current/paused engine so the next start is fresh from
      // the clicked bar. If it was playing, restart now (deferred so the shared
      // Tone.Transport settles); if paused, the next Play will start from here.
      const wasPlaying = playing.value && !usingBacking
      if (player) { player.stop(); player = null }
      if (wasPlaying) {
        playing.value = true
        setTimeout(() => { if (playing.value) startSynth() }, 40)
      }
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
    if (el && /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName)) return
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
    window.addEventListener('keydown', onKey)
  })
  onUnmounted(() => {
    player?.stop()
    if (raf) cancelAnimationFrame(raf)
    stopClicks()
    window.removeEventListener('keydown', onKey)
  })

  return {
    // transport state
    playing, source, bpm, trackBpm, metronome, autoscroll, startBar, currentBar,
    // panel toggles
    metroOpen, synthOpen, trackOpen,
    // synth
    synth, userPresets, applyPreset, savePreset, deletePreset, testSynth,
    // metronome
    metroVol, clicks, cycleClick,
    // backing track
    hasBacking, audioEl, offset, posText, markers,
    detectTempo, onLoadTrack, removeTrack, markSection, clearMarker,
    offsetFromMarker, theoTime, fmtTime, stopBacking, resyncClicks,
    // transport actions
    togglePlay, onBarClick,
  }
}
