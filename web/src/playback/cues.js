import { ref, watch } from 'vue'
import { putMyPref, deleteMyPref } from '../api.js'

// Sound cues: single clicks the user pins on the bar grid to find their place
// (an entry, a break, a tricky off-beat). A cue is { bar, num, den }: the
// WRITTEN bar number (like annotations, so it sounds on every pass of a
// repeat) and its position as a fraction num/den of that bar. They are a
// per-user pref of the song (kind 'cues') and play over both sources, with or
// without the metronome.
export function createCues(pb) {
  const cues = ref([])
  const cuesOn = ref(localStorage.getItem('cuesOn') !== '0')
  watch(cuesOn, (v) => localStorage.setItem('cuesOn', v ? '1' : '0'))
  const cueVol = ref(Number(localStorage.getItem('cueVol') ?? -8)) // dB
  watch(cueVol, (v) => localStorage.setItem('cueVol', v))
  const cueEdit = ref(false)
  // edit grid: slots per metronome pulse (1 beat, 2 half, 4 quarter, 3 triplet)
  const cueDiv = ref(1)

  let byBar = new Map() // absBar -> [fraction 0..1)
  // Scheduling cursor: play-order position (bar index + fraction) of the last
  // cue handed to the audio clock, so a 25 ms tick never schedules one twice.
  let lastPos = -Infinity
  function index() {
    byBar = new Map()
    for (const c of cues.value) {
      if (!byBar.has(c.bar)) byBar.set(c.bar, [])
      byBar.get(c.bar).push(c.num / c.den)
    }
  }
  function resetCuesSong() {
    const saved = pb.props.song && pb.props.song.prefs && pb.props.song.prefs.cues
    const list = (saved && Array.isArray(saved.cues)) ? saved.cues : []
    cues.value = list.filter((c) => c && c.den > 0 && c.num >= 0 && c.num < c.den)
      .map((c) => ({ bar: c.bar, num: c.num, den: c.den }))
    cueEdit.value = false
    index()
    resyncCues()
  }
  resetCuesSong()

  const gcd = (a, b) => (b ? gcd(b, a % b) : a)
  const canSave = () => pb.props.songId != null && !pb.pubTok
  function save() {
    index()
    if (!canSave()) return
    const blob = { cues: cues.value }
    const song = pb.props.song
    if (song) {
      song.prefs = { ...(song.prefs || {}) }
      if (cues.value.length) song.prefs.cues = blob
      else delete song.prefs.cues
    }
    const req = cues.value.length ? putMyPref(pb.props.songId, 'cues', blob) : deleteMyPref(pb.props.songId, 'cues')
    Promise.resolve(req).catch(() => { /* kept locally; the next edit retries */ })
  }
  function toggleCue(bar, num, den) {
    const g = gcd(num, den) || 1
    const n = num / g
    const d = den / g
    const i = cues.value.findIndex((c) => c.bar === bar && c.num === n && c.den === d)
    cues.value = i >= 0 ? cues.value.filter((_, k) => k !== i) : [...cues.value, { bar, num: n, den: d }]
    save()
  }
  function clearCues() { cues.value = []; save() }

  function resyncCues() { lastPos = -Infinity } // after a seek / loop jump
  // Song-times (in the active source's own clock) of the cues falling between
  // `now` and `horizon`. Called from the shared click scheduler.
  function cuesDue(now, horizon, midi) {
    const out = []
    if (!cuesOn.value || !byBar.size) return out
    const fb = pb.flatBars.value
    if (!fb.length) return out
    let k0
    let timeOf
    if (midi) {
      if (!pb.midiBarTimes.length) return out
      k0 = Math.floor(pb.midiFracIndex(now))
      timeOf = pb.midiTimeOfBarFrac
    } else {
      k0 = Math.floor(pb.timeToIndex(now))
      timeOf = (k, f) => pb.indexToTime(k + f)
    }
    for (let k = Math.max(0, k0 - 1); k <= Math.min(fb.length - 1, k0 + 2); k++) {
      const fr = byBar.get(fb[k].absBar)
      if (!fr) continue
      for (const f of fr) {
        if (k + f <= lastPos) continue
        const t = timeOf(k, f)
        if (t >= now - 0.03 && t <= horizon) out.push({ t, pos: k + f })
      }
    }
    for (const c of out) if (c.pos > lastPos) lastPos = c.pos
    return out.map((c) => c.t)
  }

  // Manual count-in: cues pinned on the two bars drawn before the first one
  // (written bars first-2 and first-1). Returned as bar offsets from the
  // downbeat (e.g. -1.5); the count-in plays these instead of its own clicks.
  function preRoll() {
    const fb = pb.flatBars.value
    if (!fb.length) return []
    const first = fb[0].absBar
    return cues.value.filter((c) => c.bar < first && c.bar >= first - 2).map((c) => c.bar - first + c.num / c.den)
  }

  return {
    cues, cuesOn, cueVol, cueEdit, cueDiv,
    toggleCue, clearCues, resetCuesSong, resyncCues, cuesDue, preRoll,
  }
}
