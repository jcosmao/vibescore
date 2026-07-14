<script setup>
import { computed, reactive, ref, watch, nextTick, onMounted, onUnmounted } from 'vue'
import ChordDiagram from './ChordDiagram.vue'
import SongNote from './SongNote.vue'
import VideoPanel from './VideoPanel.vue'
import Knob from './Knob.vue'
import TabView from './TabView.vue'
import SyncEditor from './SyncEditor.vue'
import WaveSeek from './WaveSeek.vue'
import { chordDegree, degreeRank, degreeColorIndex, diatonicChords, chordIsMinor } from '../music.js'
import { chordShape, transposeSong } from '../chordlib.js'
import { usePlayback } from '../usePlayback.js'
import { auth } from '../auth.js'
import {
  putAnnotation, deleteAnnotation, putChordOverride, deleteChordOverride, fetchTab, getPublicTab,
} from '../api.js'

// Renders the converted song JSON like reference/viewer.html: a chord-diagram
// strip, then one row per section (bar-chord grid aligned with its lyrics).
// Playback (synth/backing/metronome) lives in the usePlayback composable; the
// song note and lyrics-sync bar are their own components.
const props = defineProps({
  song: { type: Object, required: true },
  songId: { type: [String, Number], default: null },
  annotations: { type: Array, default: () => [] },
  note: { type: String, default: '' },
  publicToken: { type: String, default: '' }, // set in the public read-only share view
})
const emit = defineEmits(['changed', 'save-note'])

// In the public share view everything is strictly read-only, regardless of the
// (possibly fail-open) global auth state.
const cw = computed(() => !props.publicToken && cw)
const adm = computed(() => !props.publicToken && adm)
// "has a playable song" — true for a normal song id AND for a public share token,
// so the transport/mixers render in the read-only shared view (where songId null).
const hasSong = computed(() => props.songId != null || !!props.publicToken)

// Chord grid source: 'gp' honours the file's marked chords (empty bars repeat
// the previous marked bar); 'auto' swaps in the note-inferred alternative the
// parser attaches where it disagrees. The pill toggle only shows when an
// alternative exists.
const chordsMode = ref(localStorage.getItem('chordsMode') || 'gp')
watch(chordsMode, (v) => localStorage.setItem('chordsMode', v))
const hasInferredAlt = computed(() =>
  (props.song.sections || []).some((s) => (s.bars || []).some((b) => b.inf_chords)))
const songForMode = computed(() => {
  if (chordsMode.value !== 'auto' || !hasInferredAlt.value) return props.song
  return {
    ...props.song,
    sections: (props.song.sections || []).map((s) => ({
      ...s,
      bars: (s.bars || []).map((b) => (b.inf_chords ? { ...b, chords: b.inf_chords, durs: b.inf_durs || [], voicings: b.inf_voicings } : b)),
    })),
  }
})

// Apply display transposition (semitones) to everything shown.
const view = computed(() => transposeSong(songForMode.value, props.song.transpose || 0))
const meta = computed(() => view.value.metadata || {})

// startNote() is exposed for the parent toolbar; delegate to the note panel.
const songNote = ref(null)
defineExpose({ startNote: () => songNote.value?.startNote() })

// Source file format tag (from the indexed file on disk).
const fileFormat = computed(() => {
  const fn = props.song.filename || ''
  const ext = fn.includes('.') ? fn.split('.').pop() : ''
  return (ext || props.song.format || '').toUpperCase()
})

// --- per-bar annotations (text + optional custom chord diagram) ----------- //
// Keyed by absolute bar number. Local reactive map so edits show immediately.
const annMap = reactive({})
for (const a of props.annotations) annMap[a.bar] = a

const openBar = ref(null) // bar whose editor is open
const editing = ref(false)
const form = reactive({ text: '', name: '', frets: '', base: '' })

// Diagram shown in a chip's hover popover: the bar's annotation override, else
// the chord's own (GP) diagram, else a standard library shape — inferred
// chords (Amaj7…) aren't in the file's dictionary but still get a diagram.
// `voicing` (optional) is the per-occurrence fingering lifted from the tab at
// this exact spot — it wins over the song-wide dictionary and the library shape,
// but a per-bar annotation override still wins over everything. A nil/empty
// voicing falls through to the dictionary / library, so bars whose tab held no
// clear chord keep the default diagram.
function popDiagram(bar, chord, voicing) {
  const a = annMap[bar]
  if (a && a.diagram) return a.diagram
  const c = chordMap.value[chord]
  // a user fingering override (Song chords ✎) is explicit — it wins over the
  // tab-lifted voicing everywhere the diagram is shown
  if (c && overriddenSet.value.has(chord)) return { name: chord, frets: c.frets, base_fret: c.base_fret }
  if (voicing && voicing.frets) return { name: chord, frets: voicing.frets, base_fret: voicing.base_fret || 0 }
  if (c) return { name: chord, frets: c.frets, base_fret: c.base_fret }
  const s = chordShape(chord)
  if (s) return { name: chord, frets: s.frets, base_fret: s.base_fret }
  return null
}

// Chord hover popover, teleported to <body> so it escapes the sticky transport's
// stacking context (a plain z-index can't beat it). Positioned above the cell.
const chordPop = ref(null)
// The popover is interactive (it carries an Edit-fingering button), so hovering
// OFF a chip doesn't hide it instantly — a short delay lets the cursor travel to
// the popover, whose own mouseenter cancels the pending hide.
let popHideTimer = null
function keepChordPop() { if (popHideTimer) { clearTimeout(popHideTimer); popHideTimer = null } }
function showChordPop(ev, bar, chord, voicing) {
  keepChordPop()
  const d = popDiagram(bar, chord, voicing)
  const text = annMap[bar] && annMap[bar].text
  if (!d && !text) return
  const r = ev.currentTarget.getBoundingClientRect()
  chordPop.value = {
    x: r.left + r.width / 2, y: r.top - 6, color: chordColor(chord), text,
    name: d && d.name, frets: d && d.frets, baseFret: d ? d.base_fret : 0,
    deg: degree(chord), editName: chord, bar,
    // per-bar voicing override edits that bar's annotation — only in the grid
    // (a real bar), on a saved untransposed song, never in the public view
    canEdit: bar != null && props.songId != null && !props.song.transpose && !props.publicToken,
  }
}
function hideChordPop() { keepChordPop(); popHideTimer = setTimeout(() => { chordPop.value = null }, 160) }
// Edit the hovered chord's voicing for THIS BAR: open that bar's editor,
// pre-filled with the chord + its current voicing when the bar has none yet.
function editChordFromPop() {
  const p = chordPop.value
  if (!p || !p.canEdit || p.bar == null) return
  startEdit(p.bar)
  const a = annMap[p.bar]
  if (!a || !a.diagram) {
    form.name = p.editName
    form.frets = serializeFrets(p.frets)
    form.base = p.baseFret ? String(p.baseFret) : ''
  }
  chordPop.value = null
  nextTick(() => {
    const el = document.querySelector(`[data-bar="${p.bar}"] .annot-pop`)
    if (el) el.scrollIntoView({ block: 'center', behavior: 'smooth' })
  })
}
// Tab mode: hovering a chord name shows the same diagram popover, using the
// per-occurrence tab voicing carried on the chordsByBar entry.
function onTabChordEnter(ev, c) { showChordPop(ev, null, c.name, c.voicing) }

function startEdit(bar) {
  openBar.value = bar
  editing.value = true
  const a = annMap[bar]
  form.text = a?.text || ''
  form.name = a?.diagram?.name || ''
  form.frets = a?.diagram ? serializeFrets(a.diagram.frets) : ''
  form.base = a?.diagram?.base_fret ? String(a.diagram.base_fret) : ''
}
function closeEdit() {
  editing.value = false
  openBar.value = null
}

// "x 3 2 0 1 0" -> [null,3,2,0,1,0]; "x"/"-"/"" = muted.
function parseFrets(s) {
  const toks = s.trim().split(/[\s,]+/).filter((t) => t !== '')
  return toks.map((t) => (/^\d+$/.test(t) ? parseInt(t, 10) : null))
}
function serializeFrets(frets) {
  if (!frets) return ''
  return frets.map((f) => (f === null || f === undefined ? 'x' : f)).join(' ')
}

async function saveAnn() {
  const bar = openBar.value
  const ann = { text: form.text.trim() }
  const frets = parseFrets(form.frets)
  if (frets.length) {
    ann.diagram = {
      name: form.name.trim() || '?',
      frets,
      base_fret: form.base ? parseInt(form.base, 10) : 0,
    }
  }
  try {
    await putAnnotation(props.songId, bar, ann)
    if (!ann.text && !ann.diagram) delete annMap[bar]
    else annMap[bar] = { bar, ...ann }
  } catch (e) {
    alert(String(e))
  }
  closeEdit()
}

async function removeAnn() {
  const bar = openBar.value
  try {
    await deleteAnnotation(props.songId, bar)
    delete annMap[bar]
  } catch (e) {
    alert(String(e))
  }
  closeEdit()
}
const chordMap = computed(() => view.value.chords || {})
// Song chords ordered by scale degree (I..VII first, then non-diatonic).
// Chords the grid uses but the file's dictionary lacks (inferred harmonies)
// are appended with a standard library shape, so the strip shows every chord.
const chordEntries = computed(() => {
  const entries = { ...(view.value.chords || {}) }
  for (const sec of view.value.sections || []) {
    for (const b of sec.bars || []) {
      for (const nm of b.chords || []) {
        if (!(nm in entries)) {
          const s = chordShape(nm)
          if (s) entries[nm] = { frets: s.frets, base_fret: s.base_fret }
        }
      }
    }
  }
  return Object.entries(entries).sort(
    (a, b) => degreeRank(meta.value.key, a[0]) - degreeRank(meta.value.key, b[0]))
})
const overriddenSet = computed(() => new Set(view.value.chord_overrides || []))

// Diatonic chords (I..VII) of the song key, for the scale strip at the top.
const scaleChords = computed(() => diatonicChords(meta.value.key))

// Chord-diagram strips fold to save vertical space; collapsed by default (click
// the heading to expand) so the song sheet starts right at the top.
const scaleFolded = ref(true)
const chordsFolded = ref(true)

// Fingering for a scale chord: the song's own diagram if it uses that chord,
// otherwise a standard fingering from the library.
function scaleFrets(name) {
  const c = chordMap.value[name]
  if (c && c.frets) return { frets: c.frets, base_fret: c.base_fret || 0 }
  return chordShape(name) || { frets: null, base_fret: 0 }
}

// Roman-numeral degree of a chord within the song key ("" if not derivable).
function degree(name) {
  return chordDegree(meta.value.key, name)
}

// --- custom chord fingering override (per song chord) --------------------- //
const editChord = ref(null)
const cform = reactive({ frets: '', base: '' })
function startChordEdit(name, c) {
  editChord.value = name
  cform.frets = serializeFrets(c.frets)
  cform.base = c.base_fret ? String(c.base_fret) : ''
}
function closeChordEdit() {
  editChord.value = null
}
async function saveChord(name) {
  const frets = parseFrets(cform.frets)
  try {
    await putChordOverride(props.songId, name, {
      frets,
      base_fret: cform.base ? parseInt(cform.base, 10) : 0,
    })
    emit('changed')
  } catch (e) {
    alert(String(e))
  }
  closeChordEdit()
}
async function resetChord(name) {
  try {
    await deleteChordOverride(props.songId, name)
    emit('changed')
  } catch (e) {
    alert(String(e))
  }
  closeChordEdit()
}

// Colour by scale degree (I..VII), via CSS vars so the palette adapts to the
// light/dark theme. Non-diatonic chords get a neutral colour.
function chordColor(name) {
  const i = degreeColorIndex(meta.value.key, name)
  return i >= 0 ? `var(--deg-${i})` : 'var(--muted)'
}

// --- filled chord tiles ---------------------------------------------------- //
// The grid renders each chord as a solid degree-coloured tile. Minor chords use
// a darkened shade of the same hue so major/minor read at a glance; the text
// colour (black or white) is picked per tile by contrast so every hue stays
// legible in both themes. Hues are read from the live CSS vars (single source of
// truth); themeTick re-resolves them when the theme toggles.
const themeTick = ref(0)
let themeObserver = null
onMounted(() => {
  themeObserver = new MutationObserver(() => { themeTick.value++ })
  themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
})
onUnmounted(() => { if (themeObserver) themeObserver.disconnect() })

// Resolved hex for each degree in the current theme (recomputed on theme change).
const degHex = computed(() => {
  themeTick.value // dependency: re-read the CSS vars after a theme toggle
  const cs = getComputedStyle(document.documentElement)
  return Array.from({ length: 7 }, (_, i) => cs.getPropertyValue(`--deg-${i}`).trim() || '#888888')
})
function hexToRgb(h) {
  h = h.replace('#', '')
  if (h.length === 3) h = h.split('').map((c) => c + c).join('')
  const n = parseInt(h, 16)
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255]
}
// Is the app in the dark theme? Read the live --fg luminance (light text = dark
// theme), so it follows both the explicit toggle and prefers-color-scheme.
const isDarkTheme = computed(() => {
  themeTick.value
  const fg = getComputedStyle(document.documentElement).getPropertyValue('--fg').trim()
  const rgb = fg.startsWith('#') ? hexToRgb(fg) : (fg.match(/\d+/g) || [230, 230, 230]).map(Number)
  return relLum(rgb) > 0.5
})
function relLum([r, g, b]) {
  const f = (c) => { c /= 255; return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4) }
  return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b)
}
// Lift a tile toward white until its luminance clears `minL`. Deep hues (violet,
// blue) darkened for minors can fall below the floor where black text stops
// reading — in night mode we want black on every tile, so brighten those.
function liftLum(rgb, minL) {
  let [r, g, b] = rgb
  for (let i = 0; i < 24 && relLum([r, g, b]) < minL; i++) {
    r += (255 - r) * 0.12; g += (255 - g) * 0.12; b += (255 - b) * 0.12
  }
  return [Math.round(r), Math.round(g), Math.round(b)]
}
function rgb2hsl(r, g, b) {
  r /= 255; g /= 255; b /= 255
  const mx = Math.max(r, g, b), mn = Math.min(r, g, b)
  let h = 0, s = 0; const l = (mx + mn) / 2
  if (mx !== mn) {
    const d = mx - mn
    s = l > 0.5 ? d / (2 - mx - mn) : d / (mx + mn)
    if (mx === r) h = (g - b) / d + (g < b ? 6 : 0)
    else if (mx === g) h = (b - r) / d + 2
    else h = (r - g) / d + 4
    h /= 6
  }
  return [h, s, l]
}
function hsl2rgb(h, s, l) {
  if (s === 0) { const v = l * 255; return [v, v, v] }
  const q = l < 0.5 ? l * (1 + s) : l + s - l * s
  const p = 2 * l - q
  const hue = (t) => {
    if (t < 0) t += 1; if (t > 1) t -= 1
    if (t < 1 / 6) return p + (q - p) * 6 * t
    if (t < 1 / 2) return q
    if (t < 2 / 3) return p + (q - p) * (2 / 3 - t) * 6
    return p
  }
  return [hue(h + 1 / 3) * 255, hue(h) * 255, hue(h - 1 / 3) * 255]
}
// Minor chords: a deeper but still VIVID shade — drop lightness and push
// saturation up (a flat rgb*0.6 just muddied the hue toward grey).
function darkenMinor(rgb) {
  const [h, s, l] = rgb2hsl(rgb[0], rgb[1], rgb[2])
  return hsl2rgb(h, Math.min(1, s * 1.25), l * 0.62).map(Math.round)
}
// Inline style for one chord tile: solid background + auto-contrast text.
function tileStyle(name) {
  const i = degreeColorIndex(meta.value.key, name)
  if (i < 0) {
    // non-diatonic: a quiet neutral tile, not a colour
    return { background: 'color-mix(in srgb, var(--fg) 8%, transparent)', color: 'var(--fg)' }
  }
  let rgb = hexToRgb(degHex.value[i])
  if (chordIsMinor(name)) rgb = darkenMinor(rgb) // minor = deeper, more saturated hue
  // Night wants black text on every tile: lift a too-dark tile (deep minors like
  // violet/blue) above the readable floor so black keeps contrast.
  if (isDarkTheme.value) rgb = liftLum(rgb, 0.16)
  const L = relLum(rgb)
  // Text colour is biased to the THEME so the names read consistently, flipping
  // to the opposite only when the tile would make the default unreadable:
  //   night → black by default, white only on a very dark tile;
  //   day   → white by default, black only on a very light tile.
  const fg = isDarkTheme.value
    ? (L < 0.13 ? '#f5f0e7' : '#141310')
    : (L > 0.55 ? '#141310' : '#f5f0e7')
  return { background: `rgb(${rgb[0]}, ${rgb[1]}, ${rgb[2]})`, color: fg }
}

// Always 4 bars per line regardless of time signature: each bar gets an equal
// box so the grid stays at 4 measures/line for readability (visual only — tempo
// and playback are unaffected).
const barsPerLine = 4

// Per-bar render cells, carrying the chord forward across bars where the chord
// track left no symbol (the chord is still played — e.g. the rhythm guitar
// strikes it every bar). Each cell: { kind: 'chord'|'rest', chords }. Every bar
// shows its effective chord name(s) — no "%" simile shorthand, which read as
// confusing (and was only correct after single-chord bars anyway); only the
// leading bars before the first chord get a rest glyph.
function barCells(bars) {
  let last = null
  let lastV = null
  return bars.map((b) => {
    const ch = b.chords || []
    if (ch.length) {
      last = ch
      // per-occurrence tab voicings (parallel to chords); nil element = fall back
      const voic = (b.voicings && b.voicings.length === ch.length) ? b.voicings : ch.map(() => null)
      lastV = voic
      // weights: beat-duration per chord so cells size proportionally (2/1/1).
      const weights = (b.durs && b.durs.length === ch.length) ? b.durs : ch.map(() => 1)
      return { kind: 'chord', chords: ch, weights, voicings: voic }
    }
    if (last) {
      // no chord change this bar: the previous bar's LAST chord sustains
      const carried = [last[last.length - 1]]
      const carriedV = [lastV ? lastV[lastV.length - 1] : null]
      last = carried
      lastV = carriedV
      return { kind: 'chord', chords: carried, weights: [1], voicings: carriedV }
    }
    return { kind: 'rest', chords: [], weights: [1], voicings: [null] }
  })
}
const sectionCells = computed(() => (view.value.sections || []).map((s) => barCells(s.bars || [])))

// Which chip index is sounding inside the currently playing bar, from the
// playhead fraction and the cell's proportional weights (beat durations). Lets
// a multi-chord bar follow the progression, not just outline the whole bar.
function activeChipIdx(cell) {
  const w = cell.weights || [1]
  const total = w.reduce((a, b) => a + b, 0) || 1
  const f = (playheadFrac.value || 0) * total
  let acc = 0
  for (let i = 0; i < w.length; i++) { acc += w[i]; if (f < acc) return i }
  return w.length - 1
}

// --- playback (synth / backing track / metronome / transport) ------------- //
const {
  playing, source, trackBpm, tempo, tempoBase, resetTempo, stepTempo, metronome, autoscroll, countIn, startBar, currentBar,
  cfgOpen, fxEditing, songCur, songDur,
  songVol, setSongVol, songMuted, toggleSongMuted, seekSong,
  metroVol, clicks, cycleClick,
  hasBacking, tracks, backingStems, overrideCandidates, offset, posText, markers, buffersReady, loading,
  bindOverride, unbindOverride, isOverrideTid,
  trackName, trackVol, trackMuted, setTrackVolume, toggleTrackMuted, renameTrack,
  trackSolo, toggleTrackSolo, trackLevels,
  moveTrack, colorFor,
  masterVol, masterMuted, setMasterVolume, toggleMasterMuted,
  masterDur, masterCur, seekMaster,
  speed, setSpeed, tabs, activeVariant, selectVariant, addVariant, removeVariant,
  onLoadTrack, removeTrack, markSection, clearMarker, setMarker,
  theoTime, fmtTime,
  audioPos, seekAudio, seekIndex, getBuffer, ensureBuffers, beatsPerBar, seekPeaks,
  sectionMarks, sectionColors, loopRange, loopFromRange, loopFromBars, jumpTo,
  hasMidi, midiLoading, midiErr, onLoadMidi, removeMidi, genMidi,
  midiChannels, midiLevels, toggleMidiMute, toggleMidiSolo, midiUnmuteAll,
  setMidiVolume, setMidiPan, setMidiOctave, setMidiProgram, gmInstruments, refreshMidiChannels, moveMidiChannel,
  setMidiPedal, resetMidiChannel,
  channelPresets, saveChannelPresetAs, removeChannelPreset, applyChannelPreset,
  soundfontSel, loadSoundfonts, // font label + global default (no per-song switcher)
  soundfontCatalog, setChannelInstrument, shortFont,
  loopEnabled, loopStart, loopEnd, hasLoop, setLoopRegion, clearLoop, toggleLoop,
  togglePlay, restart, onBarClick, navBar, navSection,
  playheadFrac, currentBarIdx, flatBars, livePosIndex,
} = usePlayback({ props, view, meta, emit })

// --- tablature mode (toggle from the chords/lyrics view) ------------------- //
// The tab's settle index is FROZEN to -1 while playing: TabView drives the
// cursor imperatively from the live clock during playback, so feeding it a
// per-bar-changing prop would re-render the whole tab at each barline (a visible
// glitch). It only needs the real bar when paused, to settle the cursor.
const tabSettleIdx = computed(() => (playing.value ? -1 : currentBarIdx.value))
const tabMode = ref(false)
const tabData = ref(null)
const tabSelected = ref([])   // indices of tracks shown on the staff (multi-select)
const tabLoading = ref(false)
const tabErr = ref('')
const transposed = computed(() => !!(view.value.transpose))
// Distinct colour per track by position. GP often paints every guitar the same
// colour, so we ignore the GP colour here and use a fixed distinct palette.
// Track note colours. Red is deliberately absent — it is reserved for the
// playback cursor, so an instrument track must never be red.
const TAB_PALETTE = ['#3b82f6', '#f59e0b', '#10b981', '#a855f7', '#06b6d4', '#ec4899', '#84cc16', '#8b5cf6']
function tabColor(i) { return TAB_PALETTE[i % TAB_PALETTE.length] }
// Backing-track pill colour by position. colorFor() hashes the NAME, so stems
// that share a name (the common case) all came out identical — use the fixed
// distinct palette instead so every stem reads apart.
function stemColor(i) { return TAB_PALETTE[i % TAB_PALETTE.length] }
// Track objects currently shown, in track order, each with a resolved colour so
// the staff numbers match the track tag colour.
const tabTracks = computed(() => {
  if (!tabData.value) return []
  return tabData.value.tracks
    .map((t, i) => ({ ...t, color: tabColor(i) }))
    .filter((_, i) => tabSelected.value.includes(i))
})
// Chord name(s) per play-order bar (index matches the tab's bar.idx), each with
// its onset fraction within the bar so TabView places it above the right beat.
const chordsByBar = computed(() => flatBars.value.map((b) => {
  const durs = b.durs || []
  const total = durs.reduce((s, d) => s + d, 0)
  const voic = b.voicings || []
  let acc = 0
  return (b.chords || []).map((name, i) => {
    const frac = total > 0 && durs[i] != null ? acc / total
      : (b.chords.length > 1 ? i / b.chords.length : 0)
    if (durs[i] != null) acc += durs[i]
    return { name, frac, color: chordColor(name), voicing: voic[i] || null }
  })
}))
// section name per play-order bar (empty except on a section's first bar), for
// the structure tags the tab draws above bars (Intro / Verse / Chorus / Solo…).
const sectionsByBar = computed(() => flatBars.value.map((b) => b.section || ''))
// same per-bar section names resolved to their color (for the tab's tags)
const sectionColorByBar = computed(() => flatBars.value.map((b) => (b.section ? sectionColors.value[b.section] || '' : '')))
// loop region as play-order bar indices (the tab shades that span); null = none
const loopIdxRange = computed(() => {
  if (!hasLoop.value) return null
  const fb = flatBars.value
  let a = -1, b = -1
  fb.forEach((bar, i) => {
    if (bar.absBar >= loopStart.value && bar.absBar <= loopEnd.value) {
      if (a < 0) a = i
      b = i
    }
  })
  return a < 0 ? null : { a, b }
})
async function toggleTab() {
  tabMode.value = !tabMode.value
  if (tabMode.value && !tabData.value && (props.songId != null || props.publicToken)) {
    tabLoading.value = true
    tabErr.value = ''
    try {
      tabData.value = props.publicToken ? await getPublicTab(props.publicToken) : await fetchTab(props.songId)
      if (!tabData.value.tracks || !tabData.value.tracks.length) tabErr.value = 'No tablature in this file.'
      else tabSelected.value = [0] // default: the first (guitar) track
    } catch (e) { tabErr.value = String(e?.message || e) } finally { tabLoading.value = false }
  }
}
function toggleTabTrack(i) {
  const sel = tabSelected.value
  tabSelected.value = sel.includes(i) ? sel.filter((x) => x !== i) : [...sel, i].sort((a, b) => a - b)
}
// Click anywhere in a tab bar -> seek to that exact spot (bar + fraction).
function onTabSeek(barIdx, frac = 0) {
  const fb = flatBars.value
  if (barIdx >= 0 && barIdx < fb.length) seekIndex(barIdx + frac)
}
// Drag across tab bars -> set the loop region (play-order indices).
function onTabLoop(a, b) {
  loopFromBars(a, b)
  loopEnabled.value = true
}

// --- instrument picker (General MIDI + every uploaded soundfont) ---------- //
// The <select> value encodes the choice: 'gm:<program>' for a plain GM program on
// the main font, or 'f:<fontIndex>:<presetIndex>' for a preset from any font.
function instKey(ch) {
  if (ch.patch) {
    const fi = soundfontCatalog.value.findIndex((f) => f.font === ch.patch.font)
    if (fi >= 0) {
      const pi = soundfontCatalog.value[fi].presets.findIndex(
        (p) => p.program === ch.patch.program && (p.bank || 0) === (ch.patch.bank || 0) && p.name === ch.patch.name,
      )
      if (pi >= 0) return `f:${fi}:${pi}`
    }
    return '' // patch's font is no longer present
  }
  return 'gm:' + ch.program
}
async function onInst(ch, val) {
  if (val.startsWith('gm:')) {
    await setChannelInstrument(ch.g, null, null) // clear any cross-font override first
    setMidiProgram(ch.g, Number(val.slice(3)))
  } else if (val.startsWith('f:')) {
    const [, fi, pi] = val.split(':')
    const fnt = soundfontCatalog.value[Number(fi)]
    const pr = fnt && fnt.presets[Number(pi)]
    if (fnt && pr) setChannelInstrument(ch.g, fnt.font, pr)
  }
}

// --- instrument picker modal with fuzzy search ----------------------------- //
// One flat list of every choice (GM programs + each uploaded font's presets),
// filtered by a subsequence fuzzy match: every query token must match the
// "font name" haystack; consecutive hits and word starts score higher.
const instPickCh = ref(null) // mixer row whose instrument is being picked
const instQuery = ref('')
const instIdx = ref(0)       // keyboard-highlighted row in the filtered list
function fuzzyScore(q, s) {
  let qi = 0
  let score = 0
  let streak = 0
  let last = -2
  for (let i = 0; i < s.length && qi < q.length; i++) {
    if (s[i] === q[qi]) {
      streak = last === i - 1 ? streak + 1 : 1
      score += 1 + streak * 2 + (i === 0 || /[\s\-_(/.]/.test(s[i - 1]) ? 3 : 0)
      last = i
      qi++
    }
  }
  return qi < q.length ? -1 : score - s.length * 0.01
}
// starred instruments float to the top of the picker (persisted per browser)
const instStars = ref(new Set(JSON.parse(localStorage.getItem('instStars') || '[]')))
function toggleInstStar(key) {
  const s = new Set(instStars.value)
  s.has(key) ? s.delete(key) : s.add(key)
  instStars.value = s
  localStorage.setItem('instStars', JSON.stringify([...s]))
}
const instOptions = computed(() => {
  const out = []
  // Named channel presets first: full sound bundles (font/instrument + synth
  // sends + pedalboard), applied in one pick.
  for (const p of channelPresets.value) {
    out.push({ key: 'preset:' + p.id, name: p.name, font: 'PRESET', tags: 'preset', preset: p })
  }
  // The 128 General MIDI programs are rendered by the DEFAULT font (that's
  // what a plain program-change plays), so badge them with its name — "GM"
  // stays a searchable keyword, and the default font's tags apply too.
  const main = soundfontCatalog.value.find((f) => f.font === soundfontSel.value)
  const mainShort = shortFont(soundfontSel.value) || 'GM'
  const mainTags = ('gm ' + ((main && main.tags) || []).join(' ')).trim()
  gmInstruments.forEach((nm, p) => out.push({ key: 'gm:' + p, name: nm, font: mainShort, tags: mainTags }))
  soundfontCatalog.value.forEach((fnt, fi) => {
    // the font's user tags (set in the /midi view) join the fuzzy haystack
    const tags = (fnt.tags || []).join(' ')
    for (let pi = 0; pi < fnt.presets.length; pi++) {
      out.push({ key: `f:${fi}:${pi}`, name: fnt.presets[pi].name, font: shortFont(fnt.font), tags })
    }
  })
  return out
})
const instFiltered = computed(() => {
  const q = instQuery.value.trim().toLowerCase()
  const opts = instOptions.value
  const stars = instStars.value
  const rank = (o) => (o.preset ? 2 : 0) + (stars.has(o.key) ? 4 : 0) // starred > preset > rest
  if (!q) {
    return opts.slice().sort((a, b) => rank(b) - rank(a)) // stable: keeps list order within a rank
  }
  const tokens = q.split(/\s+/)
  const scored = []
  for (const o of opts) {
    const hay = (o.font + ' ' + (o.tags || '') + ' ' + o.name).toLowerCase()
    let total = 0
    for (const t of tokens) {
      const sc = fuzzyScore(t, hay)
      if (sc < 0) { total = -1; break }
      total += sc
    }
    if (total >= 0) scored.push([total + rank(o) * 1000, o])
  }
  scored.sort((a, b) => b[0] - a[0])
  return scored.map((x) => x[1])
})
function openInstPicker(ch) {
  instPickCh.value = ch
  instQuery.value = ''
  const cur = instKey(ch)
  instIdx.value = Math.max(0, instOptions.value.findIndex((o) => o.key === cur))
}
function closeInstPicker() { instPickCh.value = null }
function pickInst(opt) {
  if (instPickCh.value) {
    if (opt.preset) applyChannelPreset(instPickCh.value.g, opt.preset).catch((e) => alert(String(e)))
    else onInst(instPickCh.value, opt.key)
  }
  closeInstPicker()
}
function instNav(d) {
  const n = instFiltered.value.length
  if (!n) return
  instIdx.value = Math.max(0, Math.min(n - 1, instIdx.value + d))
  nextTick(() => {
    const el = document.querySelector('.inst-item.sel')
    if (el) el.scrollIntoView({ block: 'nearest' })
  })
}
function instEnter() {
  const o = instFiltered.value[instIdx.value]
  if (o) pickInst(o)
}
watch(instQuery, () => { instIdx.value = 0 })

// --- loop region drag-selection over bars -------------------------------- //
// mousedown on a bar starts a selection; dragging over bars extends it; release
// commits the region (and enables loop). A press+release on the SAME bar with no
// drag is treated as a plain click (set start bar / seek) via onBarClick.
const selecting = ref(false)
const selAnchor = ref(null)
const selHover = ref(null)
const selLo = computed(() => (selAnchor.value == null ? null : Math.min(selAnchor.value, selHover.value)))
const selHi = computed(() => (selAnchor.value == null ? null : Math.max(selAnchor.value, selHover.value)))
function inSel(absBar) { return selecting.value && selLo.value != null && absBar >= selLo.value && absBar <= selHi.value }
function inLoop(absBar) { return hasLoop.value && absBar >= loopStart.value && absBar <= loopEnd.value }
function barDown(absBar, e) {
  if (e.button !== 0) return
  selecting.value = true
  selAnchor.value = absBar
  selHover.value = absBar
}
function barEnter(absBar) { if (selecting.value) selHover.value = absBar }
function endSelect(absBar) {
  if (!selecting.value) return
  selecting.value = false
  const a = selAnchor.value
  const h = absBar != null ? absBar : selHover.value
  selAnchor.value = null
  selHover.value = null
  if (a == null) return
  if (h != null && h !== a) setLoopRegion(a, h) // dragged across bars -> loop region
  else onBarClick(a) // no drag -> plain click
}
function onWindowMouseUp() { if (selecting.value) endSelect(null) }
onMounted(() => window.addEventListener('mouseup', onWindowMouseUp))
onUnmounted(() => window.removeEventListener('mouseup', onWindowMouseUp))

// Parse a hand-typed marker time: "m:ss(.d)", or plain seconds. null = clear.
function parseTime(str) {
  const s = String(str).trim()
  if (!s) return null
  if (s.includes(':')) {
    const [m, sec] = s.split(':')
    return (parseFloat(m) || 0) * 60 + (parseFloat(sec) || 0)
  }
  const v = parseFloat(s)
  return isFinite(v) ? v : null
}
// Times in the markers panel are shown at the current tempo (raw / speed), so a
// hand-typed value is scaled back to the original timeline before storing.
function onEditMarker(bar, val) {
  const v = parseTime(val)
  setMarker(bar, v == null ? -1 : v * speed.value)
}

// current beat within the playing bar, for the timecode readout (bar.beat).
// playheadFrac is the fraction through the current bar; the bar's own time
// signature gives the beat count (empty sig = 4/4).
const beatNow = computed(() => {
  const fb = flatBars.value
  const b = fb[Math.max(0, Math.min(fb.length - 1, currentBarIdx.value))]
  const num = (() => {
    const p = String((b && b.sig) || '4/4').split('/').map(Number)
    return p[0] > 0 ? p[0] : 4
  })()
  return Math.max(1, Math.min(num, Math.floor((playheadFrac.value || 0) * num) + 1))
})
// distinct color per tempo snapshot tab (Original = the accent gold)
const VARIANT_PALETTE = ['var(--accent)', '#3b82f6', '#10b981', '#a855f7', '#06b6d4', '#ec4899', '#f59e0b']
function variantColor(i) { return VARIANT_PALETTE[i % VARIANT_PALETTE.length] }
// back-to-start transport button: keeps playing (live seek to 0) when the song
// is running; when stopped it just parks the start bar like Stop does.
function rewind() {
  if (playing.value) seekSong(0)
  else restart()
}
// backing-track audio is fetched + decoded before it can play; show a spinner on
// the Play button while that's in flight so the load delay is visible.
const trackLoading = computed(() => loading.value)
// Play button shows a loader while either the backing audio or the MIDI engine
// (soundfont + .mid) is still loading.
const busy = computed(() => loading.value || midiLoading.value)
// per-song MIDI regeneration: humanizer on/off (one engine, so no engine picker)
const regenHuman = ref(true)
onMounted(() => { if (!props.publicToken) loadSoundfonts() })

// --- VU meters: imperative per-frame painting ------------------------------ //
// The MIDI/backing mixers refresh their level meters every animation frame. A
// reactive width binding made the whole mixer row re-render each frame, which
// dismissed an open native <select> (channel preset) or instrument picker the
// instant playback advanced. Instead paint the fills straight to the DOM from a
// watcher (watchers don't trigger re-render), so open dropdowns stay put.
const midiMixerEl = ref(null)
const trackMixerEl = ref(null)
function paintVU(rootEl, levels, attr) {
  const root = rootEl.value
  if (!root) return
  for (const el of root.querySelectorAll('.vu-fill[' + attr + ']')) {
    // quantise to 1% steps and scaleX (composited, no reflow); skip redundant
    // writes so an idle meter doesn't touch the DOM every frame.
    const pct = Math.round((levels[el.getAttribute(attr)] || 0) * 100)
    if (el.__vu === pct) continue
    el.__vu = pct
    el.style.transform = 'scaleX(' + (pct / 100) + ')'
  }
}
watch(midiLevels, (lv) => paintVU(midiMixerEl, lv, 'data-vg'))
watch(trackLevels, (lv) => paintVU(trackMixerEl, lv, 'data-vt'))

// Whether the caller may modify/delete a given stem: admins (and the
// single-user/local case) can touch any; an RW user only their own uploads.
// Mirrors the backend's ownsTrack check so the UI matches the 403s.
function canEditTrack(t) {
  if (!cw.value) return false
  if (!auth.enabled || adm.value) return true
  return (t.added_by || '') === auth.user
}

// inline name editing + drag-reorder of stems (local UI state)
const editingTid = ref(null)
const dragIdx = ref(null)
function startEditStem(tid) {
  const t = tracks.value.find((x) => x.id === tid)
  if (t && canEditTrack(t)) editingTid.value = tid
}
function commitEditStem(tid, name) { renameTrack(tid, name); editingTid.value = null }
function onDropStem(toIdx) { if (dragIdx.value != null) moveTrack(dragIdx.value, toIdx); dragIdx.value = null }
// audio-override picker modal: pick an existing backing stem to replace a channel
const overridePickCh = ref(null)
function openOverridePicker(g) { overridePickCh.value = g }
function closeOverridePicker() { overridePickCh.value = null }
function pickOverride(tid) { bindOverride(overridePickCh.value, tid); closeOverridePicker() }
// pedalboard per channel (comp -> drive -> tube -> mod -> eq -> vol ->
// delay + reverb): FX button opens it
const pedalOpenG = ref(null)
const PEDAL_DEF = {
  comp: { on: false, amount: 50, sustain: 40 },
  drive: { on: false, drive: 50, tone: 60, level: 50 },
  tube: { on: false, drive: 50, tone: 60, level: 50 },
  mod: { on: false, type: 'chorus', rate: 40, depth: 50, mix: 35 },
  eq: { on: false, bass: 50, mid: 50, treble: 50 },
  vol: { on: false, level: 50 },
  delay: { on: false, time: 45, fb: 35, mix: 35 },
  reverb: { on: false, type: 'hall', size: 50, mix: 35 },
}
function pedalCfg(ch) { return ch.pedal || PEDAL_DEF }
function pedalActive(ch) {
  const p = ch.pedal
  if (!p) return false
  return ['comp', 'drive', 'tube', 'mod', 'eq', 'vol', 'delay', 'reverb'].some((k) => p[k] && p[k].on)
}
function patchPedal(ch, stage, part) {
  const cur = pedalCfg(ch)
  setMidiPedal(ch.g, { ...cur, [stage]: { ...cur[stage], ...part } })
}
function onResetChannel(ch) {
  if (!confirm(`Reset "${ch.trackName}" to defaults (instrument, octave, volume, pan, pedalboard)?`)) return
  resetMidiChannel(ch.g)
}
// global channel presets (instrument + fx) — picker in the pedalboard row
const presetSel = ref('')
// reset the preset picker and freeze the VU meters (native-select flicker)
// whenever the open pedalboard changes.
watch(pedalOpenG, (v) => { presetSel.value = ''; fxEditing.value = v !== null })
async function onApplyPreset(ch) {
  const p = channelPresets.value.find((x) => x.id === presetSel.value)
  if (!p) return
  try { await applyChannelPreset(ch.g, p) } catch (err) { alert(String(err)) }
}
async function onSavePreset(ch) {
  const cur = channelPresets.value.find((x) => x.id === presetSel.value)
  const name = prompt('Preset name (instrument + fx, reusable on every song):', cur ? cur.name : ch.name)
  if (name == null || !name.trim()) return
  // same name as the selected preset = overwrite it; otherwise a new one
  const id = cur && cur.name === name.trim() ? cur.id : ''
  try { await saveChannelPresetAs(name.trim(), ch.g, id) } catch (err) { alert(String(err)) }
}
async function onDeletePreset() {
  const p = channelPresets.value.find((x) => x.id === presetSel.value)
  if (!p || !confirm(`Delete preset "${p.name}"?`)) return
  try { await removeChannelPreset(p.id); presetSel.value = '' } catch (err) { alert(String(err)) }
}
// MIDI mixer row drag-reorder (mirrors the backing stems).
const midiDragIdx = ref(null)
function onMidiDrop(toIdx) { if (midiDragIdx.value != null) moveMidiChannel(midiDragIdx.value, toIdx); midiDragIdx.value = null }
// prompt for a new tempo snapshot: accept either "80" / "80%" (percent of
// original) or "90bpm" (absolute target tempo). Pitch is preserved either way.
function parseTempoInput(str, base) {
  const m = String(str).trim().toLowerCase()
  if (/bpm/.test(m)) { const b = parseFloat(m); return b > 0 && base > 0 ? b / base : 0 }
  const p = parseFloat(m.replace('%', ''))
  return p > 0 ? p / 100 : 0
}
function newVariant() {
  const base = tempoBase.value || trackBpm.value || 120
  const inp = prompt(`New tempo snapshot — % of original (e.g. 80) or a tempo (e.g. 90bpm).\nOriginal ≈ ${base} bpm:`, '80')
  if (inp == null) return
  const s = parseTempoInput(inp, base)
  if (!(s > 0)) return
  const def = `${Math.round(s * base)}bpm`
  const name = prompt('Snapshot name?', def)
  if (name === null) return
  addVariant(name || def, s)
}
// Grid/lyrics balance: --gridw drives the chord grid's flex-basis in every
// section row. Adjusted by dragging the thin splitter between the columns;
// persisted per browser.
const gridShare = ref((() => {
  const v = parseFloat(localStorage.getItem('gridShare'))
  return isFinite(v) && v >= 0.3 && v <= 0.75 ? v : 0.5
})())
watch(gridShare, (v) => localStorage.setItem('gridShare', v.toFixed(3)))
function gripDown(e) {
  const row = e.target.parentElement
  if (!row) return
  e.preventDefault()
  const r = row.getBoundingClientRect()
  const move = (ev) => {
    gridShare.value = Math.max(0.3, Math.min(0.75, (ev.clientX - r.left) / r.width))
  }
  const up = () => {
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', up)
  }
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', up)
}

// Waveform/spectrogram sync editor: visual tempo-map building over the backing
// audio. The editor works on a local DRAFT grid; Save hands back the whole map
// (markers + offset), applied here in one go — the sync watch in usePlayback
// then persists it and re-anchors playback (bar grid, metronome, MIDI warp,
// MP3 overrides).
const syncEditOpen = ref(false)
function onSyncSave({ markers: m, offset: o }) {
  for (const k of Object.keys(markers)) if (m[k] == null) delete markers[k]
  for (const k of Object.keys(m)) markers[k] = m[k]
  offset.value = isFinite(o) ? +o.toFixed(3) : 0
}
// offset is stored in seconds; expose it as a tidy ms text field.
const offsetMs = computed({
  get: () => Math.round(offset.value * 1000),
  set: (v) => { const n = parseFloat(v); offset.value = isFinite(n) ? n / 1000 : 0 },
})
// (track tempo + BPM detection moved out of the panel: the sync editor and
// the tempo map own that now — trackBpm stays driven by usePlayback)
const vFocus = { mounted: (el) => el.focus() }

// Port of lyricBlock(): align chord names above each visual lyric line, but
// emit the chord row as tokens so each chord can keep its own colour. The lyric
// itself is split into word-groups by bar, so playback can recolour just the
// group of words currently sounding (karaoke-style).
function lyricLines(sec) {
  const lyrics = sec.lyrics
  if (!lyrics) return []
  const at = {}
  ;(lyrics.chords || []).forEach((c) => { at[c.pos] = c.chord })
  // lyrics.chords are the section's bar-grid chords in order, so pairing them
  // with the bars that emit those chords gives each chord offset its bar.
  const barOfChord = []
  for (const b of (sec.bars || [])) for (const _ of (b.chords || [])) barOfChord.push(b.bar)
  const posBar = {}
  // Prefer the real per-syllable bars (lyrics.syls): the karaoke highlight then
  // lands on the bar each syllable is actually SUNG in. Chord-derived bars (below)
  // are only a fallback for old data — they mis-fire when a section's single phrase
  // sits late (the early chords anchor to it and light the section start instead).
  if (lyrics.syls && lyrics.syls.length) {
    for (const s of lyrics.syls) if (posBar[s.pos] == null) posBar[s.pos] = s.bar
  } else {
    // lyrics.chords are the section's bar-grid chords in order, so pairing them
    // with the bars that emit those chords gives each chord offset its bar. Keep
    // the FIRST bar for a given char position (several chords can share a pos).
    ;(lyrics.chords || []).forEach((c, i) => {
      if (i < barOfChord.length && posBar[c.pos] == null) posBar[c.pos] = barOfChord[i]
    })
  }
  const out = []
  let offset = 0
  let curBar = sec.start_bar // carries across lines where a group has no chord
  let ord = 0                // monotonic word-group id within the section
  for (const line of lyrics.text.split('\n')) {
    // chord names aligned above the line
    let row = ''
    for (let i = 0; i < line.length; i++) {
      const c = at[offset + i]
      if (c) {
        if (row.length < i) row += ' '.repeat(i - row.length)
        row += c + ' '
      }
    }
    // split the line into word-groups, a new group wherever the bar changes
    const segs = []
    let buf = ''
    for (let i = 0; i < line.length; i++) {
      const pb = posBar[offset + i]
      if (pb != null && pb !== curBar) {
        if (buf) { segs.push({ text: buf, bar: curBar, ord: ord++ }) ; buf = '' }
        curBar = pb
      }
      buf += line[i]
    }
    segs.push({ text: buf || ' ', bar: curBar, ord: ord++ })
    out.push({ chordRow: row.trimEnd() ? tokenizeRow(row) : null, segs })
    offset += line.length + 1
  }
  return out
}
// Lyric lines (with per-bar word-groups) per section, computed once.
const sectionLyricLines = computed(() => (view.value.sections || []).map((s) => lyricLines(s)))
// The bar currently sounding: the HIGHEST word-group bar still reached. Bars are
// monotonic across sections, so a bar number maps to exactly one section — past
// sections don't keep their groups lit. null when stopped (currentBar 0).
// We track the bar (not a single group): several groups can share one bar (a held
// chord spanning multiple lyric lines, or several chord-slots collapsing onto the
// same bar). Highlighting one of them — the old rule picked the highest ord —
// left every earlier group on that bar dark, so only the last syllable lit. The
// template lights ALL groups whose bar === this, so the whole bar's words sing.
const activeBar = computed(() => {
  const cb = currentBar.value
  if (!cb) return null
  let best = null
  sectionLyricLines.value.forEach((lines) => {
    for (const ln of lines) for (const sg of ln.segs) {
      if (sg.bar <= cb && (best === null || sg.bar > best)) best = sg.bar
    }
  })
  return best
})

// Split a padded chord row into chord/whitespace tokens, preserving spacing.
function tokenizeRow(row) {
  const parts = []
  const re = /(\S+)|(\s+)/g
  let m
  while ((m = re.exec(row))) {
    if (m[1]) parts.push({ t: m[1], chord: true })
    else parts.push({ t: m[2], chord: false })
  }
  return parts
}
</script>

<template>
  <div class="song-meta">
    <span class="pill fmt" v-if="fileFormat">{{ fileFormat }}</span>
    <span class="pill">{{ meta.bars || '?' }} bars</span>
    <span class="pill">{{ (meta.time_signatures || []).join(', ') }}</span>
    <span class="pill" v-if="meta.key">♬ {{ meta.key }}</span>
    <span class="pill" v-if="meta.tempo_bpm">♩ = {{ meta.tempo_bpm }} bpm</span>
    <span class="pill" v-if="meta.album">{{ meta.album }}</span>
  </div>

  <SongNote
    v-if="songId != null"
    ref="songNote"
    :note="note"
    @save-note="(t) => emit('save-note', t)"
  />
  <!-- recorded video memos (below the notes); folded, hidden when none + read-only.
       Visible (play-only) in the shared view too. -->
  <VideoPanel v-if="songId != null || publicToken" :song-id="songId" :public-token="publicToken"
    :videos="song.videos || []" :can-write="cw" />

  <div class="scale" v-if="scaleChords.length">
    <h3 class="fold" :class="{ open: !scaleFolded }" @click="scaleFolded = !scaleFolded">
      <span class="caret">▸</span> Scale — {{ meta.key }}
    </h3>
    <div class="scale-row" v-show="!scaleFolded">
      <div class="scale-chord" v-for="sc in scaleChords" :key="sc.roman">
        <span class="roman">{{ sc.roman }}</span>
        <ChordDiagram
          :name="sc.name"
          :frets="scaleFrets(sc.name).frets"
          :base-fret="scaleFrets(sc.name).base_fret"
          :color="chordColor(sc.name)"
        />
      </div>
    </div>
  </div>

  <div class="chords" v-if="chordEntries.length">
    <h3 class="fold" :class="{ open: !chordsFolded }" @click="chordsFolded = !chordsFolded">
      <span class="caret">▸</span> Song chords
    </h3>
    <div class="chords-row" v-show="!chordsFolded">
      <div class="song-chord" v-for="[nm, c] in chordEntries" :key="nm">
        <span class="roman" v-if="degree(nm)">{{ degree(nm) }}</span>
        <ChordDiagram :name="nm" :frets="c.frets" :base-fret="c.base_fret" :color="chordColor(nm)" />
        <button
          v-if="songId != null && !props.song.transpose"
          class="chord-edit"
          :class="{ on: overriddenSet.has(nm) }"
          :disabled="!cw"
          :title="!cw ? 'Read-only access' : overriddenSet.has(nm) ? 'Edit voicing (overridden)' : 'Edit voicing'"
          @click="startChordEdit(nm, c)"
        >✎</button>

        <div v-if="editChord === nm" class="annot-pop">
          <div class="annot-row">
            <label>Frets ({{ nm }})</label>
            <input v-model="cform.frets" placeholder="x 3 2 0 1 0  (x = étouffée)" />
          </div>
          <div class="annot-row">
            <label>Start fret</label>
            <input v-model="cform.base" placeholder="0" style="width:60px" />
          </div>
          <div class="annot-actions">
            <button @click="saveChord(nm)">Save</button>
            <button v-if="overriddenSet.has(nm)" @click="resetChord(nm)">Reset</button>
            <button @click="closeChordEdit">Cancel</button>
          </div>
        </div>
      </div>
    </div>
  </div>

  <!-- transport: the floating bar + its config panels stick together -->
  <div class="transport" v-if="hasSong">
  <!-- playback bar (just below the song chords) -->
  <div class="playbar" :class="['mode-' + source, tabMode ? 'view-tab' : 'view-chords']">
    <!-- top row, section 1: source + view selectors -->
    <span class="segtoggle seg-src" title="Playback source">
      <button :class="{ on: source === 'midi' }" @click="source = 'midi'">MIDI</button>
      <button :class="{ on: source === 'track' }" :disabled="!hasBacking"
        :title="hasBacking ? 'Backing track' : 'No backing track for this song'"
        @click="source = 'track'">Track</button>
    </span>
    <!-- add a backing track (audio) or replacement MIDI — stays put even once a
         track exists, so several stems can be uploaded one after another. -->
    <label class="loadtrack ico" :class="{ disabled: !cw }" :title="cw ? 'Add backing track (audio) or MIDI (.mid)' : 'Read-only access'">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
        <line x1="4" y1="10" x2="4" y2="14" /><line x1="9" y1="5" x2="9" y2="19" />
        <line x1="14" y1="8" x2="14" y2="16" /><line x1="19" y1="3" x2="19" y2="21" />
      </svg>
      <input type="file" accept="audio/*,.mid,.midi,audio/midi" multiple @change="onLoadTrack" :disabled="!cw" hidden />
    </label>
    <span v-if="meta.has_tab" class="segtoggle seg-view" title="View">
      <button :class="{ on: !tabMode }" @click="tabMode && toggleTab()">♪ Chords</button>
      <button :class="{ on: tabMode }" @click="!tabMode && toggleTab()">
        <svg class="bicon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
          <line x1="3" y1="7" x2="21" y2="7" /><line x1="3" y1="12" x2="21" y2="12" /><line x1="3" y1="17" x2="21" y2="17" />
          <circle cx="9" cy="7" r="1.7" fill="currentColor" stroke="none" /><circle cx="15" cy="12" r="1.7" fill="currentColor" stroke="none" />
        </svg> Tab</button>
    </span>
    <!-- chord grid source: as written in the file vs inferred from the notes -->
    <span class="segtoggle" v-if="hasInferredAlt" title="Chord grid source">
      <button :class="{ on: chordsMode === 'gp' }" @click="chordsMode = 'gp'"
        title="Chords exactly as written in the file">GP</button>
      <button :class="{ on: chordsMode === 'auto' }" @click="chordsMode = 'auto'"
        title="Unmarked bars take the harmony inferred from the played notes">auto</button>
    </span>
    <span class="vsep"></span>
    <!-- top row, section 2: everything tempo — count-in, metronome, bpm, snapshots -->
    <span class="temposec">
      <button class="pmode ico tgl" :class="{ on: metronome }" @click="metronome = !metronome" title="Metronome">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M8 21h8l-2.2-15.5A1.5 1.5 0 0 0 12.3 4h-.6a1.5 1.5 0 0 0-1.5 1.5L8 21Z" /><path d="M6.5 16h11" /><path d="m12 14 4-7" />
        </svg>
      </button>
      <span class="tempo" title="Tempo (bpm)">
        <button class="tstep" @click="stepTempo(-1)">−</button>
        <input type="number" min="20" max="300" v-model.number="tempo" />
        <button class="tstep" @click="stepTempo(1)">+</button>
        <button class="treset" v-if="tempo !== tempoBase" @click="resetTempo" :title="`Reset to ${tempoBase} bpm`">↺</button>
      </span>
      <!-- global, pitch-preserving speed presets. Original = 1×. -->
      <span class="tempotabs">
        <button v-for="(t, ti) in tabs" :key="t.id" class="ttab" :class="{ on: activeVariant === t.id }"
          :style="{ '--c': variantColor(ti) }"
          @click="selectVariant(t.id)" :title="`${Math.round(t.speed * 100)}% (pitch preserved)`">
          {{ t.name }}
          <span v-if="t.id !== 'original' && activeVariant === t.id" class="tdel"
            @click.stop="removeVariant(t.id)" :class="{ disabled: !cw }" title="Delete snapshot">×</span>
        </button>
        <button class="ttab add" @click="newVariant" :disabled="!cw" title="Save current tempo as a snapshot">+</button>
      </span>
    </span>
    <span class="muted" v-if="hasLoop">Loop: bar {{ loopStart }}–{{ loopEnd }} <button class="linkbtn" @click="clearLoop" title="Clear loop">clear</button></span>
    <span class="spacer" />
    <button class="pmode ico" :class="{ on: cfgOpen }" @click="cfgOpen = !cfgOpen"
      :title="source === 'track' ? 'Backing track settings' : 'MIDI settings'">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2Z" />
        <circle cx="12" cy="12" r="3" />
      </svg>
    </button>
    <button class="pmode ico help"
      title="Shortcuts&#10;Space  play / pause&#10;← →   bar&#10;↑ ↓   section&#10;Home  start&#10;M     metronome">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <circle cx="12" cy="12" r="9" /><path d="M9.5 9.2a2.6 2.6 0 1 1 3.6 2.4c-.9.5-1.1 1-1.1 1.9" /><circle cx="12" cy="17" r="0.6" fill="currentColor" />
      </svg>
    </button>
    <!-- second line: transport (back/play/stop) · follow (scroll/loop) · volume + seek + timecode -->
    <div class="masterrow">
      <span class="mrgroup transportg">
        <button class="pmode ico" @click="rewind" title="Back to the start">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polygon points="19 20 9 12 19 4 19 20" /><line x1="5" y1="19" x2="5" y2="5" />
          </svg>
        </button>
        <button class="play" :class="{ loading: busy }" @click="togglePlay"
          title="Play / Pause — Space&#10;← → bar · ↑ ↓ section · Home start · M metronome">
          <svg v-if="busy" class="spinner" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round">
            <path d="M12 3a9 9 0 1 0 9 9" />
          </svg>
          <svg v-else-if="playing" viewBox="0 0 24 24" fill="currentColor">
            <rect x="6.5" y="5" width="4" height="14" rx="1" /><rect x="13.5" y="5" width="4" height="14" rx="1" />
          </svg>
          <svg v-else viewBox="0 0 24 24" fill="currentColor">
            <polygon points="8.5 5 19 12 8.5 19" />
          </svg>
        </button>
        <button class="pmode ico" @click="restart" title="Stop (back to bar 1)">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round">
            <rect x="6" y="6" width="12" height="12" rx="1" />
          </svg>
        </button>
      </span>
      <span class="vsep"></span>
      <span class="mrgroup">
        <button class="pmode ico tgl" :class="{ on: countIn }" @click="countIn = !countIn" title="Count-in (one bar of drum clicks before play)">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="13" r="8" /><path d="M12 13V9" /><path d="M9 2h6" />
          </svg>
        </button>
        <button class="pmode ico tgl" :class="{ on: autoscroll }" @click="autoscroll = !autoscroll" title="Auto-scroll">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <line x1="12" y1="4" x2="12" y2="20" /><polyline points="8 8 12 4 16 8" /><polyline points="8 16 12 20 16 16" />
          </svg>
        </button>
        <button class="pmode ico tgl" :class="{ on: hasLoop }" @click="toggleLoop"
          :disabled="loopEnd <= loopStart" title="Loop selected bars (drag across bars to select)">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="m17 2 4 4-4 4" /><path d="M3 11v-1a4 4 0 0 1 4-4h14" /><path d="m7 22-4-4 4-4" /><path d="M21 13v1a4 4 0 0 1-4 4H3" />
          </svg>
        </button>
      </span>
      <span class="vsep"></span>
      <div class="mr-play">
        <button class="mrbtn" :class="{ on: songMuted }" @click="toggleSongMuted"
          :title="songMuted ? 'Unmute' : 'Mute'" aria-label="Mute">
          <svg v-if="songMuted" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" /><line x1="22" y1="9" x2="16" y2="15" /><line x1="16" y1="9" x2="22" y2="15" />
          </svg>
          <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" /><path d="M15.54 8.46a5 5 0 0 1 0 7.07" /><path d="M19.07 4.93a10 10 0 0 1 0 14.14" />
          </svg>
        </button>
        <input class="mrvol" type="range" min="0" max="2" step="0.01" :value="songVol"
          @input="setSongVol(Number($event.target.value))" :title="'Master volume ' + Math.round(songVol * 100) + '%'" />
        <!-- waveform when audio is decoded; flat progress track for pure-MIDI
             songs — sections/loop/seek work the same either way -->
        <WaveSeek v-if="songDur > 0" class="mrseek-wave"
          :peaks="seekPeaks || []" :cur="songCur" :dur="songDur"
          :marks="sectionMarks" :loop="loopRange"
          @seek="seekSong" @range="loopFromRange" @jump="(m) => jumpTo(m.bar)" />
        <input v-else class="mrseek" type="range" min="0" max="0" value="0" disabled title="Seek" />
      </div>
      <!-- transport readout: current bar + elapsed / total, right of the seek bar -->
      <span class="ptime big"><b class="tc-bar">{{ currentBar || startBar || 1 }}<span class="tc-beat">.{{ beatNow }}</span></b><span class="tc-time">{{ fmtTime(songCur) }}</span><span class="tc-dur">/ {{ fmtTime(songDur) }}</span></span>
    </div>
  </div>

  <!-- rows docked right ABOVE the floating bar (column-reverse puts later
       siblings on top): the tab's track picker and the metronome settings -->
  <div class="secstrip" v-if="tabMode && tabData && tabData.tracks">
    <span class="muted small">Tracks</span>
    <button
      v-for="(t, i) in tabData.tracks" :key="i"
      class="tag" :class="{ on: tabSelected.includes(i) }"
      :style="{ '--c': tabColor(i) }"
      @click="toggleTabTrack(i)" :title="t.isBass ? 'Bass' : 'Guitar'"
    ><i class="dot" /> {{ t.name }}</button>
    <span v-if="transposed" class="muted small">original key</span>
    <span v-if="tabLoading" class="muted small">loading…</span>
    <span v-if="tabErr" class="muted small taberr">{{ tabErr }}</span>
    <!-- how to read the tab: symbol key, pushed to the right of the track tags -->
    <span class="tablegend muted small">
      <span><b class="lgf">3</b> played</span>
      <span><b class="lgf">(3)</b> tied</span>
      <span><b class="lgf dead">x</b> dead</span>
    </span>
  </div>
  <div class="secstrip metrorow" v-if="metronome">
    <span class="mrlabel muted small">Metronome</span>
    <label class="mrmetvol muted small" title="Metronome volume">
      <input type="range" min="-40" max="12" step="1" v-model.number="metroVol" /> {{ metroVol }} dB
    </label>
    <span class="beatrow" title="Click a beat: off → click → accent">
      <button v-for="(m, i) in clicks" :key="i" class="beat" :class="'m' + m"
        @click="cycleClick(i)" :title="['off', 'click', 'accent'][m]">{{ i + 1 }}</button>
    </span>
  </div>

  <!-- MIDI panel — config for 'midi' source -->
  <div class="cfgpanel" v-if="hasSong && cfgOpen && source === 'midi'">
    <div class="col-title">MIDI backing</div>
    <p v-if="!hasMidi && !midiLoading" class="muted small">
      No MIDI yet — Regenerate below, or upload one with “Replace .mid”.
    </p>
    <div class="trow fields" v-if="midiLoading || midiErr">
      <span v-if="midiLoading" class="muted">Loading soundfont…</span>
      <span v-if="midiErr" class="midi-err">{{ midiErr }}</span>
    </div>
    <div class="midi-headrow"><span></span><span></span><span></span><span></span><span>track</span><span>instrument</span><span>oct</span><span>vol</span><span>pan</span><span>fx</span><span></span><span>audio</span></div>
    <!-- per-instrument mixer: colour / mute / solo / VU / instrument / octave / volume / pan / FX pedalboard / audio override -->
    <div class="midi-mixer" v-if="midiChannels.length" ref="midiMixerEl">
      <template v-for="(ch, i) in midiChannels" :key="ch.g">
      <div class="mrow" :class="{ off: ch.muted, drop: midiDragIdx != null && midiDragIdx !== i }"
        @dragover.prevent @drop="onMidiDrop(i)">
        <span class="grip" draggable="true" @dragstart="midiDragIdx = i" @dragend="midiDragIdx = null" title="Drag to reorder">⠿</span>
        <button class="chbtn" :class="{ on: ch.muted }" @click="toggleMidiMute(ch.g)" title="Mute">M</button>
        <button class="chbtn" :class="{ on: ch.solo }" @click="toggleMidiSolo(ch.g)" title="Solo">S</button>
        <!-- VU fill painted imperatively (see paintVU): a reactive per-frame level
             binding re-rendered the row and dismissed any open dropdown/picker. -->
        <span class="vu" :title="'Output level'"><span class="vu-fill" :data-vg="ch.g"></span></span>
        <span class="pill mtrack" :style="{ background: colorFor(ch.trackName) }" :title="ch.trackName">{{ ch.trackName }}</span>
        <span v-if="ch.drum" class="mname">percussion</span>
        <button v-else class="minst minst-btn" @click="openInstPicker(ch)"
          :title="'Instrument: ' + ch.name + ' — click to change (fuzzy search)'">
          <!-- always show which FONT the sound comes from: the patch's font, or
               the global default for plain GM programs -->
          {{ ch.patch ? ch.name : (soundfontSel ? shortFont(soundfontSel) + ': ' : '') + ch.name }}</button>
        <span class="moct" v-if="!ch.drum" :title="'Octave ' + (ch.octave > 0 ? '+' + ch.octave : ch.octave)">
          <button @click="setMidiOctave(ch.g, (ch.octave || 0) - 1)" :disabled="ch.octave <= -2">−</button>
          <b>{{ ch.octave || 0 }}</b>
          <button @click="setMidiOctave(ch.g, (ch.octave || 0) + 1)" :disabled="ch.octave >= 2">+</button>
        </span>
        <span v-else class="moct"></span>
        <!-- when the channel is overridden, the volume slider drives the AUDIO stem
             (the synth channel is muted); otherwise it drives the synth gain. -->
        <input v-if="ch.override" class="mvol" type="range" min="0" max="2" step="0.01"
          :value="trackVol[ch.override.id] ?? 1"
          @input="setTrackVolume(ch.override.id, Number($event.target.value))"
          :title="'Audio volume ' + Math.round((trackVol[ch.override.id] ?? 1) * 100) + '%'" />
        <!-- synth channel volume: 100% (the file's level) is the ceiling — cut
             only; use the FX Level/makeup to push a track forward -->
        <input v-else class="mvol" type="range" min="0" max="1" step="0.01" :value="Math.min(1, ch.gain)"
          @input="setMidiVolume(ch.g, Number($event.target.value))" :title="Math.round(Math.min(1, ch.gain) * 100) + '%'" />
        <Knob :model-value="ch.pan ?? 0" @update:model-value="setMidiPan(ch.g, $event)" :min="-1" :max="1" :default="0" color="var(--deg-5)" title="Pan (L/R)" />
        <!-- all tone/FX shaping lives in the pedalboard (FX): toggle the settings row -->
        <button class="chbtn fxbtn" :class="{ on: pedalActive(ch), open: pedalOpenG === ch.g }"
          @click="pedalOpenG = pedalOpenG === ch.g ? null : ch.g"
          :title="'Pedalboard — comp/drive/tube/mod/eq/vol/delay/reverb insert' + (pedalActive(ch) ? ' (on)' : '')">FX</button>
        <!-- reset the channel to its defaults (instrument / tuning / fx / mix) -->
        <button class="chbtn chreset" @click="onResetChannel(ch)"
          title="Reset this track — file instrument, octave 0, unity volume, pedalboard off">↺</button>
        <!-- MP3 override: bind an existing backing stem to replace this channel -->
        <span v-if="ch.drum" class="movr"></span>
        <span v-else class="movr">
          <span v-if="ch.override" class="ovr-tag" :title="'Audio override: ' + ch.override.name + ' — synth muted, plays this stem in sync'">
            ♪ <span class="ovr-name">{{ ch.override.name }}</span>
            <button class="ovr-del" @click="unbindOverride(ch.override.id)" :disabled="!cw" title="Remove audio override">×</button>
          </span>
          <button v-else class="ovr-add" :disabled="!cw || !overrideCandidates.length"
            :title="overrideCandidates.length ? 'Replace this channel with an audio track' : 'Upload an audio track first (backing tracks panel)'"
            @click="openOverridePicker(ch.g)">+</button>
        </span>
      </div>
      <!-- pedalboard row (opened by the FX button): comp -> drive -> tube ->
           mod -> eq -> vol -> delay + reverb -->
      <div class="fxrow" v-if="pedalOpenG === ch.g">
        <!-- presets first: this row's whole sound, named + reusable everywhere -->
        <div class="fxpresets" v-if="!publicToken">
          <span class="muted small">Presets</span>
          <!-- :value + @change, NOT v-model: the sheet re-renders every frame during
               playback, and v-model's select directive re-runs setSelected on every
               patch — mutating option.selected each frame flickered the open popup.
               A :value binding only touches the DOM when presetSel actually changes. -->
          <select class="fxpsel" :value="presetSel" @change="presetSel = $event.target.value" title="Channel presets (instrument + fx, all songs)">
            <option value="">preset…</option>
            <option v-for="p in channelPresets" :key="p.id" :value="p.id">{{ p.name }}</option>
          </select>
          <button :disabled="!presetSel" @click="onApplyPreset(ch)" title="Apply the preset to this track">Apply</button>
          <button @click="onSavePreset(ch)" title="Save this track's instrument + fx as a preset">Save…</button>
          <button v-if="presetSel" class="del" @click="onDeletePreset()" title="Delete the selected preset">×</button>
        </div>
        <!-- pedal cards, in signal-chain order -->
        <div class="fxpedals">
          <span class="fxpedal" :class="{ on: pedalCfg(ch).comp.on }">
            <button class="fxhead" @click="patchPedal(ch, 'comp', { on: !pedalCfg(ch).comp.on })"
              title="Compressor / sustainer">Comp</button>
            <span class="fxknobs">
              <span class="fxk"><Knob :model-value="pedalCfg(ch).comp.amount" @update:model-value="patchPedal(ch, 'comp', { amount: $event })"
                :min="0" :max="100" :default="50" color="var(--deg-3)" title="Comp — squash amount" /><b>Comp</b></span>
              <span class="fxk"><Knob :model-value="pedalCfg(ch).comp.sustain" @update:model-value="patchPedal(ch, 'comp', { sustain: $event })"
                :min="0" :max="100" :default="40" color="var(--deg-6)" title="Sustain — longer tail + lift" /><b>Sust</b></span>
            </span>
          </span>
          <span class="fxpedal" :class="{ on: pedalCfg(ch).drive.on }">
            <button class="fxhead" @click="patchPedal(ch, 'drive', { on: !pedalCfg(ch).drive.on })"
              title="Drive — boost/crunch overdrive">Drive</button>
            <span class="fxknobs">
              <span class="fxk"><Knob :model-value="pedalCfg(ch).drive.drive" @update:model-value="patchPedal(ch, 'drive', { drive: $event })"
                :min="0" :max="100" :default="50" color="var(--deg-4)" title="Drive — saturation amount" /><b>Drive</b></span>
              <span class="fxk"><Knob :model-value="pedalCfg(ch).drive.tone" @update:model-value="patchPedal(ch, 'drive', { tone: $event })"
                :min="0" :max="100" :default="60" color="var(--deg-2)" title="Tone — lowpass (left = darker)" /><b>Tone</b></span>
              <span class="fxk"><Knob :model-value="pedalCfg(ch).drive.level" @update:model-value="patchPedal(ch, 'drive', { level: $event })"
                :min="0" :max="100" :default="50" color="var(--deg-1)" title="Level — output volume (50 = unity)" /><b>Level</b></span>
            </span>
          </span>
          <span class="fxpedal" :class="{ on: pedalCfg(ch).tube.on }">
            <button class="fxhead" @click="patchPedal(ch, 'tube', { on: !pedalCfg(ch).tube.on })"
              title="Tube — warm asymmetric saturation">Tube</button>
            <span class="fxknobs">
              <span class="fxk"><Knob :model-value="pedalCfg(ch).tube.drive" @update:model-value="patchPedal(ch, 'tube', { drive: $event })"
                :min="0" :max="100" :default="50" color="var(--deg-0)" title="Tube drive — warmth amount" /><b>Drive</b></span>
              <span class="fxk"><Knob :model-value="pedalCfg(ch).tube.tone" @update:model-value="patchPedal(ch, 'tube', { tone: $event })"
                :min="0" :max="100" :default="60" color="var(--deg-2)" title="Tone — lowpass (left = darker)" /><b>Tone</b></span>
              <span class="fxk"><Knob :model-value="pedalCfg(ch).tube.level" @update:model-value="patchPedal(ch, 'tube', { level: $event })"
                :min="0" :max="100" :default="50" color="var(--deg-1)" title="Level — output volume (50 = unity)" /><b>Level</b></span>
            </span>
          </span>
          <span class="fxpedal" :class="{ on: pedalCfg(ch).mod.on }">
            <button class="fxhead" @click="patchPedal(ch, 'mod', { on: !pedalCfg(ch).mod.on })"
              title="Modulation — chorus / tremolo / phaser">Mod</button>
            <select class="fxtsel" :value="pedalCfg(ch).mod.type" @change="patchPedal(ch, 'mod', { type: $event.target.value })" title="Modulation type">
              <option value="chorus">Chorus</option>
              <option value="tremolo">Tremolo</option>
              <option value="phaser">Phaser</option>
            </select>
            <span class="fxknobs">
              <span class="fxk"><Knob :model-value="pedalCfg(ch).mod.rate" @update:model-value="patchPedal(ch, 'mod', { rate: $event })"
                :min="0" :max="100" :default="40" color="var(--deg-5)" title="Rate — LFO speed 0.1 .. 8 Hz" /><b>Rate</b></span>
              <span class="fxk"><Knob :model-value="pedalCfg(ch).mod.depth" @update:model-value="patchPedal(ch, 'mod', { depth: $event })"
                :min="0" :max="100" :default="50" color="var(--deg-4)" title="Depth — modulation amount" /><b>Depth</b></span>
              <span class="fxk"><Knob :model-value="pedalCfg(ch).mod.mix" @update:model-value="patchPedal(ch, 'mod', { mix: $event })"
                :min="0" :max="100" :default="35" color="var(--deg-1)" title="Mix — wet level" /><b>Mix</b></span>
            </span>
          </span>
          <span class="fxpedal" :class="{ on: pedalCfg(ch).eq.on }">
            <button class="fxhead" @click="patchPedal(ch, 'eq', { on: !pedalCfg(ch).eq.on })"
              title="3-band EQ — bass / mid / treble">EQ</button>
            <span class="fxknobs">
              <span class="fxk"><Knob :model-value="pedalCfg(ch).eq.bass" @update:model-value="patchPedal(ch, 'eq', { bass: $event })"
                :min="0" :max="100" :default="50" color="var(--deg-0)" title="Bass — low shelf ±15 dB (50 = flat)" /><b>Bass</b></span>
              <span class="fxk"><Knob :model-value="pedalCfg(ch).eq.mid" @update:model-value="patchPedal(ch, 'eq', { mid: $event })"
                :min="0" :max="100" :default="50" color="var(--deg-2)" title="Mid — 1 kHz peak ±15 dB (50 = flat)" /><b>Mid</b></span>
              <span class="fxk"><Knob :model-value="pedalCfg(ch).eq.treble" @update:model-value="patchPedal(ch, 'eq', { treble: $event })"
                :min="0" :max="100" :default="50" color="var(--deg-3)" title="Treble — high shelf ±15 dB (50 = flat)" /><b>Treble</b></span>
            </span>
          </span>
          <span class="fxpedal" :class="{ on: pedalCfg(ch).vol.on }">
            <button class="fxhead" @click="patchPedal(ch, 'vol', { on: !pedalCfg(ch).vol.on })"
              title="Volume pedal — the deliberate boost">Vol</button>
            <span class="fxknobs">
              <span class="fxk"><Knob :model-value="pedalCfg(ch).vol.level" @update:model-value="patchPedal(ch, 'vol', { level: $event })"
                :min="0" :max="100" :default="50" color="var(--deg-3)" title="Volume — 50 = unity, up to 2x" /><b>Level</b></span>
            </span>
          </span>
          <span class="fxpedal" :class="{ on: pedalCfg(ch).delay.on }">
            <button class="fxhead" @click="patchPedal(ch, 'delay', { on: !pedalCfg(ch).delay.on })"
              title="Feedback echo">Delay</button>
            <span class="fxknobs">
              <span class="fxk"><Knob :model-value="pedalCfg(ch).delay.time" @update:model-value="patchPedal(ch, 'delay', { time: $event })"
                :min="0" :max="100" :default="45" color="var(--deg-5)" title="Time — 60 ms .. 800 ms" /><b>Time</b></span>
              <span class="fxk"><Knob :model-value="pedalCfg(ch).delay.fb" @update:model-value="patchPedal(ch, 'delay', { fb: $event })"
                :min="0" :max="100" :default="35" color="var(--deg-0)" title="Feedback — repeats" /><b>FB</b></span>
              <span class="fxk"><Knob :model-value="pedalCfg(ch).delay.mix" @update:model-value="patchPedal(ch, 'delay', { mix: $event })"
                :min="0" :max="100" :default="35" color="var(--deg-1)" title="Mix — echo level" /><b>Mix</b></span>
            </span>
          </span>
          <span class="fxpedal" :class="{ on: pedalCfg(ch).reverb.on }">
            <button class="fxhead" @click="patchPedal(ch, 'reverb', { on: !pedalCfg(ch).reverb.on })"
              title="Convolution reverb">Reverb</button>
            <select class="fxtsel" :value="pedalCfg(ch).reverb.type" @change="patchPedal(ch, 'reverb', { type: $event.target.value })" title="Reverb type">
              <option value="hall">Hall</option>
              <option value="plate">Plate</option>
              <option value="spring">Spring</option>
            </select>
            <span class="fxknobs">
              <span class="fxk"><Knob :model-value="pedalCfg(ch).reverb.size" @update:model-value="patchPedal(ch, 'reverb', { size: $event })"
                :min="0" :max="100" :default="50" color="var(--deg-2)" title="Size — room 0.4 s .. hall 4 s" /><b>Size</b></span>
              <span class="fxk"><Knob :model-value="pedalCfg(ch).reverb.mix" @update:model-value="patchPedal(ch, 'reverb', { mix: $event })"
                :min="0" :max="100" :default="35" color="var(--deg-6)" title="Mix — wet level" /><b>Mix</b></span>
            </span>
          </span>
        </div>
      </div>
      </template>
      <div class="trow"><button @click="midiUnmuteAll">Unmute all</button></div>
    </div>
    <div class="trow fields">
      <button class="toggle" :class="{ on: regenHuman }" @click="regenHuman = !regenHuman" :disabled="!cw"
        title="Humanizer — velocity + legato when regenerating">Humanize: {{ regenHuman ? 'On' : 'Off' }}</button>
      <button @click="genMidi({ humanizer: regenHuman ? 'on' : 'off' })" :disabled="!cw || midiLoading" title="Regenerate from the score">Regenerate</button>
      <button v-if="hasBacking" class="toggle" :class="{ on: syncEditOpen }" @click="syncEditOpen = !syncEditOpen"
        title="Waveform sync editor — the tempo map warps MIDI playback and keeps audio overrides in sync">
        <svg class="bicon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
          <path d="M2 12c2-5.5 4-5.5 6 0s4 5.5 6 0 4-5.5 6 0" />
        </svg> Sync</button>
      <label class="loadtrack repl" :class="{ disabled: !cw }">Replace .mid
        <input type="file" accept=".mid,.midi,audio/midi" @change="onLoadMidi" :disabled="!cw" hidden /></label>
      <button class="iconbtn danger" @click="removeMidi" :disabled="!cw" title="Remove MIDI backing" aria-label="Remove MIDI backing">
        <svg class="bicon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <polyline points="3 6 5 6 21 6" /><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
        </svg></button>
    </div>
    <div class="muted small">Rendered in-browser from the server soundfont. First play downloads it (cached after). Instrument names appear after the first play.</div>
    <SyncEditor v-if="syncEditOpen && hasBacking"
      :tracks="backingStems" :get-buffer="getBuffer" :ensure-buffers="ensureBuffers"
      :flat-bars="flatBars" :markers="markers" :offset="offset"
      :track-bpm="trackBpm" :beats-per-bar="beatsPerBar" :color-for="colorFor"
      :audio-pos="audioPos" :playing="playing" :editable="cw" :fmt-time="fmtTime"
      @seek="seekAudio" @save="onSyncSave" />
  </div>

  <!-- backing tracks panel (multi-stem mixer) — config for 'track' source -->
  <div class="cfgpanel" v-if="hasSong && hasBacking && cfgOpen && source === 'track'">
    <div class="col-title">Backing tracks</div>
    <div class="tpanel-body">
    <div class="tpanel-main">
    <div class="mixer" ref="trackMixerEl">
      <!-- every stem lives here; a stem also bound as a MIDI override stays intact
           (it plays in track mode too) and just gets a 🎹 hint. -->
      <div class="stem" v-for="(t, i) in tracks" :key="t.id" :class="{ drop: dragIdx != null && dragIdx !== i }"
        @dragover.prevent @drop="onDropStem(i)">
        <span class="grip" draggable="true" @dragstart="dragIdx = i" @dragend="dragIdx = null" title="Drag to reorder">⠿</span>
        <button class="chbtn" :class="{ on: trackMuted[t.id] }" @click="toggleTrackMuted(t.id)" :title="trackMuted[t.id] ? 'Unmute' : 'Mute'">M</button>
        <button class="chbtn" :class="{ on: trackSolo[t.id] }" @click="toggleTrackSolo(t.id)" title="Solo">S</button>
        <span class="vu" title="Output level"><span class="vu-fill" :data-vt="t.id"></span></span>
        <input v-if="editingTid === t.id" class="stem-name" :value="trackName[t.id]"
          @input="renameTrack(t.id, $event.target.value)"
          @keydown.enter="commitEditStem(t.id, $event.target.value)" @blur="commitEditStem(t.id, $event.target.value)"
          v-focus placeholder="Track" />
        <span v-else class="pill" :style="{ background: stemColor(i) }"
          @click="startEditStem(t.id)" :title="canEditTrack(t) ? 'Click to rename' : (t.added_by ? 'Uploaded by ' + t.added_by : trackName[t.id])">{{ trackName[t.id] || 'Track' }}<span v-if="isOverrideTid(t.id)" class="ovr-hint" title="Also replaces a MIDI channel"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><rect x="3" y="5" width="18" height="14" rx="1.5" /><line x1="9" y1="5" x2="9" y2="13" /><line x1="15" y1="5" x2="15" y2="13" /></svg></span></span>
        <input class="stem-vol" type="range" min="0" max="1" step="0.01" :value="trackVol[t.id]" @input="setTrackVolume(t.id, Number($event.target.value))" :title="Math.round((trackVol[t.id] ?? 1) * 100) + '%'" />
        <span class="muted small vpct">{{ Math.round((trackVol[t.id] ?? 1) * 100) }}%</span>
        <button class="del" @click="removeTrack(t.id)" :disabled="!canEditTrack(t)" :title="canEditTrack(t) ? 'Remove this track' : 'Only the uploader can remove this'">×</button>
      </div>
    </div>
    <div class="trow" v-if="source === 'track'"><span class="muted">{{ playing ? '▶' : '⏸' }} {{ posText }}</span></div>
    <div class="trow fields">
      <label>Offset <input class="txtfield" type="text" inputmode="numeric" v-model="offsetMs" :disabled="!cw" /> ms</label>
      <button class="toggle" :class="{ on: syncEditOpen }" @click="syncEditOpen = !syncEditOpen"
        title="Waveform sync editor — align the bar grid on the audio to build the tempo map (applies to MIDI playback too)">
        <svg class="bicon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
          <path d="M2 12c2-5.5 4-5.5 6 0s4 5.5 6 0 4-5.5 6 0" />
        </svg> Sync</button>
      <label class="loadtrack repl" :class="{ disabled: !cw }">+ Add track / MIDI<input type="file" accept="audio/*,.mid,.midi,audio/midi" multiple @change="onLoadTrack" :disabled="!cw" hidden /></label>
    </div>
    </div>
    <div class="markers" v-if="syncEditOpen">
      <div class="muted">Section markers — hit ⏺ at each section start. Times shown for the
        <b>current tempo</b> ({{ Math.round(speed * 100) }}%). “Theory” = from tempo (bar 1 = 0s).</div>
      <div class="mrow mhead muted">
        <span>Section</span><span>Theory</span><span>Marked</span><span></span>
      </div>
      <div class="mrow" v-for="sec in view.sections" :key="sec.start_bar">
        <span class="mname">{{ sec.name }}</span>
        <span class="mtime muted">{{ fmtTime(theoTime(sec.start_bar) / speed) }}</span>
        <input
          class="mtime mtime-edit"
          type="text"
          :value="markers[sec.start_bar] != null ? fmtTime(markers[sec.start_bar] / speed) : ''"
          :disabled="!cw"
          placeholder="—"
          title="Marked time — type to edit (m:ss or seconds)"
          @change="onEditMarker(sec.start_bar, $event.target.value)"
        />
        <span class="mbtns">
          <button @click="markSection(sec.start_bar)" :disabled="!cw" title="Mark current audio time">⏺</button>
          <button v-if="markers[sec.start_bar] != null" class="del" @click="clearMarker(sec.start_bar)" :disabled="!cw" title="Clear">×</button>
        </span>
      </div>
    </div>
    </div>
    <SyncEditor v-if="syncEditOpen"
      :tracks="backingStems" :get-buffer="getBuffer" :ensure-buffers="ensureBuffers"
      :flat-bars="flatBars" :markers="markers" :offset="offset"
      :track-bpm="trackBpm" :beats-per-bar="beatsPerBar" :color-for="colorFor"
      :audio-pos="audioPos" :playing="playing" :editable="cw" :fmt-time="fmtTime"
      @seek="seekAudio" @save="onSyncSave" />
  </div>

  </div><!-- /transport -->

  <TabView v-if="tabMode && tabTracks.length"
    :tracks="tabTracks" :chords-by-bar="chordsByBar" :lyrics="(tabData && tabData.lyrics) || []"
    :sections-by-bar="sectionsByBar" :section-color-by-bar="sectionColorByBar"
    :settle-idx="tabSettleIdx" :pos-fn="livePosIndex"
    :loop-range="loopIdxRange"
    :playing="playing" :autoscroll="autoscroll" @seek="onTabSeek" @loop="onTabLoop"
    @chord-enter="onTabChordEnter" @chord-leave="hideChordPop" />

  <template v-if="!tabMode">
  <div class="section" v-for="(sec, si) in view.sections" :key="si">
    <h2>
      {{ sec.name }} <span class="muted">(bar {{ sec.start_bar }})</span>
      <button
        v-if="songId != null && hasBacking && source === 'track'"
        class="sec-mark"
        :class="{ marked: markers[sec.start_bar] != null }"
        :disabled="!cw"
        :title="cw ? 'Mark this section at the current audio time' : 'Read-only access'"
        @click="markSection(sec.start_bar)"
      >⏺ {{ markers[sec.start_bar] != null ? fmtTime(markers[sec.start_bar] / speed) : 'mark' }}</button>
    </h2>
    <div class="secrow" :style="{ '--gridw': (gridShare * 100) + '%' }">
      <div
        class="barchords"
        :style="{ gridTemplateColumns: `repeat(${barsPerLine}, minmax(0, 1fr))` }"
      >
        <div
          class="bar"
          v-for="(b, bi) in sec.bars"
          :key="bi"
          :data-bar="sec.start_bar + bi"
          :style="{ gridColumn: 'span 1' }"
          :class="{
            annotated: annMap[sec.start_bar + bi],
            playing: currentBar === sec.start_bar + bi,
            startbar: startBar === sec.start_bar + bi,
            loop: inLoop(sec.start_bar + bi),
            loopsel: inSel(sec.start_bar + bi),
            pick: true,
          }"
          @mousedown="barDown(sec.start_bar + bi, $event)"
          @mouseenter="barEnter(sec.start_bar + bi)"
          @mouseup="endSelect(sec.start_bar + bi)"
        >
          <button
            v-if="songId != null"
            class="annot-btn"
            :class="{ has: annMap[sec.start_bar + bi] }"
            :disabled="!cw"
            @mousedown.stop
            @click.stop="startEdit(sec.start_bar + bi)"
            :title="!cw ? 'Read-only access' : annMap[sec.start_bar + bi] ? 'Annotation (click to edit)' : 'Add annotation'"
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 20h9" /><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" />
            </svg>
          </button>

          <!-- screen layout: weighted chord chips with hover popovers -->
          <span class="bar-screen">
            <!-- rest: no chord sounding yet (leading bars) -->
            <span
              v-if="sectionCells[si][bi].kind === 'rest'"
              class="chip empty"
              title="rest / no chord"
            >𝄽</span>

            <!-- the effective chord name(s), sized by beat-duration -->
            <template v-else>
              <span
                v-for="(c, ci) in sectionCells[si][bi].chords"
                :key="ci"
                class="chip"
                :class="{
                  multi: sectionCells[si][bi].chords.length > 1,
                  now: currentBar === sec.start_bar + bi && sectionCells[si][bi].chords.length > 1 && ci === activeChipIdx(sectionCells[si][bi]),
                }"
                :style="{ ...tileStyle(c), flexGrow: sectionCells[si][bi].weights[ci] }"
                @mouseenter="showChordPop($event, sec.start_bar + bi, c, sectionCells[si][bi].voicings[ci])"
                @mouseleave="hideChordPop"
              >
                <span class="chip-name">{{ c }}</span>
                <span class="chip-deg" v-if="degree(c) && sectionCells[si][bi].chords.length <= 2">{{ degree(c) }}</span>
              </span>
            </template>
          </span>

          <!-- annotation editor (opens on click of the marker) -->
          <div v-if="openBar === sec.start_bar + bi && editing" class="annot-pop" @mousedown.stop>
            <div class="annot-row">
              <label>Note</label>
              <textarea v-model="form.text" rows="2" placeholder="comment…"></textarea>
            </div>
            <div class="annot-row">
              <label>Chord</label>
              <input v-model="form.name" placeholder="nom (ex: C#m7)" />
            </div>
            <div class="annot-row">
              <label>Frets</label>
              <input v-model="form.frets" placeholder="x 3 2 0 1 0  (x = étouffée)" />
            </div>
            <div class="annot-row">
              <label>Start fret</label>
              <input v-model="form.base" placeholder="0" style="width:60px" />
            </div>
            <div class="annot-actions">
              <button @click.stop="saveAnn">Save</button>
              <button @click.stop="removeAnn" v-if="annMap[sec.start_bar + bi]">Delete</button>
              <button @click.stop="closeEdit">Cancel</button>
            </div>
          </div>
        </div>
      </div>
      <!-- discreet splitter: drag to rebalance grid vs lyrics (persisted) -->
      <div v-if="sec.lyrics" class="colgrip" title="Drag to resize chords / lyrics" @pointerdown="gripDown"></div>
      <div class="lyrics" v-if="sec.lyrics">
        <div class="lyric-line" v-for="(l, li) in sectionLyricLines[si]" :key="li">
          <pre v-if="l.chordRow" class="chordrow"><span
            v-for="(p, pi) in l.chordRow"
            :key="pi"
            :style="p.chord ? { color: chordColor(p.t), fontWeight: 600 } : null"
          >{{ p.t }}</span></pre>
          <pre class="lyr"><span
            v-for="(sg, gi) in l.segs"
            :key="gi"
            :class="{ sung: activeBar !== null && sg.bar === activeBar }"
          >{{ sg.text }}</span></pre>
        </div>
      </div>
    </div>
  </div>
  </template><!-- /chords-lyrics mode -->

  <!-- lets the content scroll out from under the bottom-fixed transport -->
  <div v-if="hasSong" class="transport-clearance"></div>

  <!-- chord hover popover, teleported to body so it sits above the sticky bar -->
  <Teleport to="body">
    <div class="chord-float" v-if="chordPop" :style="{ left: chordPop.x + 'px', top: chordPop.y + 'px' }"
      @mouseenter="keepChordPop" @mouseleave="hideChordPop">
      <div class="annot-text" v-if="chordPop.text">{{ chordPop.text }}</div>
      <div class="pop-deg" v-if="chordPop.deg">{{ chordPop.deg }}</div>
      <ChordDiagram v-if="chordPop.frets" :name="chordPop.name" :frets="chordPop.frets" :base-fret="chordPop.baseFret" :color="chordPop.color" />
      <button v-if="chordPop.frets && chordPop.canEdit" class="pop-edit" @click="editChordFromPop">✎ Voicing (this bar)</button>
    </div>
  </Teleport>

  <!-- audio-override picker: choose a backing stem to replace the chosen channel -->
  <Teleport to="body">
    <div v-if="overridePickCh != null" class="ovr-modal" @click.self="closeOverridePicker">
      <div class="ovr-modal-box">
        <div class="ovr-modal-head">
          <span>Replace with audio track</span>
          <button class="ovr-modal-x" @click="closeOverridePicker" title="Close">×</button>
        </div>
        <ul class="ovr-modal-list">
          <li v-for="t in overrideCandidates" :key="t.id">
            <button @click="pickOverride(t.id)">
              <span class="dot" :style="{ background: colorFor(trackName[t.id] || t.name) }"></span>
              ♪ {{ trackName[t.id] || t.name }}
            </button>
          </li>
          <li v-if="!overrideCandidates.length" class="ovr-modal-empty">No free audio tracks. Add one in the backing tracks panel.</li>
        </ul>
      </div>
    </div>
  </Teleport>

  <!-- instrument picker: fuzzy search over GM + every uploaded soundfont -->
  <Teleport to="body">
    <div v-if="instPickCh != null" class="ovr-modal" @click.self="closeInstPicker">
      <div class="ovr-modal-box inst-box">
        <div class="ovr-modal-head">
          <span>Instrument — {{ instPickCh.trackName }}</span>
          <button class="ovr-modal-x" @click="closeInstPicker" title="Close">×</button>
        </div>
        <input class="inst-search" v-model="instQuery" v-focus type="text"
          placeholder="Search instrument… (e.g. 'str ens', 'gm piano', font name)"
          @keydown.down.prevent="instNav(1)" @keydown.up.prevent="instNav(-1)"
          @keydown.enter.prevent="instEnter()" @keydown.esc="closeInstPicker" />
        <ul class="inst-list">
          <li v-for="(o, i) in instFiltered" :key="o.key">
            <button class="inst-item" :class="{ sel: i === instIdx, cur: instPickCh && instKey(instPickCh) === o.key, preset: !!o.preset }"
              @click="pickInst(o)" @mousemove="instIdx = i">
              <span class="inst-font">{{ o.font }}</span>{{ o.name }}
              <span v-if="o.tags && !o.preset" class="inst-tags">{{ o.tags }}</span>
              <span class="inst-star" :class="{ on: instStars.has(o.key) }"
                title="Star — keep at the top of the list"
                @click.stop="toggleInstStar(o.key)">★</span>
            </button>
          </li>
          <li v-if="!instFiltered.length" class="ovr-modal-empty">No match.</li>
        </ul>
      </div>
    </div>
  </Teleport>

</template>

<style scoped>
/* Chords/Lyrics <-> Tab toggle bar */
/* tab track picker = a second row inside the floating bar (only in tab mode) */
.playbar .tabtoggle.on { color: var(--fg); border-color: var(--accent); background: color-mix(in srgb, var(--accent) 16%, var(--card)); }
/* master volume + progress: second line of the floating bar */
.masterrow { flex-basis: 100%; display: flex; align-items: center; gap: 16px; padding-top: 10px;
  border-top: 1px solid var(--border); margin-top: 4px; }
.masterrow .mr-play { flex: 1 1 0; min-width: 0; display: flex; align-items: center; gap: 10px; }   /* vol + seek stretch */
/* big transport readout right of the seek bar */
.masterrow .ptime.big { flex: none; font-size: 18px; padding: 6px 14px; }
.masterrow .mrbtn { flex: none; display: inline-flex; align-items: center; justify-content: center;
  width: 28px; height: 26px; border: 1px solid var(--border); border-radius: 6px; background: var(--card);
  color: var(--fg); cursor: pointer; }
.masterrow .mrbtn svg { width: 16px; height: 16px; }
.masterrow .mrbtn.on { color: #e2555a; border-color: #e2555a; }
.masterrow .mrvol { flex: none; width: 96px; }
.masterrow .mrseek { flex: 1 1 auto; min-width: 120px; accent-color: var(--accent); }
.masterrow .mrseek-wave { flex: 1 1 auto; min-width: 120px; }
/* metronome settings (docked above the bar, .secstrip layout) */
.metrorow .mrmetvol { display: inline-flex; align-items: center; gap: 6px; }
.metrorow .mrmetvol input { width: 110px; }
.metrorow .beatrow { display: flex; gap: 5px; flex-wrap: wrap; }
.metrorow .beat { width: 26px; height: 26px; padding: 0; font-size: 12px; font-variant-numeric: tabular-nums; }
.metrorow .beat.m0 { opacity: 0.4; }
.metrorow .beat.m1 { color: var(--fg); border-color: var(--fg); }
.metrorow .beat.m2 { color: var(--accent); border-color: var(--accent); font-weight: 700; }
/* hint that a backing stem is also bound as a MIDI channel override */
.cfgpanel .stem .ovr-hint { margin-left: 5px; font-size: 10px; opacity: 0.85; }
.cfgpanel .stem .ovr-hint svg { width: 11px; height: 11px; vertical-align: -1.5px; }
/* small monochrome inline icon inside a text button (Tab / Sync / trash…) */
.bicon { width: 14px; height: 14px; vertical-align: -2.5px; }
.secstrip .tag { display: inline-flex; align-items: center; gap: 5px; padding: 3px 9px; font-size: 12px;
  border: 1px solid var(--border); border-radius: 12px; cursor: pointer; background: var(--card); color: var(--muted); }
.secstrip .tag.on { color: var(--fg); border-color: var(--c); background: color-mix(in srgb, var(--c) 14%, var(--card)); }
.secstrip .tag .dot { width: 9px; height: 9px; border-radius: 50%; background: var(--c); opacity: 0.5; }
.secstrip .tag.on .dot { opacity: 1; }
.secstrip .taberr { color: #e2555a; }
/* tab reading key: right-aligned in the strip, one chip per symbol */
.secstrip .tablegend { display: inline-flex; align-items: center; gap: 12px; margin-left: auto; }
.secstrip .tablegend > span { display: inline-flex; align-items: center; gap: 5px; }
.secstrip .tablegend .lgf { font-style: normal; font-weight: 600; color: var(--fg);
  font-variant-numeric: tabular-nums; }
.secstrip .tablegend .lgf.dead { opacity: 0.45; }

.barchords {
  display: grid;
  gap: 8px;
  /* share of the row set by --gridw (the draggable splitter); wraps to full
     width on narrow screens via the min-width */
  flex: 0 1 var(--gridw, 50%);
  min-width: 320px;
}
/* discreet vertical splitter between the grid and the lyrics */
.colgrip {
  flex: none; width: 7px; align-self: stretch; cursor: col-resize;
  background: linear-gradient(to right, transparent 3px, var(--border) 3px, var(--border) 4px, transparent 4px);
  border-radius: 2px; opacity: 0.6; transition: opacity .1s;
  touch-action: none;
}
.colgrip:hover { opacity: 1;
  background: linear-gradient(to right, transparent 3px, var(--accent) 3px, var(--accent) 4px, transparent 4px); }
.bar {
  display: flex;
  align-items: stretch;
  gap: 3px;
  position: relative;
  /* minimal wrapper: a few px of padding is the only frame; the tiles carry the
     colour. Highlight states (playing/loop/annotated) show as a thin ring. */
  padding: 2px;
  min-height: 46px;
  background: transparent;
  border-radius: 8px;
}
/* the screen chips are the flex children of .bar */
.bar-screen { display: contents; }
/* solid degree-coloured tile; background + text colour come from tileStyle() */
.chip {
  flex: 1 1 0;
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 3px;
  font-size: 17px;
  font-weight: 800;
  line-height: 1;
  padding: 6px 5px;
  border-radius: 6px;
  white-space: nowrap;
  cursor: default;
  box-shadow: inset 0 -3px 0 rgba(0, 0, 0, 0.18);
}
/* multiple chords in a bar: shrink to fit the proportional cells, drop degree */
.chip.multi {
  font-size: 13px;
  font-weight: 700;
  padding: 4px 3px;
  min-width: 0;
  box-shadow: inset 0 -2px 0 rgba(0, 0, 0, 0.18);
}
/* the chord currently sounding inside a multi-chord bar: red ring to follow the
   progression within the already-red-outlined bar */
.chip.now {
  box-shadow: inset 0 0 0 2px #ff2f2f, inset 0 -2px 0 rgba(0, 0, 0, 0.18);
}
/* clip the name only (not the chip) so the hover popover can still escape */
.chip.multi .chip-name {
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
}
/* compact degree badge inside a split (2-chord) bar */
.chip.multi .chip-deg {
  font-size: 9px;
  padding: 1px 5px;
}
/* the roman-numeral degree: a legible plate on the tile (currentColor = text) */
.chip-deg {
  font-size: 12px;
  font-weight: 800;
  letter-spacing: .04em;
  line-height: 1;
  padding: 2px 7px;
  border-radius: 999px;
  background: color-mix(in srgb, currentColor 18%, transparent);
  font-variant-numeric: tabular-nums;
}
.chip.empty {
  color: var(--muted);
  background: transparent;
  box-shadow: none;
  font-weight: 400;
  font-size: 22px;
  line-height: 1;
}
/* hover popover (teleported to body): opaque panel above the hovered cell, fixed
   to the viewport so it escapes the sticky transport's stacking context. */
.chord-float {
  position: fixed;
  transform: translate(-50%, -100%);
  z-index: 9999;
  pointer-events: auto; /* interactive: it carries the Edit-fingering button */
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 6px 8px;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.4);
}
.chord-float .annot-text { color: var(--fg); font-size: 12px; margin-bottom: 4px; max-width: 220px; white-space: pre-wrap; }
.chord-float .pop-deg { text-align: center; font-size: 13px; font-weight: 800; letter-spacing: .04em; color: var(--fg); margin-bottom: 3px; }
.chord-float .pop-edit {
  display: block; width: 100%; margin-top: 6px;
  font-size: 11px; padding: 3px 6px; border-radius: 6px;
  border: 1px solid var(--border); background: var(--bg); color: var(--fg); cursor: pointer;
}
.chord-float .pop-edit:hover { border-color: var(--accent); color: var(--accent); }

/* scale strip + chord strip */
h3 {
  color: var(--muted);
  font-size: 12px;
  text-transform: uppercase;
  letter-spacing: 0.5px;
  margin: 0 0 8px;
}
/* foldable strip header */
h3.fold {
  cursor: pointer; user-select: none;
  display: inline-flex; align-items: center; gap: 6px;
}
h3.fold .caret { display: inline-block; transition: transform .15s; font-size: 10px; }
h3.fold.open .caret { transform: rotate(90deg); }
.scale {
  margin: 18px 0 24px;
}
.chords {
  display: block;
  margin: 18px 0 30px;
}
.scale-row,
.chords-row {
  display: flex;
  flex-wrap: wrap;
  gap: 14px;
}
.scale-chord {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
}
.scale-chord .roman,
.song-chord .roman {
  font-size: 13px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  color: var(--fg);
}
.song-chord {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
}
/* fingering-override edit: a clear little button in the box's top-right,
   revealed on hover (always shown once a chord is overridden). Solid card chip +
   border + shadow so it reads as a button on top of the diagram. */
.chord-edit {
  position: absolute;
  top: -4px;
  right: -4px;
  z-index: 2;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  padding: 0;
  font-size: 12px;
  line-height: 1;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--card);
  color: var(--fg);
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.3);
  cursor: pointer;
  opacity: 0;
  transition: opacity .12s;
}
.song-chord:hover .chord-edit { opacity: 1; }
.chord-edit:hover { border-color: var(--accent); color: var(--accent); }
.pill.fmt { font-weight: 600; letter-spacing: .5px; }

.chord-edit.on {
  opacity: 1;
  color: var(--accent);
  border-color: var(--accent);
}

/* annotations */
.bar.annotated {
  box-shadow: inset 0 0 0 1.5px color-mix(in srgb, var(--accent) 45%, transparent);
}
.bar.playing {
  outline: 3px solid #ff2f2f;
  outline-offset: 1px;
  box-shadow: 0 0 9px rgba(255, 47, 47, 0.55);
  border-radius: 8px;
}
/* start bar (click-to-set play position) draws no ring of its own — the red
   .playing outline already marks the current bar; a second yellow ring on the
   same bar just read as noise. */
.bar.pick { cursor: pointer; user-select: none; }
.bar.pick:hover { background: color-mix(in srgb, var(--fg) 10%, transparent); }
/* loop region (committed) + live drag selection */
.bar.loop { background: color-mix(in srgb, var(--accent) 18%, transparent); }
.bar.loopsel { background: color-mix(in srgb, var(--accent) 30%, transparent); }
.linkbtn {
  background: none; border: none; padding: 0; margin-left: 4px;
  color: var(--accent); cursor: pointer; font: inherit; text-decoration: underline;
}

/* per-section "mark audio time" button, lives in the section header */
.section h2 .sec-mark {
  font-size: 11px; text-transform: none; letter-spacing: 0; font-weight: 500;
  padding: 2px 8px; margin-left: 8px; vertical-align: middle; cursor: pointer;
  color: var(--muted); background: transparent;
  border: 1px solid var(--border); border-radius: 7px;
  font-variant-numeric: tabular-nums;
}
.section h2 .sec-mark:hover:not(:disabled) { color: var(--fg); background: var(--border); }
.section h2 .sec-mark:disabled { opacity: .4; cursor: not-allowed; }
.section h2 .sec-mark.marked { color: var(--accent); border-color: var(--accent); }

/* the whole transport (bar + open config panels) sticks together below the
   app header, so the panel stays attached to the floating bar while scrolling. */
/* transport: a static full-width block pinned to the BOTTOM of the viewport
   (bar at the very bottom, config panels stacked above it, scrolling as one
   block when they get tall). */
.transport {
  position: fixed; bottom: 0; left: 0; right: 0; z-index: 30;
  margin: 0; border-radius: 0;
  max-height: 82vh; overflow-y: auto;
  display: flex; flex-direction: column-reverse;
  box-shadow: 0 -10px 30px rgba(0, 0, 0, 0.45);
}
.playbar {
  display: flex; align-items: center; gap: 16px; flex-wrap: wrap;
  padding: 10px 16px 12px;
  /* frosted glass (the colour the user preferred): translucent card + blur */
  background: color-mix(in srgb, var(--card) 82%, transparent);
  backdrop-filter: blur(9px); -webkit-backdrop-filter: blur(9px);
  border: none; border-top: 2px solid var(--modec, var(--border)); border-radius: 0;
  font-size: 13px; color: var(--muted);
}
/* mode color coding: the top edge + active segment buttons take the tint of
   the playback source (midi/track) and the view (chords/tab); the classic
   transport buttons stay neutral. */
.playbar.mode-midi { --modec: color-mix(in srgb, var(--deg-3) 70%, var(--border)); }
.playbar.mode-track { --modec: color-mix(in srgb, var(--deg-1) 70%, var(--border)); }
.playbar.view-chords { --viewc: var(--deg-2); } /* purple */
.playbar.view-tab { --viewc: var(--deg-4); }
/* strips docked above the bar (tab track picker, metronome settings) */
.secstrip {
  display: flex; align-items: center; gap: 8px; flex-wrap: wrap;
  padding: 6px 16px;
  background: color-mix(in srgb, var(--card) 88%, transparent);
  backdrop-filter: blur(9px); -webkit-backdrop-filter: blur(9px);
  border-top: 1px solid var(--border);
  font-size: 12px; color: var(--muted);
}
/* clearance so the page content can scroll out from under the fixed bar */
.transport-clearance { height: 150px; }
/* compact tempo stepper in the bar: [-] 112 [+] (↺) */
.playbar .tempo { display: inline-flex; align-items: center; gap: 4px; color: var(--fg); }
.playbar .tempo input {
  width: 46px; text-align: center; background: var(--bg); color: var(--fg);
  border: 1px solid var(--border); border-radius: 6px; padding: 3px 4px;
  font-variant-numeric: tabular-nums; -moz-appearance: textfield;
}
.playbar .tempo input::-webkit-outer-spin-button,
.playbar .tempo input::-webkit-inner-spin-button { -webkit-appearance: none; margin: 0; }
.playbar .tempo .tstep {
  width: 24px; height: 24px; padding: 0; border-radius: 6px;
  border: 1px solid var(--border); background: var(--bg); color: var(--fg);
  font-size: 16px; line-height: 1; cursor: pointer;
}
.playbar .tempo .tstep:hover { background: var(--border); }
.playbar .tempo .treset { background: transparent; border: none; color: var(--muted); cursor: pointer; padding: 2px; font-size: 14px; }
.playbar .tempo .treset:hover { color: var(--fg); }
/* live transport readout (current bar + elapsed / total time) */
/* timecode: white squarish monospace in a dark inset box */
.playbar .ptime {
  display: inline-flex; align-items: baseline; gap: 8px; white-space: nowrap;
  font-family: 'Share Tech Mono', ui-monospace, "SF Mono", Menlo, Consolas, monospace;
  font-variant-numeric: tabular-nums;
  padding: 4px 10px; border-radius: 6px;
  background: #0b0c10; border: 1px solid #34383f;
  box-shadow: inset 0 1px 3px rgba(0, 0, 0, 0.6);
  color: #f2f3f5;
}
.playbar .ptime .tc-bar { font-weight: 700; color: #fff; }
.playbar .ptime .tc-beat { font-weight: 400; color: #9aa0aa; font-size: 0.85em; }
.playbar .ptime .tc-bar::before { content: "▌"; opacity: 0.4; margin-right: 3px; }
.playbar .ptime .tc-dur { color: #8b909a; }
/* vertical separator between the floating bar's sections */
.playbar .vsep { width: 1px; align-self: stretch; background: var(--border); margin: 0 4px; flex: none; }
.masterrow .mrgroup { display: inline-flex; align-items: center; gap: 6px; flex: none; }
/* round transport buttons: back / play / stop — play is the big one */
.masterrow .transportg { gap: 8px; }
.masterrow .transportg .pmode.ico {
  width: 36px; height: 36px; padding: 0; border-radius: 50%;
  display: inline-flex; align-items: center; justify-content: center;
  border: 1px solid var(--border);
}
.masterrow .transportg .play {
  width: 48px; height: 48px; min-width: 48px; padding: 0; border-radius: 50%;
  display: inline-flex; align-items: center; justify-content: center;
}
.masterrow .transportg .play svg { width: 22px; height: 22px; display: block; }
/* tempo section on the top row: count-in + metronome + bpm stepper + snapshots */
.playbar .temposec { display: inline-flex; align-items: center; gap: 8px; min-width: 0; }
.playbar .temposec .tempotabs { flex-wrap: nowrap; min-width: 0; overflow-x: auto; }
.playbar .temposec .ttab { flex: none; }
/* segmented MIDI|Track and Chords|Tab toggle */
.playbar .segtoggle { display: inline-flex; border: 1px solid var(--border); border-radius: 7px; overflow: hidden; }
.playbar .segtoggle button { border: none; border-radius: 0; padding: 5px 11px; color: var(--muted); background: transparent; }
.playbar .segtoggle button + button { border-left: 1px solid var(--border); }
.playbar .segtoggle button.on { background: var(--accent); color: #1a1a1a; font-weight: 600; }
.playbar .segtoggle button:disabled { color: var(--muted); opacity: 0.4; cursor: not-allowed; }
/* active segment tinted by what it selects (source / view) */
.playbar .seg-src button.on { background: var(--modec, var(--accent)); color: #14161a; }
.playbar .seg-view button.on { background: var(--viewc, var(--accent)); color: #14161a; }
.playbar .segtoggle button:not(.on):not(:disabled):hover { background: var(--border); }
/* sober ghost buttons */
.playbar button {
  background: transparent; border: 1px solid transparent; border-radius: 7px;
  padding: 5px 9px; color: var(--fg); transition: background .12s, border-color .12s, color .12s;
}
.playbar button:hover:not(:disabled) { background: var(--border); border-color: transparent; }
.playbar .play {
  background: var(--accent); color: #1a1a1a; font-weight: 600; border: none; min-width: 84px;
}
.playbar .play:hover:not(:disabled) { filter: brightness(1.08); background: var(--accent); }
.playbar .play.loading { cursor: progress; }
.playbar .play .spinner { width: 18px; height: 18px; display: block; animation: spin .8s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
.playbar .pmode.on { color: var(--fg); }
/* pill toggles (Metronome / Scroll) */
.playbar .toggle { border: 1px solid var(--border); border-radius: 14px; padding: 4px 12px; color: var(--muted); }
.playbar .toggle::before {
  content: ''; display: inline-block; width: 8px; height: 8px; border-radius: 50%;
  background: var(--muted); margin-right: 7px; vertical-align: middle; transition: background .12s;
}
.playbar .toggle.on { color: var(--fg); border-color: var(--accent); background: transparent; }
.playbar .toggle.on::before { background: var(--accent); }
.playbar .toggle:hover { background: var(--border); }
.playbar .ico { display: inline-flex; align-items: center; justify-content: center; padding: 5px; color: var(--muted); }
.playbar .ico:hover { color: var(--fg); background: var(--border); }
.playbar .ico.on { color: var(--fg); }
.playbar .ico svg { width: 18px; height: 18px; display: block; }
.playbar .help { margin-left: 2px; }
.playbar label { display: flex; align-items: center; gap: 5px; }
.playbar .spacer { flex: 1; }
.playbar .hint { font-size: 11px; opacity: 0.7; }
/* source toggle (Synth | Track) */
.playbar .src { display: inline-flex; border: 1px solid var(--border); border-radius: 7px; overflow: hidden; }
.playbar .src button { border: none; border-radius: 0; padding: 5px 12px; color: var(--muted); }
.playbar .src button:hover { background: var(--border); }
.playbar .src button.on { background: var(--accent); color: #1a1a1a; font-weight: 600; }

/* config panels (synth / metronome / backing track) */
.cfgpanel {
  display: flex; flex-direction: column; gap: 8px;
  width: auto; box-sizing: border-box;
  margin: 0; padding: 10px 12px;
  border: none; border-top: 1px solid var(--border);
  background: var(--card);
  font-size: 12px; color: var(--muted);
}
.cfgpanel .col-title { color: var(--fg); font-weight: 600; }
/* shared metronome panel: volume + click pattern on one row */
/* tempo snapshot tabs */
.tempotabs { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; }
.ttab {
  --c: var(--accent); /* per-snapshot color set inline */
  display: inline-flex; align-items: center; gap: 5px;
  padding: 3px 9px; border: 1px solid color-mix(in srgb, var(--c) 45%, var(--border)); border-radius: 999px;
  background: var(--bg); color: color-mix(in srgb, var(--c) 70%, var(--muted)); cursor: pointer; font-size: 12px;
}
.ttab.on { background: var(--c); color: #1a1a1a; font-weight: 600; border-color: var(--c); }
.ttab.add { font-weight: 700; }
.ttab .tdel { cursor: pointer; opacity: 0.7; }
.ttab .tdel:hover { opacity: 1; }
.ttab .tdel.disabled { pointer-events: none; opacity: 0.3; }
.tempotabs .spdpct { margin-left: auto; }
/* backing panel: mixer/controls left, section markers right (uses the width) */
.tpanel-body { display: flex; gap: 28px; align-items: flex-start; flex-wrap: wrap; }
.tpanel-main { display: flex; flex-direction: column; gap: 8px; }
/* tidy text fields (offset ms / tempo bpm) — no number-spinner arrows */
.txtfield {
  width: 72px; padding: 4px 9px; border: 1px solid var(--border); border-radius: 7px;
  background: var(--bg); color: var(--fg); font: inherit; text-align: right;
}
.txtfield:focus { outline: none; border-color: var(--accent); }
.cfgpanel .trow.fields label { display: inline-flex; align-items: center; gap: 6px; }
.cfgpanel .regopt select { background: var(--bg); color: var(--fg); border: 1px solid var(--border); border-radius: 6px; padding: 3px 6px; }
/* name | slider | value, one control per row */
.cfgpanel label { display: grid; grid-template-columns: 78px 1fr 52px; align-items: center; gap: 10px; }
.cfgpanel label > input[type='range'] { width: 100%; }
.cfgpanel label > select { justify-self: start; }
.cfgpanel .beats { display: flex; align-items: center; gap: 10px; }
.cfgpanel .pname { color: var(--muted); width: 78px; }
.cfgpanel .small { font-size: 11px; margin: 0; }
.cfgpanel .beatrow { display: flex; gap: 5px; flex-wrap: wrap; }
.cfgpanel .beat { width: 28px; height: 28px; padding: 0; font-size: 12px; font-variant-numeric: tabular-nums; }
.cfgpanel .beat.m0 { opacity: 0.4; }
.cfgpanel .beat.m1 { color: var(--fg); border-color: var(--fg); }
.cfgpanel .beat.m2 { color: var(--accent); border-color: var(--accent); font-weight: 700; }
.cfgpanel audio { width: 100%; max-width: 520px; height: 32px; }
/* mixer: master bus row on top, per-stem rows below; columns kept aligned with a
   shared grid template so every volume slider / % lines up vertically */
.cfgpanel .mixer { display: flex; flex-direction: column; gap: 4px; max-width: 520px; }
.cfgpanel .stem {
  display: grid; align-items: center; gap: 6px; padding: 2px 4px; border-radius: 6px;
  grid-template-columns: 18px 24px 24px 36px 110px 1fr 38px 22px;
}
.cfgpanel .stem.master { background: color-mix(in srgb, var(--accent) 9%, transparent); padding-bottom: 4px; }
.cfgpanel .stem.drop { outline: 1px dashed var(--accent); outline-offset: -1px; }
.cfgpanel .stem .grip { cursor: grab; color: var(--muted); user-select: none; font-size: 13px; text-align: center; }
.cfgpanel .stem .grip:active { cursor: grabbing; }
.cfgpanel .stem .grip.ghost { cursor: default; }
.cfgpanel .stem .mutebtn { padding: 1px 4px; font-size: 12px; line-height: 1; }
.cfgpanel .stem .mutebtn.muted { opacity: 0.45; }
.cfgpanel .stem .stem-name { font-size: 12px; padding: 2px 5px; min-width: 0; }
/* name pill: colored tag, click to edit */
.cfgpanel .stem .pill {
  display: inline-flex; align-items: center; cursor: pointer; justify-self: start;
  padding: 2px 10px; border-radius: 999px; color: #fff; font-size: 12px; font-weight: 600;
  white-space: nowrap; max-width: 100%; overflow: hidden; text-overflow: ellipsis;
}
.cfgpanel .stem .pill.master-pill { background: var(--muted); cursor: default; letter-spacing: 0.5px; }
.cfgpanel .stem .stem-vol { width: 100%; }
.cfgpanel .stem .vpct { text-align: right; font-variant-numeric: tabular-nums; }
.cfgpanel .stem .del { color: var(--muted); padding: 1px 4px; }
.cfgpanel .stem .del:hover { color: var(--accent); }
.cfgpanel .stem .del.ghost { cursor: default; }
/* master seek bar: own line under the master row, spanning all columns */
.cfgpanel .stem .seekrow { grid-column: 1 / -1; display: flex; align-items: center; gap: 8px; margin-top: 2px; }
.cfgpanel .stem .seekrow .seek { flex: 1; }
.cfgpanel .stem .seekrow .seektime { white-space: nowrap; font-variant-numeric: tabular-nums; }
.cfgpanel audio.hidden { display: none; }
.cfgpanel .trow { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.cfgpanel .trow input[type='number'] { width: 70px; }
.cfgpanel .trow .danger { margin-left: auto; }
.cfgpanel .markers { display: flex; flex-direction: column; gap: 4px; }
.cfgpanel .mrow { display: grid; grid-template-columns: 150px 60px 60px auto; align-items: center; gap: 10px; }
.cfgpanel .mhead { font-size: 11px; }
.cfgpanel .mname { color: var(--fg); }
.cfgpanel .mtime { font-variant-numeric: tabular-nums; }
.cfgpanel .mbtns { display: flex; gap: 6px; }
.cfgpanel .mbtns button { font-size: 12px; padding: 2px 8px; }
.cfgpanel .mbtns .del { color: var(--muted); }
.loadtrack { cursor: pointer; }
.loadtrack.disabled { opacity: .4; cursor: not-allowed; }
.midi-badge { font-size: 10px; font-weight: 700; letter-spacing: .5px; border: 1px solid currentColor; border-radius: 4px; padding: 1px 4px; }
.midi-err { color: #e2555a; font-size: 12px; }
/* on/off toggle button (humanizer) */
.toggle { padding: 3px 10px; border: 1px solid var(--border); background: var(--bg); color: var(--muted); border-radius: 7px; cursor: pointer; font-size: 12px; }
.toggle.on { border-color: var(--accent); color: var(--accent); }
.toggle:disabled { opacity: .4; cursor: not-allowed; }
/* compact icon button (trashbin remove) */
.iconbtn { padding: 3px 8px; border: 1px solid var(--border); background: var(--bg); border-radius: 7px; cursor: pointer; font-size: 14px; line-height: 1; }
.iconbtn:hover:not(:disabled) { background: var(--border); }
.iconbtn.danger:hover:not(:disabled) { border-color: #e2555a; }
.iconbtn:disabled { opacity: .4; cursor: not-allowed; }
/* colour | M | S | VU | instrument | octave | volume | pan | reverb | chorus */
.midi-mixer, .midi-headrow { max-width: 940px; }
.midi-mixer { display: flex; flex-direction: column; gap: 2px; }
/* every column is fixed or 1fr (never content-`auto`) so empty cells on the drum
   row don't collapse and misalign it. track + instrument share the flexible space. */
.midi-mixer .mrow, .midi-headrow { display: grid; grid-template-columns: 18px 24px 24px 30px minmax(64px, 0.7fr) minmax(200px, 2.6fr) 56px minmax(80px, 1fr) 26px 26px 26px 104px; gap: 7px; align-items: center; }
.midi-mixer .chreset { color: var(--muted); }
.midi-mixer .chreset:hover { color: var(--fg); }
/* pedal FX button + its settings row */
.midi-mixer .fxbtn { font-size: 10px; letter-spacing: .3px; }
.midi-mixer .fxbtn.open { border-color: var(--accent); }
.midi-mixer .fxrow { display: flex; flex-direction: column; gap: 8px; padding: 8px 10px; margin: 0 0 2px 42px;
  background: var(--bg); border: 1px solid var(--border); border-radius: 8px; }
/* pedal cards in signal-chain order: header toggle on top, knobs below */
.midi-mixer .fxpedals { display: flex; align-items: stretch; gap: 8px; flex-wrap: nowrap;
  overflow-x: auto; padding-bottom: 4px; }
.midi-mixer .fxpedal { display: inline-flex; flex-direction: column; align-items: stretch; gap: 6px;
  padding: 6px 8px 5px; min-width: 74px; flex: 0 0 auto;
  border: 1px solid var(--border); border-radius: 8px; opacity: 0.55; background: var(--card); }
.midi-mixer .fxpedal.on { opacity: 1; border-color: color-mix(in srgb, var(--accent) 45%, var(--border)); }
.midi-mixer .fxhead { border: none; border-radius: 6px; padding: 2px 8px; cursor: pointer;
  font-size: 11px; font-weight: 700; letter-spacing: .3px; text-align: center;
  background: color-mix(in srgb, var(--border) 55%, transparent); color: var(--muted); }
.midi-mixer .fxpedal.on .fxhead { background: var(--accent); color: #1a1a1a; }
/* type selector inside a pedal card (mod type, reverb type) */
.midi-mixer .fxtsel { background: var(--bg); color: var(--fg); border: 1px solid var(--border);
  border-radius: 6px; padding: 1px 3px; font-size: 10px; text-align: center; }
.midi-mixer .fxknobs { display: flex; justify-content: center; gap: 10px; }
.midi-mixer .fxrow .fxk { display: inline-flex; flex-direction: column; align-items: center; gap: 2px; }
.midi-mixer .fxrow .fxk b { font-size: 10px; color: var(--muted); font-weight: 600; }
/* channel presets picker (instrument + fx bundles, global) */
.midi-mixer .fxpresets { display: inline-flex; align-items: center; gap: 6px; margin-left: auto; }
.midi-mixer .fxpresets .fxpsel { max-width: 150px; background: var(--bg); color: var(--fg);
  border: 1px solid var(--border); border-radius: 6px; padding: 2px 5px; font-size: 12px; }
.midi-mixer .fxpresets .del { border: none; background: none; color: var(--muted); cursor: pointer; }
.midi-mixer .fxpresets .del:hover { color: #e2555a; }
/* colored track-name pill + drag grip, like the backing stems */
.midi-mixer .grip { cursor: grab; color: var(--muted); user-select: none; text-align: center; font-size: 13px; }
.midi-mixer .grip:active { cursor: grabbing; }
.midi-mixer .mrow.drop { outline: 1px dashed var(--accent); outline-offset: -1px; }
.midi-mixer .pill { padding: 2px 8px; border-radius: 10px; color: #fff; font-size: 12px; line-height: 1.4;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
/* track-colour dot, shared look with the backing-stem colour pill */
.cdot { width: 10px; height: 10px; border-radius: 50%; }
.midi-mixer .mrow { padding: 2px 0; }
.midi-mixer .minst { background: var(--bg); color: var(--fg); border: 1px solid var(--border); border-radius: 6px; padding: 2px 4px; font-size: 12px; max-width: 100%; }
/* instrument button: looks like the old select, opens the fuzzy-search modal */
.midi-mixer .minst-btn { cursor: pointer; text-align: left; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 3px 6px; }
.midi-mixer .minst-btn:hover { border-color: var(--accent); }
/* instrument picker modal (fuzzy search over GM + all soundfonts) */
.inst-box { width: min(440px, 94vw); }
.inst-search { margin: 10px 12px 6px; padding: 7px 10px; font-size: 14px;
  background: var(--bg); color: var(--fg); border: 1px solid var(--border); border-radius: 8px; outline: none; }
.inst-search:focus { border-color: var(--accent); }
.inst-list { list-style: none; margin: 0 0 8px; padding: 0 6px; overflow-y: auto; }
.inst-list .inst-item { display: flex; align-items: center; gap: 8px; width: 100%; text-align: left;
  padding: 6px 8px; border: none; border-radius: 7px; background: none; color: var(--fg);
  font-size: 13px; cursor: pointer; }
.inst-list .inst-item.sel { background: color-mix(in srgb, var(--accent) 16%, transparent); }
.inst-list .inst-item.cur { color: var(--accent); font-weight: 600; }
.inst-list .inst-font { flex: none; min-width: 42px; padding: 1px 6px; border-radius: 8px; text-align: center;
  font-size: 10px; color: var(--muted); border: 1px solid var(--border); background: var(--bg); }
.inst-list .inst-tags { margin-left: auto; font-size: 10px; color: var(--muted); font-style: italic;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 40%; }
.inst-list .inst-item.preset .inst-font { color: var(--accent); border-color: color-mix(in srgb, var(--accent) 50%, var(--border)); }
.inst-list .inst-star { margin-left: auto; padding: 0 3px; color: var(--muted); opacity: 0; font-size: 13px; }
.inst-list .inst-tags + .inst-star, .inst-list .inst-item.preset .inst-star { margin-left: 6px; }
.inst-list .inst-item:hover .inst-star, .inst-list .inst-item.sel .inst-star { opacity: 0.6; }
.inst-list .inst-star.on { opacity: 1 !important; color: var(--accent); }
.midi-mixer .moct { display: inline-flex; align-items: center; gap: 3px; font-size: 11px; color: var(--muted); }
.midi-mixer .moct button { width: 18px; height: 18px; padding: 0; line-height: 1; border: 1px solid var(--border); background: var(--bg); color: var(--fg); border-radius: 4px; cursor: pointer; }
.midi-mixer .moct button:disabled { opacity: .3; cursor: default; }
.midi-mixer .moct b { min-width: 12px; text-align: center; }
.midi-headrow { font-size: 10px; color: var(--muted); text-transform: uppercase; letter-spacing: .3px; padding: 2px 0; }
.midi-headrow span { text-align: center; }
/* VU meter — shared by the MIDI and backing-track mixers */
.vu { display: inline-block; width: 34px; height: 8px; border-radius: 3px; background: var(--border); overflow: hidden; }
/* full-width bar scaled from the left by paintVU: transform is composited, so the
   per-frame level update never triggers a layout reflow (a width animation did,
   and the reflow made an open FX preset dropdown flicker during playback). */
.vu .vu-fill { display: block; width: 100%; height: 100%; transform-origin: left center; transform: scaleX(0); background: linear-gradient(90deg, var(--deg-1), var(--accent)); transition: transform .05s linear; }
.midi-mixer .mname { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.midi-mixer .mrow.off .mname { opacity: .4; }
.midi-mixer .mvol { width: 100%; }
/* MP3 channel override control (per MIDI mixer row) */
.midi-mixer .movr { display: inline-flex; align-items: center; min-width: 0; }
/* round + button that opens the audio-track picker */
.midi-mixer .ovr-add { display: inline-flex; align-items: center; justify-content: center; flex: none;
  width: 22px; height: 22px; border: 1px dashed var(--border); border-radius: 50%; background: none;
  color: var(--muted); font-size: 15px; line-height: 1; cursor: pointer; transition: color .1s, border-color .1s, transform .1s; }
.midi-mixer .ovr-add:hover:not(:disabled) { color: var(--accent); border-color: var(--accent); transform: scale(1.1); }
.midi-mixer .ovr-add:disabled { opacity: .35; cursor: default; }
/* bound-override tag: 🎵 name + remove × */
.midi-mixer .ovr-tag { display: inline-flex; align-items: center; gap: 4px; font-size: 11px; min-width: 0;
  padding: 1px 4px 1px 6px; border-radius: 10px; color: var(--accent);
  background: color-mix(in srgb, var(--accent) 14%, transparent);
  border: 1px solid color-mix(in srgb, var(--accent) 35%, transparent); }
.midi-mixer .ovr-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 110px; }
.midi-mixer .ovr-del { border: none; background: none; color: var(--accent); cursor: pointer; font-size: 14px; line-height: 1; padding: 0 1px; opacity: .7; }
.midi-mixer .ovr-del:hover { opacity: 1; color: #e2555a; }
.midi-mixer .ovr-del:disabled { opacity: .3; cursor: default; }
/* audio-override picker modal */
.ovr-modal { position: fixed; inset: 0; z-index: 1100; display: flex; align-items: center; justify-content: center;
  background: rgba(0, 0, 0, 0.5); backdrop-filter: blur(3px); }
.ovr-modal-box { width: min(360px, 92vw); max-height: 70vh; display: flex; flex-direction: column;
  background: var(--card); border: 1px solid var(--border); border-radius: 12px; overflow: hidden;
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.45); }
.ovr-modal-head { display: flex; align-items: center; padding: 12px 14px; font-weight: 600; color: var(--fg);
  border-bottom: 1px solid var(--border); }
.ovr-modal-x { margin-left: auto; background: none; border: none; color: var(--muted); font-size: 20px; line-height: 1; cursor: pointer; }
.ovr-modal-x:hover { color: var(--fg); }
.ovr-modal-list { list-style: none; margin: 0; padding: 6px; overflow-y: auto; display: flex; flex-direction: column; gap: 2px; }
.ovr-modal-list button { display: flex; align-items: center; gap: 8px; width: 100%; text-align: left;
  background: none; border: none; color: var(--fg); font-size: 14px; padding: 9px 10px; border-radius: 8px; cursor: pointer; }
.ovr-modal-list button:hover { background: color-mix(in srgb, var(--accent) 12%, transparent); }
.ovr-modal-list .dot { width: 10px; height: 10px; border-radius: 50%; flex: none; }
.ovr-modal-empty { color: var(--muted); font-size: 13px; padding: 12px 10px; }
/* M / S channel buttons — shared by the MIDI and backing-track mixers */
.chbtn {
  width: 24px; height: 22px; padding: 0; border-radius: 6px; cursor: pointer;
  border: 1px solid var(--border); background: var(--bg); color: var(--muted); font-size: 12px; font-weight: 600;
}
.chbtn:hover { color: var(--fg); }
.chbtn.on { color: var(--fg); border-color: var(--fg); background: var(--border); }
.midi-mixer .mutebtn, .midi-mixer .solobtn {
  background: transparent; border: 1px solid var(--border); border-radius: 6px;
  padding: 2px 8px; color: var(--muted); cursor: pointer; font-size: 12px;
}
.midi-mixer .mutebtn.muted { color: #e2555a; border-color: #e2555a; }
.midi-mixer .solobtn:hover { color: var(--fg); }
.playbar button:disabled,
.cfgpanel button:disabled,
.cfgpanel input:disabled,
.chord-edit:disabled { opacity: .4; cursor: not-allowed; }
.annot-btn:disabled:not(.has) { opacity: .4; cursor: not-allowed; }
.annot-btn {
  position: absolute;
  top: 2px;
  right: 2px;
  padding: 0;
  background: none;
  border: none;
  color: var(--muted);
  opacity: 0;
  cursor: pointer;
  line-height: 0;
}
.annot-btn svg { width: 11px; height: 11px; display: block; }
.bar:hover .annot-btn { opacity: .45; }
.bar:hover .annot-btn:hover { opacity: 1; }
.annot-btn.has { opacity: 1; color: var(--accent); }
.annot-pop {
  position: absolute;
  top: calc(100% + 4px);
  left: 0;
  z-index: 30;
  min-width: 210px;
  max-width: 280px;
  padding: 10px;
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: 8px;
  box-shadow: 0 6px 20px rgba(0, 0, 0, 0.4);
  text-align: left;
}
.annot-text {
  font-size: 13px;
  white-space: pre-wrap;
  margin-bottom: 6px;
}
.annot-row {
  display: flex;
  flex-direction: column;
  gap: 3px;
  margin-bottom: 6px;
}
.annot-row label {
  font-size: 11px;
  color: var(--muted);
}
.annot-row input,
.annot-row textarea {
  font-size: 13px;
  width: 100%;
}
.annot-actions {
  display: flex;
  gap: 6px;
  flex-wrap: wrap;
}
.annot-actions button {
  font-size: 12px;
  padding: 4px 8px;
}

/* editable marker time in the backing-track markers panel */
.cfgpanel .mtime-edit {
  width: 100%; min-width: 0; box-sizing: border-box;
  padding: 2px 5px; font: inherit; font-size: 12px; font-variant-numeric: tabular-nums;
  background: var(--bg); color: var(--fg); border: 1px solid var(--border); border-radius: 6px;
}
.cfgpanel .mtime-edit:focus { outline: none; border-color: var(--accent); }
.cfgpanel .mtime-edit:disabled { opacity: .5; cursor: not-allowed; }

/* phone: same bottom-pinned transport, simplified so everything fits.
   Row 1: selectors + tempo (snapshots hidden). Row 2: transport + follow +
   mute + timecode. Row 3: the seek waveform, full width. */
@media (max-width: 640px) {
  .playbar {
    gap: 6px 8px; padding: 6px 8px;
    padding-bottom: calc(6px + env(safe-area-inset-bottom));
    font-size: 12px;
  }
  .playbar .muted { display: none; }   /* loop info text */
  .playbar .spacer { display: none; }
  .playbar .vsep { display: none; }
  .playbar .help { display: none; }    /* keyboard shortcuts are desktop-only */
  .playbar .temposec { gap: 5px; }
  .playbar .temposec .tempotabs { display: none; } /* speed snapshots: desktop */
  .playbar .tempo input { width: 42px; }
  .playbar .segtoggle button { padding: 4px 8px; }
  .playbar .play { padding: 5px 12px; }
  .masterrow { gap: 6px 8px; padding-top: 4px; flex-wrap: wrap; }
  .masterrow .mrgroup { gap: 4px; }
  .masterrow .mrvol { display: none; } /* master volume: use the device keys */
  /* the seek bar (with its mute button) drops to its own full-width line */
  .masterrow .mr-play { flex: 1 1 100%; order: 5; }
  .masterrow .ptime.big { font-size: 13px; padding: 3px 8px; margin-left: auto; }
}
</style>
