import { computed, reactive, ref } from 'vue'
import { parseSig, sigPulses, SECTION_PALETTE } from './utils.js'
import { coarsePointer } from '../device.js'

// The song's bar grid and its mapping to the backing-audio timeline: play-order
// bars (flatBars), the sync map (offset / trackBpm / section markers) with the
// audio-time <-> bar-index conversions, the shared loop region, and the section
// marks drawn on the transport seek bar.
export function createTimeline(pb) {
  // reference meter: the most frequent bar signature (ties -> the earliest; empty
  // = 4/4). Not bar 1, which is often a pickup or an intro in another meter, and
  // not meta.time_signatures[0], a sorted set. Read `view` (not flatBars, which
  // is declared later) to avoid a TDZ on the immediate clicks watch in the
  // metronome module.
  const refSig = computed(() => {
    const cnt = new Map()
    for (const sec of pb.view.value.sections || []) {
      for (const b of sec.bars || []) cnt.set(b.sig || '4/4', (cnt.get(b.sig || '4/4') || 0) + 1)
    }
    let best = '4/4'
    let n = 0
    for (const [s, c] of cnt) if (c > n) { best = s; n = c }
    return best
  })
  const beatsPerBar = computed(() => parseSig(refSig.value)[0])

  // Bars in play order with the effective (carried) chord per bar.
  const flatBars = computed(() => {
    const out = []
    for (const sec of pb.view.value.sections || []) {
      let last = null
      let lastV = null
      const bars = sec.bars || []
      for (let bi = 0; bi < bars.length; bi++) {
        const ch = bars[bi].chords || []
        const tv = bars[bi].track_voicings
        const vc = (tv && tv.length === ch.length) ? tv : ch.map(() => null)
        if (ch.length) { last = ch[ch.length - 1]; lastV = vc[vc.length - 1] }
        // Carry the full chord list so the synth can play each change in the bar;
        // an empty bar sustains the last chord (and its tab voicing).
        out.push({
          absBar: sec.start_bar + bi,
          // section name on the section's first bar (Intro/Verse/Chorus/Solo…) so
          // the tab / grid can tag structure boundaries.
          section: bi === 0 ? (sec.name || '') : '',
          chord: ch.length ? ch[0] : last,
          chords: ch.length ? ch : (last ? [last] : []),
          // per-occurrence tab voicings, parallel to chords (nil = fall back)
          voicings: ch.length ? vc : (last ? [lastV] : []),
          durs: bars[bi].durs || [], // per-chord beat durations (for onset placement)
          sig: bars[bi].sig || '', // per-bar time signature ("" = 4/4)
        })
      }
    }
    return out
  })
  function idxOfBar(absBar) { return flatBars.value.findIndex((b) => b.absBar === absBar) }

  // metronome pulses in play order: bar index + fraction, pulse-in-bar, and
  // whether the bar is in the reference meter (so the click pattern applies).
  const pulseGrid = computed(() => {
    const out = []
    flatBars.value.forEach((b, k) => {
      const sig = b.sig || '4/4'
      const p = sigPulses(sig)
      for (let i = 0; i < p; i++) out.push({ pos: k + i / p, i, ref: sig === refSig.value })
    })
    return out
  })

  // Keep the playing bar's section (verse/chorus/...) as high on screen as
  // possible, so the rest of the grid/lyrics is visible ahead (fired every bar
  // by the playback clock). `:not(.syl)` skips the tab lyric syllables, which
  // also carry data-bar: in tab mode this then matches nothing, so TabView owns
  // its own (per-line)
  // scrolling — otherwise the two fought and the page bounced up/down every bar.
  // Scoped to `.sheet-current` (set by SongSheet only when it IS the player's
  // current song): with background playback, the viewed sheet may be a DIFFERENT
  // song, and the playing song's bar numbers must not scroll that grid.
  function scrollToBar(absBar) {
    const el = document.querySelector(`.sheet-current [data-bar="${absBar}"]:not(.syl)`)
    if (!el) return
    const r = el.getBoundingClientRect()
    const bar = document.querySelector('.transport')
    const header = document.querySelector('.app-header')
    const top = (header ? header.getBoundingClientRect().bottom : 0) + 8
    const limit = (bar ? bar.getBoundingClientRect().top : window.innerHeight) - 8
    // section heading at the top of the visible band (below the sticky header,
    // above the fixed transport); a section taller than the band falls back to
    // the bar's own line at the top once the bar would drop out of view
    const sec = el.closest('.section')
    const secTop = sec ? sec.getBoundingClientRect().top : r.top
    let delta = secTop - top
    if (r.bottom - delta > limit) delta = r.top - top
    // already there (a few px of slack): don't touch the scroll, re-issuing a
    // smooth scroll every bar made the page rock up and down on phones
    if (Math.abs(delta) < 4) return
    // Instant on a phone. A smooth scroll animates for a few hundred ms, and
    // repainting a long sheet for that long lands right on the bar change —
    // where the CPU is already busy starting the next chord's voices, and where
    // the stutter was worst. One repaint instead of a run of them.
    window.scrollTo({
      top: Math.max(0, window.scrollY + delta),
      behavior: coarsePointer ? 'auto' : 'smooth',
    })
  }

  // Loop region (shared across synth/track/midi). loopStart/loopEnd are absBars,
  // inclusive; the loop runs from the start of loopStart to the start of the bar
  // AFTER loopEnd. In-memory only (a practice tool, not persisted).
  const loopEnabled = ref(false)
  const loopStart = ref(0)
  const loopEnd = ref(0)
  const hasLoop = computed(() => loopEnabled.value && loopEnd.value >= loopStart.value)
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

  const trackBpm = ref(120)     // backing-track tempo (metronome + time↔bar mapping)
  const offset = ref(0) // seconds where bar 1 starts in the audio
  const markers = reactive({}) // absBar -> time(s)
  // explicit playback-entry point (raw audio seconds), decoupled from the bar
  // grid: null = the grid's own bar-1 time (offset + markers[bar1] if any).
  const start = ref(null)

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

  // Audio time the sync map says the song ENDS at: the marker keyed one past the
  // last bar (the sync editor's END line). null when the map has no END line, in
  // which case the audio's own duration is the end. Backing playback stops here
  // rather than at the end of the file — past this point the grid has no bars,
  // so the playhead would sweep the last bar over and over.
  function endMarkerTime() {
    const fb = flatBars.value
    if (!fb.length) return null
    return markers[fb[fb.length - 1].absBar + 1] != null ? indexToTime(fb.length) : null
  }

  // mark a section's start at the current playback time
  function markSection(absBar) {
    markers[absBar] = +pb.currentPos().toFixed(2)
  }
  function clearMarker(absBar) { delete markers[absBar] }
  // set a marker by hand (original-timeline seconds); negative/NaN clears it
  function setMarker(absBar, t) {
    if (t == null || !isFinite(t) || t < 0) { delete markers[absBar]; return }
    markers[absBar] = +t.toFixed(2)
  }
  // set/clear the explicit start point (raw audio seconds); negative/NaN clears it
  function setStart(t) {
    if (t == null || !isFinite(t) || t < 0) { start.value = null; return }
    start.value = +t.toFixed(2)
  }
  function clearStart() { start.value = null }
  // theoretical time of a bar from the tempo, with bar 1 at 0s
  function theoTime(absBar) {
    const i = idxOfBar(absBar)
    return i < 0 ? 0 : i * (60 / trackBpm.value) * beatsPerBar.value
  }

  // --- section marks on the transport timeline -------------------------------
  // One colored label per section for the seek bar / tab strip: name, start
  // bar, start time on the CURRENT source's timeline, and a stable color per
  // section name (same name = same color).
  const sectionColors = computed(() => {
    const m = {}
    let i = 0
    for (const sec of pb.view.value.sections || []) {
      const nm = sec.name || ('#' + sec.start_bar)
      if (!(nm in m)) m[nm] = SECTION_PALETTE[i++ % SECTION_PALETTE.length]
    }
    return m
  })
  // time (s) of a play-order bar index on the current source timeline
  function timeOfIdx(i) {
    if (pb.source.value === 'midi') {
      return pb.midiBarTimes[i] != null ? pb.midiBarTimes[i] : pb.midiDur.value
    }
    return Math.max(0, indexToTime(i))
  }
  const sectionMarks = computed(() => {
    if (!(pb.songDur.value > 0)) return []
    const out = []
    for (const sec of pb.view.value.sections || []) {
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
    if (!hasLoop.value || !(pb.songDur.value > 0)) return null
    const a = idxOfBar(loopStart.value)
    const b = idxOfBar(loopEnd.value)
    if (a < 0 || b < 0) return null
    return { a: timeOfIdx(a), b: timeOfIdx(b + 1) }
  })
  // set the loop from a time range dragged on the seek bar (source timeline)
  function loopFromRange(tA, tB) {
    const barOf = (t) => (pb.source.value === 'midi' ? pb.midiBarFromTime(t) : (() => {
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

  // Average tempo (bpm) the sync map actually implies at speed 1: total beats
  // over the whole song divided by its real duration on the audio timeline. With
  // section markers the per-segment tempo varies, so this weighted average is the
  // song's true tempo — not `trackBpm`, which is only the base bar length used
  // BETWEEN anchors. 0 until the grid has bars. offset cancels (it shifts both
  // ends equally), so the value is offset-independent.
  const avgBpm = computed(() => {
    const fb = flatBars.value
    if (!fb.length) return 0
    const dur = indexToTime(fb.length) - indexToTime(0)
    if (!(dur > 0)) return 0
    let beats = 0
    for (const b of fb) beats += parseSig(b.sig || '4/4')[0]
    return beats * 60 / dur
  })

  return {
    refSig, beatsPerBar, flatBars, pulseGrid, idxOfBar, scrollToBar,
    loopEnabled, loopStart, loopEnd, hasLoop, setLoopRegion, clearLoop, toggleLoop,
    trackBpm, offset, markers, barDur, timeToIndex, indexToTime, avgBpm, endMarkerTime,
    markSection, clearMarker, setMarker, theoTime,
    start, setStart, clearStart,
    sectionColors, sectionMarks, loopRange, loopFromRange, loopFromBars,
  }
}
