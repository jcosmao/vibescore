<script setup>
import { computed, reactive, ref, watch, nextTick, onMounted, onUnmounted } from 'vue'
import ChordDiagram from './ChordDiagram.vue'
import SongNote from './SongNote.vue'
import FilesPanel from './FilesPanel.vue'
import VideoPanel from './VideoPanel.vue'
import Knob from './Knob.vue'
import UploadChip from './UploadChip.vue'
import { EQ_BANDS, EQ_RANGE } from '../playback/engine.js'
import TabView from './TabView.vue'
import TabTrackStrip from './TabTrackStrip.vue'
import SyncEditor from './SyncEditor.vue'
import WaveSeek from './WaveSeek.vue'
import TransportBar from './transport/TransportBar.vue'
import QueueButton from './QueueButton.vue'
import PedalBoard, { PEDAL_DEF } from './PedalBoard.vue'
import InstrumentPicker from './InstrumentPicker.vue'
import DefaultsPicker from './DefaultsPicker.vue'
import PlayButton from './transport/PlayButton.vue'
import IconToggle from './transport/IconToggle.vue'
import TempoStepper from './transport/TempoStepper.vue'
import MetronomeSettings from './transport/MetronomeSettings.vue'
import { midiBoot } from '../midiPlayer.js'
import { chordDegree, degreeRank, diatonicChords } from '../music.js'
import { useChordTiles } from '../chordTiles.js'
import { chordShape, transposeSong } from '../chordlib.js'
import { tuningLabel } from '../tuning.js'
import { usePlayer, player, keyOf, playSong } from '../player.js'
import { ui, toggleQuickMix } from '../ui.js'
import { SECTION_PALETTE, volPos, posVol, VOL_POS_MAX2, fmtDb, sigPulses } from '../playback/utils.js'
import { auth } from '../auth.js'
import {
  putAnnotation, deleteAnnotation, putChordOverride, deleteChordOverride, fetchTab, getPublicTab,
  requestPromote, cancelPromote, sfLoads, publishSong, setTrackPublished,
} from '../api.js'
import { showAlert, askConfirm, askPrompt } from '../dialog.js'
import Icon from '../components/Icon.vue'

// Renders the converted song JSON like reference/viewer.html: a chord-diagram
// strip, then one row per section (bar-chord grid aligned with its lyrics).
// Playback (synth/backing/metronome) lives in the usePlayback composable; the
// song note and lyrics-sync bar are their own components.
const props = defineProps({
  song: { type: Object, required: true },
  songId: { type: [String, Number], default: null },
  annotations: { type: Array, default: () => [] },
  note: { type: String, default: '' },
  myNote: { type: String, default: '' }, // the caller's private note (per-user pref)
  publicToken: { type: String, default: '' }, // set in the public read-only share view
})
const emit = defineEmits(['changed', 'save-note', 'save-my-note', 'transpose'])

// In the public share view everything is strictly read-only, regardless of the
// (possibly fail-open) global auth state.
const cw = computed(() => !props.publicToken && auth.canWrite)
const adm = computed(() => !props.publicToken && auth.admin)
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
      bars: (s.bars || []).map((b) => (b.inf_chords ? { ...b, chords: b.inf_chords, durs: b.inf_durs || [], track_voicings: b.inf_track_voicings } : b)),
    })),
  }
})

// Apply display transposition (semitones) to everything shown.
const view = computed(() => transposeSong(songForMode.value, props.song.transpose || 0))
const meta = computed(() => view.value.metadata || {})

// The note panel's own startNote/startMyNote back the Notes tab's add buttons.
const songNote = ref(null)
const trackFile = ref(null)
function startNote() { songNote.value?.startNote() }
function startMyNote() { songNote.value?.startMyNote() }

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

// Diagrams shown in a chip's popover: the bar's annotation override, else
// the chord's own (GP) diagram, else a standard library shape — inferred
// chords (Amaj7…) aren't in the file's dictionary but still get a diagram.
// `voicings` (optional) are the per-occurrence fingerings lifted from the tab at
// this exact spot, one per guitar track (identical ones merged, with their track
// names and tuning) — they win over the song-wide dictionary and the library
// shape, but a per-bar annotation override still wins over everything. A
// null/empty list falls through to the dictionary / library, so bars whose tab
// held no clear chord keep the default diagram.
function popDiagrams(bar, chord, voicings) {
  const a = annMap[bar]
  if (a && a.diagram) return [a.diagram]
  const c = chordMap.value[chord]
  // a user fingering override (Song chords ✎) is explicit — it wins over the
  // tab-lifted voicings everywhere the diagram is shown
  if (c && overriddenSet.value.has(chord)) return [{ name: chord, frets: c.frets, base_fret: c.base_fret }]
  if (voicings && voicings.length) {
    return voicings.map((v) => ({ name: chord, frets: v.frets, base_fret: v.base_fret || 0, tuning: v.tuning, tracks: v.tracks }))
  }
  if (c) return [{ name: chord, frets: c.frets, base_fret: c.base_fret }]
  const s = chordShape(chord)
  if (s) return [{ name: chord, frets: s.frets, base_fret: s.base_fret }]
  return []
}

// Chord popover, opened by a click on a chip / tab chord / tab note and closed
// by clicking it again or anywhere outside. Teleported to <body> so it escapes
// the sticky transport's stacking context (a plain z-index can't beat it).
// Positioned above the clicked element.
const chordPop = ref(null)
let popAnchor = null // element whose click opened the popover
// true when this click is on the open popover's own anchor: it closes instead
function togglePopAnchor(el) {
  if (chordPop.value && popAnchor === el) { closeChordPop(); return true }
  popAnchor = el
  return false
}
function closeChordPop() { chordPop.value = null; popAnchor = null }
function onDocPointerDown(e) {
  if (!chordPop.value) return
  if (e.target.closest('.chord-float') || (popAnchor && popAnchor.contains(e.target))) return
  closeChordPop()
}
onMounted(() => document.addEventListener('pointerdown', onDocPointerDown))
onUnmounted(() => document.removeEventListener('pointerdown', onDocPointerDown))
function showChordPop(ev, bar, chord, voicings) {
  if (playingHere.value) return // no popovers while following playback
  if (togglePopAnchor(ev.currentTarget)) return
  const diagrams = popDiagrams(bar, chord, voicings)
  const text = annMap[bar] && annMap[bar].text
  if (!diagrams.length && !text) return
  const r = ev.currentTarget.getBoundingClientRect()
  chordPop.value = {
    x: r.left + r.width / 2, y: r.top - 6, color: chordColor(chord), text,
    diagrams, hasFrets: diagrams.some((d) => d.frets),
    deg: degree(chord), editName: chord, bar,
    // per-bar voicing override edits that bar's annotation — only in the grid
    // (its bar editor isn't rendered in tab mode), on a saved untransposed song,
    // never in the public view
    canEdit: !tabMode.value && bar != null && props.songId != null && !props.song.transpose && !props.publicToken,
  }
}
// Edit the hovered chord's voicing for THIS BAR: open that bar's editor,
// pre-filled with the chord + its first shown voicing when the bar has none yet.
function editChordFromPop() {
  const p = chordPop.value
  if (!p || !p.canEdit || p.bar == null) return
  startEdit(p.bar)
  const a = annMap[p.bar]
  if (!a || !a.diagram) {
    const d = p.diagrams[0]
    form.name = p.editName
    form.frets = serializeFrets(d.frets)
    form.base = d.base_fret ? String(d.base_fret) : ''
  }
  closeChordPop()
  nextTick(() => {
    const el = document.querySelector(`[data-bar="${p.bar}"] .annot-pop`)
    if (el) el.scrollIntoView({ block: 'center', behavior: 'smooth' })
  })
}
// Tab mode: clicking a chord name shows the same diagram popover, using the
// bar number and per-occurrence tab voicings carried on the chordsByBar entry,
// so a bar's annotation diagram wins there too, as in the grid.
function onTabChordClick(ev, c) { showChordPop(ev, c.bar, c.name, c.voicings) }
// Tab mode: clicking a note of a stack shows the shape played right there, read
// off the tab itself. No annotation/dictionary fallback and no edit button —
// this is the score's own fingering at that beat, not the bar's named chord, so
// a bar holding two voicings of one chord shows each of them under its notes.
function onTabVoicingClick(ev, v) {
  if (playingHere.value) return
  if (togglePopAnchor(ev.currentTarget)) return
  const r = ev.currentTarget.getBoundingClientRect()
  chordPop.value = {
    x: r.left + r.width / 2, y: r.top - 6, color: chordColor(v.name), text: '',
    // the clicked note's own reading ("G#4 · b3 of Em"), which the native title
    // carries on single notes and this popover takes over inside a stack
    note: v.note,
    diagrams: [{ name: v.name || 'Voicing', frets: v.frets, base_fret: 0, tuning: v.tuning }],
    hasFrets: true, deg: degree(v.name), editName: v.name, bar: v.bar, canEdit: false,
  }
}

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
    showAlert(String(e))
  }
  if (openBar.value === bar) closeEdit()
}

async function removeAnn() {
  const bar = openBar.value
  try {
    await deleteAnnotation(props.songId, bar)
    delete annMap[bar]
  } catch (e) {
    showAlert(String(e))
  }
  if (openBar.value === bar) closeEdit()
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

// Notes / Videos / Scale / Chords share one tab bar. Clicking the open tab
// closes it. The last choice is remembered per device; with none stored, Notes
// opens when the song has a note and everything else starts closed, so the
// sheet stays high on the screen.
const SHEET_TAB_KEY = 'vibescore.songTab'
// files tab count: follows uploads/deletes in the panel, reset on a song swap
const filesCount = ref((props.song.attachments || []).length)
watch(() => props.song.attachments, (a) => { filesCount.value = (a || []).length })
const sheetTabs = computed(() => {
  const out = []
  if (props.songId != null) out.push({ id: 'notes', label: 'Notes' })
  if (props.songId != null || (props.publicToken && (props.song.videos || []).length)) {
    out.push({ id: 'videos', label: 'Videos', count: (props.song.videos || []).length })
  }
  if (props.songId != null || (props.publicToken && filesCount.value)) {
    out.push({ id: 'files', label: 'Files', count: filesCount.value })
  }
  if (scaleChords.value.length) out.push({ id: 'scale', label: 'Scale' })
  if (chordEntries.value.length) out.push({ id: 'chords', label: 'Chords' })
  return out
})
function defaultSheetTab() {
  let stored = null
  try { stored = localStorage.getItem(SHEET_TAB_KEY) } catch { /* storage blocked */ }
  if (stored === '' || sheetTabs.value.some((t) => t.id === stored)) return stored
  return props.songId != null && (props.note || props.myNote) ? 'notes' : ''
}
const sheetTab = ref(defaultSheetTab())
watch(() => props.songId, () => { sheetTab.value = defaultSheetTab() })
function toggleSheetTab(id) {
  sheetTab.value = sheetTab.value === id ? '' : id
  try { localStorage.setItem(SHEET_TAB_KEY, sheetTab.value) } catch { /* storage blocked */ }
}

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
    showAlert(String(e))
  }
  closeChordEdit()
}
async function resetChord(name) {
  try {
    await deleteChordOverride(props.songId, name)
    emit('changed')
  } catch (e) {
    showAlert(String(e))
  }
  closeChordEdit()
}

// Degree colour + filled chord tiles (theme-aware, minor-darkened, auto-contrast
// text) — see chordTiles.js.
const { tileStyle, chordColor } = useChordTiles(() => meta.value.key)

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
      // per-occurrence tab voicings, one list per chord (every guitar); null = fall back
      const voic = (b.track_voicings && b.track_voicings.length === ch.length) ? b.track_voicings : ch.map(() => null)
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
// The playback clock must NOT be read while rendering this component. songCur
// ticks every animation frame, and this template is the whole sheet — reading it
// here re-rendered every section, bar and chip 60 times a second, which on a
// phone lands on the bar change and stutters the audio with it. The seek bar
// gets a getter it calls from its own rAF (the pattern TabView already uses for
// its cursor), and the timecode goes through a computed whose value only
// changes once a second.
const curFn = () => songCur.value
const songCurText = computed(() => fmtTime(songCur.value))
const songDurText = computed(() => fmtTime(songDur.value))

// Transposition lives on the transport, beside the tempo: both are things you
// reach for mid-practice, and both shift what you hear. The value itself stays
// owned by the view (it persists it and the global player reads the same
// object), so this only asks.
const transposeNow = computed(() => (props.song && props.song.transpose) || 0)
function shiftTranspose(d) {
  emit('transpose', Math.max(-11, Math.min(11, transposeNow.value + d)))
}
// Transposing while the tab is open would leave it showing frets in the file's
// key with no way back to it — the Tab button is disabled from here on. Close
// it rather than stranding the reader on a view that is now wrong.
watch(transposeNow, (n) => { if (n !== 0 && tabMode.value) tabMode.value = false })

// The chip the playhead sits on, as a "<bar>:<index>" string. This exists to be
// COARSE: activeChipIdx reads playheadFrac, which ticks every animation frame,
// and calling it straight from the template made playheadFrac a render
// dependency of this (very large) component — the whole sheet re-rendered 60
// times a second during playback. As a computed returning a primitive, the
// render only re-runs when the sounding chip actually changes, a few times per
// bar. Cells are looked up by bar number rather than section/index so the
// computed does not depend on the loop position.
const cellByBar = computed(() => {
  const m = new Map()
  const secs = view.value.sections || []
  secs.forEach((s, si) => (s.bars || []).forEach((_b, bi) => {
    const cells = sectionCells.value[si]
    if (cells && cells[bi]) m.set(s.start_bar + bi, cells[bi])
  }))
  return m
})
const litChip = computed(() => {
  const bar = barHere.value
  if (!bar) return ''
  const cell = cellByBar.value.get(bar)
  if (!cell || !cell.chords || !cell.chords.length) return ''
  return bar + ':' + (cell.chords.length === 1 ? 0 : activeChipIdx(cell))
})

// --- playback (synth / backing track / metronome / transport) ------------- //
const {
  playing, source, trackBpm, tempo, tempoBase, tapTempo, metronome, autoscroll, countIn, refSig, startBar, currentBar,
  cfgOpen, fxEditing, songCur, songDur,
  songVol, setSongVol, songMuted, toggleSongMuted, seekSong,
  metroVol, clicks, cycleClick,
  cues, cuesOn, cueVol, cueEdit, cueDiv, toggleCue, clearCues,
  hasBacking, tracks, backingStems, overrideCandidates, offset, posText, markers, loading,
  start, setStart, indexToTime,
  bindOverride, unbindOverride, isOverrideTid,
  trackName, trackVol, trackMuted, setTrackVolume, toggleTrackMuted, renameTrack,
  trackSolo, toggleTrackSolo, trackLevels,
  moveTrack, colorFor,
  masterEq, resetEq,
  speed, tabs, activeVariant, selectVariant, addVariant, removeVariant,
  onLoadTrack, upload, removeTrack, markSection, clearMarker, setMarker,
  theoTime, fmtTime,
  audioPos, seekAudio, seekIndex, getBuffer, ensureBuffers, beatsPerBar, seekPeaks,
  sectionMarks, loopRange, loopFromRange, loopFromBars, jumpTo,
  hasMidi, midiLoading, midiErr, onLoadMidi, removeMidi, genMidi,
  midiChannels, midiLevels, toggleMidiMute, toggleMidiSolo, midiUnmuteAll,
  setMidiVolume, setMidiPan, setMidiOctave, setMidiProgram, gmInstruments, moveMidiChannel,
  setMidiPedal, resetMidiChannel,
  channelPresets, saveChannelPresetAs, renameChannelPreset, removeChannelPreset, applyChannelPreset,
  midiDirty, saveMidiMix,
  soundfontSel, loadSoundfonts, // font label + global default (no per-song switcher)
  soundfontCatalog, loadCatalog, setChannelInstrument, shortFont,
  loopEnabled, loopStart, loopEnd, hasLoop, setLoopRegion, clearLoop, toggleLoop,
  togglePlay, restart, stop, onBarClick,
  playheadFrac, currentBarIdx, flatBars, livePosIndex,
} = usePlayer()
// A rename lands in trackName first; the song's backing_tracks only catch up on reload.
const syncStems = computed(() => backingStems.value.map((t) => ({ ...t, name: trackName[t.id] || t.name })))

// Viewing ≠ playing: the global player holds ONE current song. This sheet follows
// the live transport (cursor, karaoke, the full bar + mixer) only when it IS the
// current song; otherwise it shows a static grid + a "▶ Play this" affordance, and
// the transport state we read belongs to whatever else is playing — so the cursor
// bindings are neutralised to avoid drawing a stray highlight from another song.
const isCurrent = computed(() => player.currentKey === keyOf(props.songId, props.publicToken))
// sound cues of the playing song, by written bar (see playback/cues.js)
const cueMap = computed(() => {
  const m = {}
  if (isCurrent.value) for (const c of cues.value) (m[c.bar] ||= []).push(c)
  return m
})
const cueEditHere = computed(() => isCurrent.value && cueEdit.value)
const cueSlots = (b) => sigPulses(b.sig) * cueDiv.value
// two pre-roll bars before the first one: cues pinned there are the count-in
const preBars = computed(() => {
  const first = (view.value.sections && view.value.sections[0] && view.value.sections[0].start_bar) || 1
  return [first - 2, first - 1]
})
const showPre = computed(() => cueEditHere.value || preBars.value.some((b) => cueMap.value[b]))
const cueAt = (bar, i, n) => (cueMap.value[bar] || []).some((c) => c.num * n === i * c.den)
const barHere = computed(() => (isCurrent.value ? currentBar.value : 0))
const startHere = computed(() => (isCurrent.value ? startBar.value : 0))
const playingHere = computed(() => isCurrent.value && playing.value)
// starting playback closes any chord popover and turns auto-scroll back on
watch(playingHere, (on) => { if (on) { closeChordPop(); autoscroll.value = true } })
function posHere() { return isCurrent.value ? livePosIndex() : 0 }
// make THIS song the current player song and start it.
function playThis() { playSong(props.song, props.songId, props.publicToken) }

// --- tablature mode (toggle from the chords/lyrics view) ------------------- //
// The tab's settle index is FROZEN to -1 while playing: TabView drives the
// cursor imperatively from the live clock during playback, so feeding it a
// per-bar-changing prop would re-render the whole tab at each barline (a visible
// glitch). It only needs the real bar when paused, to settle the cursor.
const tabSettleIdx = computed(() => (playingHere.value ? -1 : (isCurrent.value ? currentBarIdx.value : 0)))
const tabMode = ref(false)
// Quick mix: a minimal mute / solo / volume list in a right sidebar (wide
// screens; X toggles it, see ShortcutHelp). The full mixer stays in the
// transport, full width.
const wideMq = window.matchMedia('(min-width: 900px)')
const wide = ref(wideMq.matches)
const onWide = (e) => { wide.value = e.matches }
wideMq.addEventListener('change', onWide)
onUnmounted(() => wideMq.removeEventListener('change', onWide))
const showQuickMix = computed(() => ui.quickMix && wide.value && isCurrent.value)
// phone: the bar shows only the essentials; this reveals the secondary controls
const mobExtra = ref(false)
// transport menus (Tempo, More): one open at a time, floating above its button
const menu = ref('')
const menuPos = ref({})
function toggleMenu(which, ev) {
  if (menu.value === which) { menu.value = ''; return }
  const r = ev.currentTarget.getBoundingClientRect()
  const w = Math.min({ tempo: 380, metro: 340, cue: 340 }[which] || 300, window.innerWidth - 16)
  const x = which === 'more' ? r.right - w : r.left
  menuPos.value = {
    left: Math.max(8, Math.min(x, window.innerWidth - w - 8)) + 'px',
    bottom: (window.innerHeight - r.top + 8) + 'px',
    width: w + 'px',
  }
  menu.value = which
}
const activeTabName = computed(() => (tabs.value.find((t) => t.id === activeVariant.value) || {}).name || '')
const eqOpen = ref(false)
const tabData = ref(null)
const tabSelected = ref([])   // indices of tracks shown on the staff (multi-select)
const tabLoading = ref(false)
const tabErr = ref('')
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
// Tuning notice for the tab strip: "" when the shown tracks are in standard
// tuning, otherwise its name. Uses the widest-tuning selected track, the same
// one whose strings label the staff, so the badge always describes what is
// actually drawn.
const tuningNotice = computed(() => {
  const t = tabTracks.value.reduce(
    (a, b) => ((b.tuning || []).length > ((a && a.tuning) || []).length ? b : a), null)
  return t ? tuningLabel(t.tuning || []) : ''
})
// Tuning the chord diagrams colour their dots against: the song's own when the
// tablature has been loaded (a 6-string track, which is what a 6-fret library
// shape describes), else standard EADGBE.
const diagTuning = computed(() => {
  const t = ((tabData.value && tabData.value.tracks) || []).find((x) => (x.tuning || []).length === 6)
  return t ? t.tuning : [40, 45, 50, 55, 59, 64]
})
// Chord name(s) per bar (index matches the tab's bar.idx), each with its onset
// fraction within the bar so TabView places it above the right beat, plus its
// bar number and tab voicings for the hover diagram. Built from the grid's own
// cells, not the player's flatBars: the player may hold another song (or an
// older copy of this one), and the tab must show exactly what the grid shows.
const chordsByBar = computed(() => (view.value.sections || []).flatMap((sec, si) =>
  sectionCells.value[si].map((cell, bi) => {
    const total = cell.weights.reduce((s, w) => s + w, 0)
    let acc = 0
    return cell.chords.map((name, i) => {
      const frac = total > 0 ? acc / total : 0
      acc += cell.weights[i]
      return { name, frac, color: chordColor(name), bar: sec.start_bar + bi, voicings: cell.voicings[i] || null }
    })
  })))
// section name per bar (empty except on a section's first bar), for the
// structure tags the tab draws above bars (Intro / Verse / Chorus / Solo...),
// from the sheet's own view like chordsByBar: the player may hold another song
const sectionsByBar = computed(() => (view.value.sections || []).flatMap((sec) =>
  (sec.bars || []).map((_, bi) => (bi === 0 ? sec.name || '' : ''))))
// same per-bar section names resolved to their colour, handed out in order of
// first appearance like the player's section marks
const sectionColorByBar = computed(() => {
  const colors = {}
  let n = 0
  return (view.value.sections || []).flatMap((sec) => {
    const key = sec.name || ('#' + sec.start_bar)
    if (!(key in colors)) colors[key] = SECTION_PALETTE[n++ % SECTION_PALETTE.length]
    return (sec.bars || []).map((_, bi) => (bi === 0 && sec.name ? colors[key] : ''))
  })
})
// loop region as play-order bar indices (the tab shades that span); null = none
const loopIdxRange = computed(() => {
  if (!isCurrent.value || !hasLoop.value) return null // the loop is the player's song's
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
// Tab button tooltip: why it is disabled under transposition, else its name.
const tabToggleTitle = computed(() => (transposeNow.value !== 0
  ? 'Unavailable while transposed: transposition moves the chords and playback, not the tab frets, which would stay in the file key. Set transpose back to 0 to use it.'
  : 'Tab'))
function toggleTabTrack(i) {
  const sel = tabSelected.value
  tabSelected.value = sel.includes(i) ? sel.filter((x) => x !== i) : [...sel, i].sort((a, b) => a - b)
}
// Click anywhere in a tab bar -> seek to that exact spot (bar + fraction). A song
// that isn't the player's is read-only: seeking would move the song playing.
function onTabSeek(barIdx, frac = 0) {
  if (!isCurrent.value) return
  const fb = flatBars.value
  if (barIdx >= 0 && barIdx < fb.length) seekIndex(barIdx + frac)
}
// Drag across tab bars -> set the loop region (play-order indices); read-only
// likewise when the song isn't the player's.
function onTabLoop(a, b) {
  if (!isCurrent.value) return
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
const instOptions = computed(() => {
  const out = []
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
// refetch on every open: the catalog lives in the app-wide player, so fonts
// added/deleted in /config or /midi since it was built would otherwise linger
function openInstPicker(ch) { instPickCh.value = ch; loadSoundfonts(); loadCatalog() }
function closeInstPicker() { instPickCh.value = null }
function pickInst(opt) { if (instPickCh.value) onInst(instPickCh.value, opt.key) }
const mixSaving = ref(false)
async function onSaveMix() {
  mixSaving.value = true
  try { await saveMidiMix() } catch (err) { showAlert(String(err)) } finally { mixSaving.value = false }
}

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
// back-to-start transport button: keeps playing (live seek) when the song is
// running; when stopped it just parks the start bar like Stop does. The live
// seek used to hardcode 0 (the raw file start), ignoring the sync editor's
// explicit START marker entirely - same "top" as startBacking uses: the
// pinned marker if one exists, else the grid's own bar-1 time.
function rewind() {
  if (playing.value) {
    const topT = (source.value === 'track' && hasBacking.value)
      ? (start.value != null ? Math.max(0, start.value) : Math.max(0, indexToTime(0)))
      : 0
    seekSong(topT)
  } else restart()
}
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

// admin "song defaults" modal (promote a user's overlays as the default)
const defaultsOpen = ref(false)

// non-admin "promote my setup as default" request: seeded from the envelope,
// toggled optimistically (POST files it, DELETE cancels it)
const reqPending = ref(false)
watch(() => props.song, (s) => { reqPending.value = !!(s && s.my_pref_request) }, { immediate: true })
async function togglePromoteRequest() {
  try {
    if (reqPending.value) await cancelPromote(props.songId)
    else { if (midiDirty.value) await saveMidiMix(); await requestPromote(props.songId) }
    reqPending.value = !reqPending.value
  } catch (e) {
    showAlert(String(e?.message || e)) // e.g. "you have no saved setup on this song yet"
  }
}
// admin: users with a pending request on this song (chips linking to the preview)
const pendingReqs = computed(() => (props.song && props.song.pref_requests) || [])

// --- draft setup / publish ------------------------------------------------- //
// A freshly uploaded stem is a draft: only its uploader and admins see it. One
// "publier" makes every draft of the song visible AND promotes the admin's own
// mix/sync/volumes/transpose as the song defaults.
const draftTracks = computed(() => tracks.value.filter((t) => !t.published))
const publishing = ref(false)
async function publishSetup() {
  const n = draftTracks.value.length
  const what = n ? n + ' draft track(s) become visible to everyone, and your' : 'Your'
  if (!await askConfirm(what + ' setup (mix, sync, volumes, transpose) becomes the song default. Publish?')) return
  publishing.value = true
  try {
    if (midiDirty.value) await saveMidiMix() // publish promotes the SAVED mix
    await publishSong(props.songId)
    emit('changed')
  } catch (e) {
    showAlert(String(e?.message || e))
  } finally {
    publishing.value = false
  }
}
// admin: pull one published stem back out of everyone's view.
async function unpublishTrack(tid) {
  try {
    await setTrackPublished(props.songId, tid, false)
    emit('changed')
  } catch (e) {
    showAlert(String(e?.message || e))
  }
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
// pedalboard per channel (comp -> TS -> amp -> mod -> eq -> vol ->
// delay + reverb): FX button opens it
const pedalOpenG = ref(null)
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
async function onResetChannel(ch) {
  if (!await askConfirm(`Reset "${ch.trackName}" to defaults (instrument, octave, volume, pan, pedalboard)?`)) return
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
  try { await applyChannelPreset(ch.g, p) } catch (err) { showAlert(String(err)) }
}
async function onSavePreset(ch) {
  const name = await askPrompt('New preset name (instrument + fx, reusable on every song):', ch.name)
  if (name == null || !name.trim()) return
  try {
    await saveChannelPresetAs(name.trim(), ch.g)
    const p = channelPresets.value.find((x) => x.name === name.trim())
    if (p) presetSel.value = p.id
  } catch (err) { showAlert(String(err)) }
}
async function onOverwritePreset(ch) {
  const p = channelPresets.value.find((x) => x.id === presetSel.value)
  if (!p || !await askConfirm(`Overwrite preset "${p.name}" with the current sound of "${ch.trackName}" (instrument + fx)?`)) return
  try { await saveChannelPresetAs(p.name, ch.g, p.id) } catch (err) { showAlert(String(err)) }
}
async function onRenamePreset() {
  const p = channelPresets.value.find((x) => x.id === presetSel.value)
  if (!p) return
  const name = await askPrompt('Rename preset:', p.name)
  if (name == null || !name.trim() || name.trim() === p.name) return
  try { await renameChannelPreset(p, name.trim()) } catch (err) { showAlert(String(err)) }
}
async function onDeletePreset() {
  const p = channelPresets.value.find((x) => x.id === presetSel.value)
  if (!p || !await askConfirm(`Delete preset "${p.name}"?`)) return
  try { await removeChannelPreset(p.id); presetSel.value = '' } catch (err) { showAlert(String(err)) }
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
async function newVariant() {
  const base = tempoBase.value || trackBpm.value || 120
  const inp = await askPrompt(`New tempo snapshot — % of original (e.g. 80) or a tempo (e.g. 90bpm).\nOriginal ≈ ${base} bpm:`, '80')
  if (inp == null) return
  const s = parseTempoInput(inp, base)
  if (!(s > 0)) return
  const def = `${Math.round(s * base)}bpm`
  const name = await askPrompt('Snapshot name?', def)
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
// Same inputs for the editor in the MIDI panel and in the backing-tracks panel.
const syncEditorProps = computed(() => ({
  tracks: syncStems.value, getBuffer, ensureBuffers, flatBars: flatBars.value, markers,
  offset: offset.value, start: start.value, trackBpm: trackBpm.value, beatsPerBar: beatsPerBar.value,
  colorFor, audioPos: audioPos.value, playing: playing.value, editable: cw.value, fmtTime,
}))
function onSyncSave({ markers: m, offset: o, start: s }) {
  for (const k of Object.keys(markers)) if (m[k] == null) delete markers[k]
  for (const k of Object.keys(m)) markers[k] = m[k]
  offset.value = isFinite(o) ? +o.toFixed(3) : 0
  setStart(s)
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
  const cb = barHere.value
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
    <span class="mbadge" v-if="meta.key">{{ meta.key }}</span>
    <span class="mbadge num" v-if="meta.tempo_bpm">{{ meta.tempo_bpm }} BPM</span>
    <span class="mbadge num" v-if="(meta.time_signatures || []).length">{{ meta.time_signatures.join(', ') }}</span>
    <span class="mbadge num">{{ meta.bars || '?' }} bars</span>
    <span class="fmtbadge" v-if="fileFormat">{{ fileFormat }}</span>
    <template v-if="$slots.tags"><span class="msep"></span><slot name="tags" /></template>
  </div>

  <div class="songtabs" v-if="sheetTabs.length" role="tablist">
    <button v-for="t in sheetTabs" :key="t.id" role="tab" class="songtab" :class="{ on: sheetTab === t.id }"
      :aria-selected="sheetTab === t.id" @click="toggleSheetTab(t.id)">
      {{ t.label }}<span v-if="t.count" class="tabcount">{{ t.count }}</span>
    </button>
  </div>

  <div class="tabpanel" v-show="sheetTab === 'notes'" v-if="songId != null">
    <SongNote
      ref="songNote"
      :note="note"
      :my-note="myNote"
      @save-note="(t) => emit('save-note', t)"
      @save-my-note="(t) => emit('save-my-note', t)"
    />
    <div class="note-adds" v-if="!note || !myNote">
      <button v-if="!note" class="note-add" @click="startNote" :disabled="!cw"
        :title="cw ? 'Shared note, visible to everyone' : 'Read-only access'">+ Shared note</button>
      <button v-if="!myNote" class="note-add" @click="startMyNote" title="Visible to you only">+ My private note</button>
    </div>
  </div>
  <!-- recorded video memos; play-only in the shared view -->
  <div class="tabpanel" v-show="sheetTab === 'videos'" v-if="songId != null || publicToken">
    <VideoPanel embedded :song-id="songId" :public-token="publicToken" :videos="song.videos || []" />
  </div>
  <div class="tabpanel" v-show="sheetTab === 'files'" v-if="songId != null || publicToken">
    <FilesPanel :song-id="songId" :public-token="publicToken" :attachments="song.attachments || []"
      @count="(n) => { filesCount = n }" />
  </div>

  <div class="scale tabpanel" v-if="scaleChords.length" v-show="sheetTab === 'scale'">
    <div class="tabsub">{{ meta.key }}</div>
    <div class="scale-row">
      <div class="scale-chord" v-for="sc in scaleChords" :key="sc.roman">
        <span class="roman">{{ sc.roman }}</span>
        <ChordDiagram
          :name="sc.name"
          :frets="scaleFrets(sc.name).frets"
          :base-fret="scaleFrets(sc.name).base_fret"
          :color="chordColor(sc.name)"
          :tuning="diagTuning"
        />
      </div>
    </div>
  </div>

  <div class="chords tabpanel" v-if="chordEntries.length" v-show="sheetTab === 'chords'">
    <div class="chords-row">
      <div class="song-chord" v-for="[nm, c] in chordEntries" :key="nm">
        <span class="roman" v-if="degree(nm)">{{ degree(nm) }}</span>
        <ChordDiagram :name="nm" :frets="c.frets" :base-fret="c.base_fret" :color="chordColor(nm)"
          :tuning="diagTuning" />
        <button
          v-if="songId != null && !props.song.transpose"
          class="chord-edit"
          :class="{ on: overriddenSet.has(nm) }"
          :disabled="!cw"
          :title="!cw ? 'Read-only access' : overriddenSet.has(nm) ? 'Edit voicing (overridden)' : 'Edit voicing'"
          @click="startChordEdit(nm, c)"
        ><svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 20h9" /><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" /></svg></button>

        <div v-if="editChord === nm" class="annot-pop">
          <div class="annot-row">
            <label>Frets ({{ nm }})</label>
            <input v-model="cform.frets" placeholder="x 3 2 0 1 0  (x = muted)" />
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

  <!-- transport: the shared floating bar (TransportBar) + its docked strips and
       config panels. The playbar contents are the default slot; the tab/metronome
       strips and the mixer panels go in the #strips / #panel slots. -->
  <TransportBar v-if="hasSong && isCurrent" :bar-class="['mode-' + source, tabMode ? 'view-tab' : 'view-chords', mobExtra ? 'more-open' : ''].join(' ')">
    <!-- loading/error feedback that works on EVERY viewport (the config panels
         carrying midiErr are desktop-only): soundfont download progress on the
         first MIDI play (50MB+ takes a while on a phone) + engine errors -->
    <div class="sfnote" v-if="midiErr || (source === 'midi' && (sfLoads.length || midiBoot.stage))">
      <span v-if="midiErr" class="sferr"><Icon name="warn" /> {{ midiErr }}</span>
      <template v-else>
        <UploadChip v-for="l in sfLoads" :key="l.id" :name="l.name" :pct="l.total ? Math.round(l.loaded / l.total * 100) : 0"
          :status="l.total ? '' : (l.loaded / 1048576).toFixed(1) + ' MB'" />
        <UploadChip v-if="midiBoot.stage && !sfLoads.length" name="synth" :status="midiBoot.stage + '...'" />
      </template>
    </div>
    <!-- line 1: the progress bar across the whole width, elapsed / total around it -->
    <div class="progrow">
      <span class="pt">{{ songCurText }}</span>
      <WaveSeek v-if="songDur > 0" class="mrseek-wave"
        :peaks="seekPeaks || []" :cur-fn="curFn" :dur="songDur"
        :marks="sectionMarks" :loop="loopRange"
        @seek="seekSong" @range="loopFromRange" @jump="(m) => jumpTo(m.bar)" />
      <input v-else class="mrseek" type="range" min="0" max="0" value="0" disabled title="Seek" />
      <span class="pt">{{ songDurText }}</span>
    </div>
    <!-- line 2: transport, position, volume | tempo, metronome, loop, view | source, mixer, menus -->
    <div class="ctlrow">
    <IconToggle round @click="rewind" title="Back to the start">
      <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <polygon points="19 20 9 12 19 4 19 20" /><line x1="5" y1="19" x2="5" y2="5" />
      </svg>
    </IconToggle>
    <PlayButton :playing="playing" :busy="busy" @click="togglePlay"
      title="Play / Pause — Space&#10;← → bar · ↑ ↓ section · Home start · M metronome" />
    <IconToggle round @click="stop" title="Stop (back to the selected bar, else bar 1)">
      <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round">
        <rect x="6" y="6" width="12" height="12" rx="1" />
      </svg>
    </IconToggle>
    <span class="posbox" title="Bar . beat"><b>{{ currentBar || startBar || 1 }}<span>.{{ beatNow }}</span></b><small>bar.beat</small></span>
    <span class="spacer" />
    <span class="volgrp">
      <button class="mrbtn" :class="{ on: songMuted }" @click="toggleSongMuted"
        :title="songMuted ? 'Unmute' : 'Mute'" aria-label="Mute">
        <svg aria-hidden="true" v-if="songMuted" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" /><line x1="22" y1="9" x2="16" y2="15" /><line x1="16" y1="9" x2="22" y2="15" />
        </svg>
        <svg aria-hidden="true" v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" /><path d="M15.54 8.46a5 5 0 0 1 0 7.07" /><path d="M19.07 4.93a10 10 0 0 1 0 14.14" />
        </svg>
      </button>
      <input class="mrvol" type="range" min="0" :max="VOL_POS_MAX2" step="0.005" :value="volPos(songVol)"
        @input="setSongVol(posVol(Number($event.target.value)))" :title="'Master volume ' + fmtDb(songVol)" />
    </span>
    <span class="vsep"></span>
    <button class="tempochip" :class="{ on: menu === 'tempo' }" @click="toggleMenu('tempo', $event)" title="Tempo and snapshots">
      <b>{{ tempo }}</b><span class="tc-unit">BPM</span><span class="tc-snap">{{ activeTabName }}</span><span class="tc-caret">&#9662;</span>
    </button>
    <IconToggle :on="metronome" title="Metronome (M)" @click="metronome = !metronome">
      <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <path d="M8 21h8l-2.2-15.5A1.5 1.5 0 0 0 12.3 4h-.6a1.5 1.5 0 0 0-1.5 1.5L8 21Z" /><path d="M6.5 16h11" /><path d="m12 14 4-7" />
      </svg>
    </IconToggle>
    <button class="subcaret" :class="{ on: menu === 'metro' }" @click="toggleMenu('metro', $event)" title="Metronome volume and click pattern">&#9662;</button>
    <IconToggle :on="hasLoop" :disabled="loopEnd <= loopStart" title="Loop selected bars (drag across bars to select)" @click="toggleLoop">
      <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <path d="m17 2 4 4-4 4" /><path d="M3 11v-1a4 4 0 0 1 4-4h14" /><path d="m7 22-4-4 4-4" /><path d="M21 13v1a4 4 0 0 1-4 4H3" />
      </svg>
    </IconToggle>
    <IconToggle v-if="songId != null && !publicToken" class="cuebtn" :on="cueEdit" title="Sound cues: place clicks on the grid" @click="cueEdit = !cueEdit">
      <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <path d="M5 21V4" /><path d="M5 4h12l-2.5 4 2.5 4H5" />
      </svg>
    </IconToggle>
    <button v-if="songId != null && !publicToken" class="subcaret" :class="{ on: menu === 'cue' }"
      @click="toggleMenu('cue', $event)" title="Count-in, sound cues playback and volume">&#9662;</button>
    <span v-if="cueEdit" class="segtoggle" title="Cue grid: beat, half, quarter, triplet">
      <button v-for="d in [[1, '1'], [2, '1/2'], [4, '1/4'], [3, '1/3']]" :key="d[0]"
        :class="{ on: cueDiv === d[0] }" @click="cueDiv = d[0]">{{ d[1] }}</button>
    </span>
    <span class="muted" v-if="hasLoop">Loop: bar {{ loopStart }} to {{ loopEnd }} <button class="linkbtn" @click="clearLoop" title="Clear loop">clear</button></span>
    <span v-if="meta.has_tab" class="segtoggle seg-view" title="View">
      <button :class="{ on: !tabMode }" @click="tabMode && toggleTab()">♪ Chords</button>
      <button :class="{ on: tabMode }" :disabled="transposeNow !== 0" :title="tabToggleTitle"
        @click="!tabMode && transposeNow === 0 && toggleTab()">
        <svg aria-hidden="true" class="bicon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
          <line x1="3" y1="7" x2="21" y2="7" /><line x1="3" y1="12" x2="21" y2="12" /><line x1="3" y1="17" x2="21" y2="17" />
          <circle cx="9" cy="7" r="1.7" fill="currentColor" stroke="none" /><circle cx="15" cy="12" r="1.7" fill="currentColor" stroke="none" />
        </svg> Tab</button>
    </span>
    <span class="vsep"></span>
    <!-- top row, section 1: source + its settings. With no backing track yet,
         Track opens the upload picker; later uploads go through the gear panel. -->
    <span class="segtoggle seg-src" title="Playback source">
      <button :class="{ on: source === 'midi' }" @click="source = 'midi'">MIDI</button>
      <button :class="{ on: source === 'track' }" :disabled="!hasBacking && (!cw || upload.active)"
        :title="hasBacking ? 'Backing track' : cw ? 'Upload a backing track (audio, or a .zip / .tar.gz of audio files) or MIDI (.mid)' : 'No backing track for this song'"
        @click="hasBacking ? source = 'track' : trackFile.click()">Track</button>
    </span>
    <input ref="trackFile" type="file" accept="audio/*,.ogx,.mogg,.mid,.midi,audio/midi,.zip,.tar.gz,.tgz,.gz" multiple @change="onLoadTrack" hidden />
    <IconToggle class="cfg-gear" :on="cfgOpen" @click="cfgOpen = !cfgOpen"
      :title="source === 'track' ? 'Backing track settings' : 'MIDI settings'">
      <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2Z" />
        <circle cx="12" cy="12" r="3" />
      </svg>
    </IconToggle>
    <IconToggle v-if="wide" class="qmix-btn" :on="ui.quickMix" @click="toggleQuickMix"
      title="Quick mix: mute / solo / volume per track (X)">
      <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
        <path d="M4 21v-7M4 10V3M12 21v-9M12 8V3M20 21v-5M20 12V3M1 14h6M9 8h6M17 16h6" />
      </svg>
    </IconToggle>
    <!-- the ONE place to save the MIDI mix: edits stay local until saved, a
         reload of the song brings back the saved mix -->
    <button v-if="source === 'midi' && midiChannels.length && !publicToken" class="savemix" :class="{ dirty: midiDirty }"
      :disabled="!midiDirty || mixSaving" @click="onSaveMix"
      :title="midiDirty ? 'Save the MIDI mix (instruments, FX, volumes...). Unsaved changes are lost on reload.' : 'MIDI mix saved'">
      {{ mixSaving ? 'Saving…' : midiDirty ? 'Save mix' : 'Saved' }}</button>
    <!-- upload / server-side processing (multitrack split) in progress -->
    <UploadChip v-if="upload.active" :name="upload.name" :pct="upload.pct" :phase="upload.phase"
      :idx="upload.idx" :count="upload.count" />
    <QueueButton />
    <IconToggle class="morectl" :on="menu === 'more'" title="More: transpose, chord grid, auto-scroll, EQ, shortcuts" @click="toggleMenu('more', $event)">
      <svg aria-hidden="true" viewBox="0 0 24 24" fill="currentColor" stroke="none">
        <circle cx="5" cy="12" r="2" /><circle cx="12" cy="12" r="2" /><circle cx="19" cy="12" r="2" />
      </svg>
    </IconToggle>
    </div>

    <!-- rows docked ABOVE the bar (column-reverse): tab track picker + metronome -->
    <template #strips>
    <TabTrackStrip v-if="tabMode && tabData && tabData.tracks"
      :tracks="tabData.tracks" :selected="tabSelected" :color-of="tabColor"
      :tuning-notice="tuningNotice" :loading="tabLoading" :error="tabErr" @toggle="toggleTabTrack" />
    <div class="secstrip eqrow" v-if="eqOpen">
      <span class="mrlabel muted small">Master EQ</span>
      <button class="eqon" :class="{ on: masterEq.on }" @click="masterEq.on = !masterEq.on"
        :title="masterEq.on ? 'Bypass the EQ' : 'Enable the EQ'">{{ masterEq.on ? 'On' : 'Off' }}</button>
      <span v-for="(b, i) in EQ_BANDS" :key="b.freq" class="eqband" :class="{ off: !masterEq.on }">
        <Knob :model-value="masterEq.gains[i]" @update:model-value="masterEq.gains[i] = Math.round($event * 2) / 2"
          :min="-EQ_RANGE" :max="EQ_RANGE" :default="0" color="var(--accent)"
          :title="b.label + ' Hz: ' + (masterEq.gains[i] > 0 ? '+' : '') + masterEq.gains[i] + ' dB (double-click = 0)'" />
        <b>{{ b.label }}</b>
      </span>
      <button class="linkbtn" @click="resetEq" title="All bands back to 0 dB">reset</button>
    </div>
    </template>

    <!-- config panels (mixer) docked above the bar: midi or track source -->
    <template #panel>
  <!-- phone-only: the desktop panels are too wide, so the gear opens this
       compact track list instead (pick what plays: mute / solo) -->
  <div class="phonetracks" v-if="hasSong && cfgOpen">
    <template v-if="source === 'midi'">
      <div class="ptrow" v-for="ch in midiChannels" :key="ch.g" :class="{ off: ch.muted }">
        <span class="ptdot" :style="{ background: colorFor(ch.trackName) }" />
        <span class="ptname">{{ ch.trackName }}</span>
        <button class="chbtn" :class="{ on: ch.muted }" @click="toggleMidiMute(ch.g)" title="Mute">M</button>
        <button class="chbtn" :class="{ on: ch.solo }" @click="toggleMidiSolo(ch.g)" title="Solo">S</button>
      </div>
      <span v-if="!midiChannels.length" class="muted">Press Play to load the MIDI tracks</span>
    </template>
    <template v-else>
      <div class="ptrow" v-for="t in tracks" :key="t.id" :class="{ off: trackMuted[t.id] }">
        <span class="ptdot" :style="{ background: colorFor(trackName[t.id]) }" />
        <span class="ptname">{{ trackName[t.id] }}</span>
        <button class="chbtn" :class="{ on: trackMuted[t.id] }" @click="toggleTrackMuted(t.id)" title="Mute">M</button>
        <button class="chbtn" :class="{ on: trackSolo[t.id] }" @click="toggleTrackSolo(t.id)" title="Solo">S</button>
      </div>
    </template>
  </div>
  <!-- MIDI panel — config for 'midi' source -->
  <div class="cfgpanel" v-if="hasSong && cfgOpen && source === 'midi'">
    <div class="col-title">MIDI backing
      <button v-if="adm" class="dp-open" @click="defaultsOpen = true"
        title="Admin: see every user's saved mix/sync/volumes and promote one as the song default">defaults…</button>
      <button v-if="adm" class="dp-open pub" :disabled="publishing" @click="publishSetup"
        title="Publish this setup: draft tracks become visible to everyone and YOUR mix/sync/volumes/transpose becomes the song default">
        ⇧ publish<span v-if="draftTracks.length"> ({{ draftTracks.length }})</span></button>
      <template v-if="adm">
        <RouterLink v-for="u in pendingReqs" :key="u" class="dp-req" :to="{ path: '/song/' + songId, query: { as: u } }"
          :title="u + ' proposes their setup as default, click to listen'"><svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 14v-2a8 8 0 0 1 16 0v2" /><rect x="3" y="14" width="4" height="6" rx="1.5" /><rect x="17" y="14" width="4" height="6" rx="1.5" /></svg> {{ u }}</RouterLink>
      </template>
      <button v-else-if="!publicToken" class="dp-open" :class="{ on: reqPending }" @click="togglePromoteRequest"
        :title="reqPending ? 'Request sent, click to cancel it' : 'Ask an admin to adopt YOUR setup (mix/FX/sync/volumes/transpose) as the song default'">
        {{ reqPending ? '✓ default requested' : '→ propose as default' }}</button>
    </div>
    <p v-if="!hasMidi && !midiLoading" class="muted small">
      No MIDI yet: regenerate below, or upload one with “Replace .mid”.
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
        <input v-if="ch.override" class="mvol" type="range" min="0" :max="VOL_POS_MAX2" step="0.005"
          :value="volPos(trackVol[ch.override.id] ?? 1)"
          @input="setTrackVolume(ch.override.id, posVol(Number($event.target.value)))"
          :title="'Audio volume ' + fmtDb(trackVol[ch.override.id] ?? 1)" />
        <!-- synth channel volume: 100% (the file's level) is the ceiling — cut
             only; use the FX Level/makeup to push a track forward -->
        <input v-else class="mvol" type="range" min="0" max="1" step="0.005" :value="volPos(Math.min(1, ch.gain))"
          @input="setMidiVolume(ch.g, posVol(Number($event.target.value)))" :title="fmtDb(Math.min(1, ch.gain))" />
        <Knob :model-value="ch.pan ?? 0" @update:model-value="setMidiPan(ch.g, $event)" :min="-1" :max="1" :default="0" color="var(--deg-5)" title="Pan (L/R)" />
        <!-- all tone/FX shaping lives in the pedalboard (FX): toggle the settings row -->
        <button class="chbtn fxbtn" :class="{ on: pedalActive(ch), open: pedalOpenG === ch.g }"
          @click="pedalOpenG = pedalOpenG === ch.g ? null : ch.g"
          :title="'Pedalboard — comp/TS/amp/mod/eq/vol/delay/reverb insert' + (pedalActive(ch) ? ' (on)' : '')">FX</button>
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
      <!-- pedalboard row (opened by the FX button): comp -> TS -> amp ->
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
          <button @click="onSavePreset(ch)" title="Save this track's instrument + fx as a new preset">Save as…</button>
          <button :disabled="!presetSel" @click="onOverwritePreset(ch)" title="Replace the selected preset with this track's instrument + fx">Overwrite</button>
          <button :disabled="!presetSel" @click="onRenamePreset()" title="Rename the selected preset">Rename</button>
          <button :disabled="!presetSel" class="del" @click="onDeletePreset()" title="Delete the selected preset">Delete</button>
        </div>
        <!-- pedal cards, in signal-chain order -->
        <PedalBoard :cfg="pedalCfg(ch)" @patch="(st, part) => patchPedal(ch, st, part)" />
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
        <svg aria-hidden="true" class="bicon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
          <path d="M2 12c2-5.5 4-5.5 6 0s4 5.5 6 0 4-5.5 6 0" />
        </svg> Sync</button>
      <label class="loadtrack repl" :class="{ disabled: !cw }">Replace .mid
        <input type="file" accept=".mid,.midi,audio/midi" @change="onLoadMidi" :disabled="!cw" hidden /></label>
      <button class="iconbtn danger" @click="removeMidi" :disabled="!cw" title="Remove MIDI backing" aria-label="Remove MIDI backing">
        <svg aria-hidden="true" class="bicon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <polyline points="3 6 5 6 21 6" /><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
        </svg></button>
    </div>
    <div class="muted small">Rendered in-browser from the server soundfont. First play downloads it (cached after). Instrument names appear after the first play.</div>
    <SyncEditor v-if="syncEditOpen && hasBacking"
      v-bind="syncEditorProps" @seek="seekAudio" @save="onSyncSave" />
  </div>

  <!-- backing tracks panel (multi-stem mixer) — config for 'track' source -->
  <div class="cfgpanel" v-if="hasSong && hasBacking && cfgOpen && source === 'track'">
    <div class="col-title">Backing tracks
      <button v-if="adm" class="dp-open" @click="defaultsOpen = true"
        title="Admin: see every user's saved mix/sync/volumes and promote one as the song default">defaults…</button>
      <button v-if="adm" class="dp-open pub" :disabled="publishing" @click="publishSetup"
        title="Publish this setup: draft tracks become visible to everyone and YOUR mix/sync/volumes/transpose becomes the song default">
        ⇧ publish<span v-if="draftTracks.length"> ({{ draftTracks.length }})</span></button>
      <template v-if="adm">
        <RouterLink v-for="u in pendingReqs" :key="u" class="dp-req" :to="{ path: '/song/' + songId, query: { as: u } }"
          :title="u + ' proposes their setup as default, click to listen'"><svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 14v-2a8 8 0 0 1 16 0v2" /><rect x="3" y="14" width="4" height="6" rx="1.5" /><rect x="17" y="14" width="4" height="6" rx="1.5" /></svg> {{ u }}</RouterLink>
      </template>
      <button v-else-if="!publicToken" class="dp-open" :class="{ on: reqPending }" @click="togglePromoteRequest"
        :title="reqPending ? 'Request sent, click to cancel it' : 'Ask an admin to adopt YOUR setup (mix/FX/sync/volumes/transpose) as the song default'">
        {{ reqPending ? '✓ default requested' : '→ propose as default' }}</button>
    </div>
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
          @click="startEditStem(t.id)" :title="canEditTrack(t) ? 'Click to rename' : (t.added_by ? 'Uploaded by ' + t.added_by : trackName[t.id])">{{ trackName[t.id] || 'Track' }}<span v-if="isOverrideTid(t.id)" class="ovr-hint" title="Also replaces a MIDI channel"><svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><rect x="3" y="5" width="18" height="14" rx="1.5" /><line x1="9" y1="5" x2="9" y2="13" /><line x1="15" y1="5" x2="15" y2="13" /></svg></span></span>
        <input class="stem-vol" type="range" min="0" max="1" step="0.005" :value="volPos(trackVol[t.id] ?? 1)" @input="setTrackVolume(t.id, posVol(Number($event.target.value)))" :title="fmtDb(trackVol[t.id] ?? 1)" />
        <span class="muted small vpct">{{ fmtDb(trackVol[t.id] ?? 1) }}</span>
        <button class="draft" :class="{ on: !t.published, ph: t.published && !adm }"
          :disabled="!adm || !t.published" @click="unpublishTrack(t.id)"
          :title="t.published ? 'Turn this track back into a draft (hidden from others)' : 'Draft: only you and admins see it until it is published'">{{ t.published ? (adm ? 'published' : '') : 'draft' }}</button>
        <button class="del" @click="removeTrack(t.id)" :disabled="!canEditTrack(t)" :title="canEditTrack(t) ? 'Remove this track' : 'Only the uploader can remove this'">×</button>
      </div>
    </div>
    <div class="trow" v-if="source === 'track'"><span class="muted">{{ playing ? 'Playing' : 'Paused' }} {{ posText }}</span></div>
    <div class="trow fields">
      <label>Offset <input class="txtfield" type="text" inputmode="numeric" v-model="offsetMs" :disabled="!cw" /> ms</label>
      <button class="toggle" :class="{ on: syncEditOpen }" @click="syncEditOpen = !syncEditOpen"
        title="Waveform sync editor — align the bar grid on the audio to build the tempo map (applies to MIDI playback too)">
        <svg aria-hidden="true" class="bicon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
          <path d="M2 12c2-5.5 4-5.5 6 0s4 5.5 6 0 4-5.5 6 0" />
        </svg> Sync</button>
      <label class="loadtrack repl" :class="{ disabled: !cw || upload.active }">+ Add track / MIDI<input type="file" accept="audio/*,.ogx,.mogg,.mid,.midi,audio/midi,.zip,.tar.gz,.tgz,.gz" multiple @change="onLoadTrack" :disabled="!cw || upload.active" hidden /></label>
    </div>
    </div>
    <div class="markers" v-if="syncEditOpen">
      <div class="muted">Section markers: hit the record button at each section start. Times shown for the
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
          <button @click="markSection(sec.start_bar)" :disabled="!cw" title="Mark current audio time"><svg width="12" height="12" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="12" cy="12" r="7" /></svg></button>
          <button v-if="markers[sec.start_bar] != null" class="del" @click="clearMarker(sec.start_bar)" :disabled="!cw" title="Clear">×</button>
        </span>
      </div>
    </div>
    </div>
    <SyncEditor v-if="syncEditOpen"
      v-bind="syncEditorProps" @seek="seekAudio" @save="onSyncSave" />
  </div>
    </template>
  </TransportBar><!-- /transport -->
  <!-- Tempo / More menus: floating above their button. Teleported to <body>:
       the transport scrolls (overflow-y) and would clip them. -->
  <Teleport to="body">
    <div v-if="menu && isCurrent" class="tmenu-veil" @click="menu = ''"></div>
    <div v-if="menu === 'tempo' && isCurrent" class="tmenu" :style="menuPos">
      <span class="tm-title">Tempo</span>
      <div class="tm-row">
          <TempoStepper v-model:tempo="tempo" :base="tempoBase" @tap="tapTempo" />
      </div>
      <span class="tm-label">Snapshots (tempo map)</span>
      <div class="tm-row">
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
          <!-- phone only: the snapshot tabs don't fit, a native picker does -->
          <select v-if="tabs.length > 1" class="tempopick" :value="activeVariant"
            @change="selectVariant($event.target.value)" title="Tempo snapshot">
            <option v-for="t in tabs" :key="t.id" :value="t.id">{{ t.name }}</option>
          </select>
      </div>
      <!-- no cue button here (public share / unsaved song): count-in stays in this menu -->
      <label v-if="songId == null || publicToken" class="tm-row tm-item"><span>Count-in (one bar)</span><input type="checkbox" v-model="countIn" /></label>
    </div>
    <div v-if="menu === 'metro' && isCurrent" class="tmenu" :style="menuPos">
      <span class="tm-title">Metronome</span>
      <MetronomeSettings v-model:vol="metroVol" :clicks="clicks" @cycle="cycleClick" />
    </div>
    <div v-if="menu === 'cue' && isCurrent" class="tmenu" :style="menuPos">
      <span class="tm-title">Sound cues</span>
      <label class="tm-row tm-item"><span>Count-in (one bar)</span><input type="checkbox" v-model="countIn" /></label>
      <label class="tm-row tm-item"><span>Play the cues</span><input type="checkbox" v-model="cuesOn" /></label>
      <div class="tm-row cuerow">
        <input type="range" min="-40" max="24" step="1" v-model.number="cueVol" title="Cue volume" />
        <span class="db">{{ cueVol }} dB</span>
        <button class="linkbtn" :disabled="!cues.length" @click="clearCues" title="Remove every cue of this song">clear ({{ cues.length }})</button>
      </div>
    </div>
    <div v-if="menu === 'more' && isCurrent" class="tmenu" :style="menuPos">
      <div class="tm-row tm-item"><span>Transpose</span>
          <span class="tpsec" :class="{ on: transposeNow !== 0 }">
            <button class="tpbtn" :disabled="!cw" @click="shiftTranspose(-1)" title="Transpose down a semitone">−</button>
            <span class="tpval" :title="transposeNow ? 'Click to reset' : 'Transposition (semitones)'"
              @click="transposeNow && emit('transpose', 0)">
              <span class="tplbl">key</span>{{ transposeNow > 0 ? '+' + transposeNow : transposeNow }}
            </span>
            <button class="tpbtn" :disabled="!cw" @click="shiftTranspose(1)" title="Transpose up a semitone">+</button>
          </span>
      </div>
      <div v-if="hasInferredAlt" class="tm-row tm-item"><span>Chord grid</span>
          <span class="segtoggle" v-if="hasInferredAlt" title="Chord grid source">
            <button :class="{ on: chordsMode === 'gp' }" @click="chordsMode = 'gp'"
              title="Chords exactly as written in the file">GP</button>
            <button :class="{ on: chordsMode === 'auto' }" @click="chordsMode = 'auto'"
              title="Unmarked bars take the harmony inferred from the played notes">auto</button>
          </span>
      </div>
      <label class="tm-row tm-item"><span>Auto-scroll</span><input type="checkbox" v-model="autoscroll" /></label>
      <label class="tm-row tm-item"><span>Master EQ</span><input type="checkbox" v-model="eqOpen" /></label>
      <span class="tm-sep"></span>
      <button class="tm-row tm-item tm-link" @click="menu = ''; ui.helpOpen = true"><span>Keyboard shortcuts</span><kbd>?</kbd></button>
    </div>
  </Teleport>

  <!-- viewing ≠ playing: this song isn't the one the global player holds. Show a
       static grid + this affordance; clicking it makes this song current (loads +
       plays), and the full transport/mixer above takes over. -->
  <div v-if="hasSong && !isCurrent" class="playthis-bar">
    <button class="playthis" @click="playThis" title="Play this song in the background player">
      <svg aria-hidden="true" viewBox="0 0 24 24" fill="currentColor" stroke="none"><polygon points="6 4 20 12 6 20 6 4" /></svg>
      Play this song
    </button>
    <!-- read the tab without playing: the same view toggle the transport carries -->
    <span v-if="meta.has_tab" class="segtoggle seg-view" title="View">
      <button :class="{ on: !tabMode }" @click="tabMode && toggleTab()">♪ Chords</button>
      <button :class="{ on: tabMode }" :disabled="transposeNow !== 0" :title="tabToggleTitle"
        @click="!tabMode && transposeNow === 0 && toggleTab()">
        <svg aria-hidden="true" class="bicon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
          <line x1="3" y1="7" x2="21" y2="7" /><line x1="3" y1="12" x2="21" y2="12" /><line x1="3" y1="17" x2="21" y2="17" />
          <circle cx="9" cy="7" r="1.7" fill="currentColor" stroke="none" /><circle cx="15" cy="12" r="1.7" fill="currentColor" stroke="none" />
        </svg> Tab</button>
    </span>
  </div>
  <TabTrackStrip v-if="hasSong && !isCurrent && tabMode && tabData && tabData.tracks" class="readstrip"
    :tracks="tabData.tracks" :selected="tabSelected" :color-of="tabColor"
    :tuning-notice="tuningNotice" :loading="tabLoading" :error="tabErr" @toggle="toggleTabTrack" />

  <TabView v-if="tabMode && tabTracks.length"
    :tracks="tabTracks" :chords-by-bar="chordsByBar" :lyrics="(tabData && tabData.lyrics) || []"
    :sections-by-bar="sectionsByBar" :section-color-by-bar="sectionColorByBar"
    :settle-idx="tabSettleIdx" :pos-fn="posHere"
    :loop-range="loopIdxRange"
    :playing="playingHere" :autoscroll="autoscroll" @seek="onTabSeek" @loop="onTabLoop"
    @chord-click="onTabChordClick" @voicing-click="onTabVoicingClick" />

  <template v-if="!tabMode">
  <div v-if="showPre" class="section precount">
    <h2>Count-in <span class="muted">{{ countIn ? '(cues here replace the count-in clicks)' : '(count-in is off)' }}</span></h2>
    <div class="secrow" :style="{ '--gridw': (gridShare * 100) + '%' }">
      <div class="barchords" :style="{ gridTemplateColumns: `repeat(${barsPerLine}, minmax(0, 1fr))` }">
        <div class="bar" v-for="pre in preBars" :key="pre" :class="{ cueing: cueEditHere }">
          <span class="chip empty" title="count-in bar">𝄽</span>
          <span v-if="cueEditHere" class="cuerail">
            <button
              v-for="i in cueSlots({ sig: refSig })" :key="i" class="cuestop"
              :class="{ on: cueAt(pre, i - 1, cueSlots({ sig: refSig })), beat: (i - 1) % cueDiv === 0 }"
              :style="{ left: ((i - 1) / cueSlots({ sig: refSig }) * 100) + '%', width: (100 / cueSlots({ sig: refSig })) + '%' }"
              :title="cueAt(pre, i - 1, cueSlots({ sig: refSig })) ? 'Remove cue' : 'Add cue'"
              @click.stop="toggleCue(pre, i - 1, cueSlots({ sig: refSig }))"
            ><i></i></button>
          </span>
          <span v-if="cueMap[pre]" class="cuepins" :class="{ rail: cueEditHere }">
            <i v-for="(c, k) in cueMap[pre]" :key="k" :style="{ left: (c.num / c.den * 100) + '%' }"></i>
          </span>
        </div>
      </div>
    </div>
  </div>
  <!-- sheet-current: the playback clock's autoscroll (scrollToBar) only targets
       the sheet of the CURRENT player song, never a merely-viewed one -->
  <div class="section" :class="{ 'sheet-current': isCurrent, 'sheet-playing': playingHere }" v-for="(sec, si) in view.sections" :key="si">
    <h2>
      {{ sec.name }} <span class="muted">(bar {{ sec.start_bar }})</span>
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
            playing: barHere === sec.start_bar + bi,
            startbar: startHere === sec.start_bar + bi,
            loop: inLoop(sec.start_bar + bi),
            loopsel: inSel(sec.start_bar + bi),
            cueing: cueEditHere,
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
            <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 20h9" /><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" />
            </svg>
          </button>

          <!-- screen layout: weighted chord chips, click for the diagram popover -->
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
                }"
                :style="{ ...tileStyle(c, litChip === (sec.start_bar + bi) + ':' + ci), flexGrow: sectionCells[si][bi].weights[ci] }"
                @click="showChordPop($event, sec.start_bar + bi, c, sectionCells[si][bi].voicings[ci])"
              >
                <span class="chip-name">{{ c }}</span>
                <span class="chip-deg" v-if="degree(c) && sectionCells[si][bi].chords.length <= 2">{{ degree(c) }}</span>
              </span>
            </template>
          </span>

          <!-- sound cues: a dot pinned on the tile's bottom edge; in edit mode a
               rail under the bar with one stop per subdivision, click to pin / unpin -->
          <span v-if="cueEditHere" class="cuerail">
            <button
              v-for="i in cueSlots(b)" :key="i" class="cuestop"
              :class="{ on: cueAt(sec.start_bar + bi, i - 1, cueSlots(b)), beat: (i - 1) % cueDiv === 0 }"
              :style="{ left: ((i - 1) / cueSlots(b) * 100) + '%', width: (100 / cueSlots(b)) + '%' }"
              :title="cueAt(sec.start_bar + bi, i - 1, cueSlots(b)) ? 'Remove cue' : 'Add cue'"
              @mousedown.stop @mouseup.stop
              @click.stop="toggleCue(sec.start_bar + bi, i - 1, cueSlots(b))"
            ><i></i></button>
          </span>
          <span v-if="cueMap[sec.start_bar + bi]" class="cuepins" :class="{ rail: cueEditHere }">
            <i v-for="(c, k) in cueMap[sec.start_bar + bi]" :key="k" :style="{ left: (c.num / c.den * 100) + '%' }"></i>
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
              <input v-model="form.frets" placeholder="x 3 2 0 1 0  (x = muted)" />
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

  <!-- quick mix: right sidebar (App reserves its width via .shell.qmix) -->
  <aside v-if="showQuickMix" class="qmix" aria-label="Quick mix">
    <div class="qmix-head">Quick mix <span class="muted">{{ source === 'midi' ? 'MIDI' : 'Tracks' }}</span>
      <button class="qmix-x" @click="toggleQuickMix" title="Close (X)">&times;</button></div>
    <template v-if="source === 'midi'">
      <div class="qrow" v-for="ch in midiChannels" :key="ch.g" :class="{ off: ch.muted }">
        <span class="ptdot" :style="{ background: colorFor(ch.trackName) }" />
        <span class="qname" :title="ch.trackName">{{ ch.trackName }}</span>
        <button class="chbtn" :class="{ on: ch.muted }" @click="toggleMidiMute(ch.g)" title="Mute">M</button>
        <button class="chbtn" :class="{ on: ch.solo }" @click="toggleMidiSolo(ch.g)" title="Solo">S</button>
        <span></span>
        <input v-if="ch.override" class="qvol" type="range" min="0" :max="VOL_POS_MAX2" step="0.005" :value="volPos(trackVol[ch.override.id] ?? 1)"
          @input="setTrackVolume(ch.override.id, posVol(Number($event.target.value)))" />
        <input v-else class="qvol" type="range" min="0" max="1" step="0.005" :value="volPos(Math.min(1, ch.gain))"
          @input="setMidiVolume(ch.g, posVol(Number($event.target.value)))" />
        <span class="qpct">{{ fmtDb(ch.override ? (trackVol[ch.override.id] ?? 1) : Math.min(1, ch.gain)) }}</span>
      </div>
      <span v-if="!midiChannels.length" class="muted small">Press Play to load the MIDI tracks</span>
    </template>
    <template v-else>
      <div class="qrow" v-for="t in tracks" :key="t.id" :class="{ off: trackMuted[t.id] }">
        <span class="ptdot" :style="{ background: colorFor(trackName[t.id]) }" />
        <span class="qname" :title="trackName[t.id]">{{ trackName[t.id] || 'Track' }}</span>
        <button class="chbtn" :class="{ on: trackMuted[t.id] }" @click="toggleTrackMuted(t.id)" title="Mute">M</button>
        <button class="chbtn" :class="{ on: trackSolo[t.id] }" @click="toggleTrackSolo(t.id)" title="Solo">S</button>
        <span></span>
        <input class="qvol" type="range" min="0" max="1" step="0.005" :value="volPos(trackVol[t.id] ?? 1)"
          @input="setTrackVolume(t.id, posVol(Number($event.target.value)))" />
        <span class="qpct">{{ fmtDb(trackVol[t.id] ?? 1) }}</span>
      </div>
    </template>
  </aside>

  <!-- lets the content scroll out from under the bottom-fixed transport -->
  <div v-if="hasSong" class="transport-clearance"></div>

  <!-- chord popover, teleported to body so it sits above the sticky bar -->
  <Teleport to="body">
    <div class="chord-float" v-if="chordPop" :style="{ left: chordPop.x + 'px', top: chordPop.y + 'px' }">
      <div class="annot-text" v-if="chordPop.text">{{ chordPop.text }}</div>
      <div class="pop-deg" v-if="chordPop.deg">{{ chordPop.deg }}</div>
      <div class="pop-note" v-if="chordPop.note">{{ chordPop.note }}</div>
      <!-- one diagram per distinct guitar voicing, each on its own track's tuning;
           track names only once there is more than one to tell apart -->
      <div class="pop-diagrams">
        <div v-for="(d, i) in chordPop.diagrams" :key="i">
          <ChordDiagram v-if="d.frets" :name="d.name" :frets="d.frets"
            :base-fret="d.base_fret || 0" :color="chordPop.color" :tuning="d.tuning || diagTuning" />
          <div v-if="d.tracks && chordPop.diagrams.length > 1" class="pop-tracks">{{ d.tracks.join(', ') }}</div>
        </div>
      </div>
      <button v-if="chordPop.hasFrets && chordPop.canEdit" class="pop-edit" @click="editChordFromPop">✎ Voicing (this bar)</button>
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

  <!-- instrument picker: the fuzzy modal -->
  <DefaultsPicker v-if="defaultsOpen && songId != null" :song-id="songId"
    @close="defaultsOpen = false" @changed="emit('changed')" />

  <InstrumentPicker v-if="instPickCh != null" :title="'Instrument — ' + instPickCh.trackName"
    :options="instOptions" :current-key="instKey(instPickCh)"
    @pick="pickInst" @close="closeInstPicker" />

</template>

<style scoped>
/* "Play this" affordance shown when the sheet is NOT the current player song */
/* stays under the app header while scrolling, until this song becomes current
   and the full transport (fixed at the bottom) takes over */
.playthis-bar { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; margin: 12px 0;
  position: sticky; top: var(--header-h); z-index: 5; padding: 8px 10px;
  background: var(--card); border: 1px solid var(--border); border-radius: 8px; }
.playthis-bar .segtoggle { margin-left: auto; }
.playthis {
  display: inline-flex; align-items: center; gap: 8px;
  padding: 8px 16px; font-size: 14px; font-weight: 600; cursor: pointer;
  color: var(--on-accent); background: var(--accent); border: none; border-radius: 8px;
}
.playthis svg { width: 16px; height: 16px; display: block; }
.playthis:hover { filter: brightness(1.08); }
/* Chords/Lyrics <-> Tab toggle bar */
/* tab track picker = a second row inside the floating bar (only in tab mode) */
/* line 1: progress across the whole bar */
.progrow { flex-basis: 100%; display: flex; align-items: center; gap: 10px; }
.progrow .pt { flex: none; font-family: var(--mono); font-size: 11px; color: var(--muted); font-variant-numeric: tabular-nums; }
.progrow .mrseek, .progrow .mrseek-wave { flex: 1 1 auto; min-width: 0; }
.progrow .mrseek { accent-color: var(--accent); }
/* line 2: controls */
.ctlrow { flex-basis: 100%; display: flex; align-items: center; gap: 10px; flex-wrap: wrap; row-gap: 6px;
  padding-top: 8px; border-top: 1px solid var(--border); }
.ctlrow .posbox { display: inline-flex; flex-direction: column; align-items: flex-start; line-height: 1.15;
  padding: 3px 10px; border-radius: 8px; background: var(--bg); border: 1px solid var(--border); }
.ctlrow .posbox b { font-family: var(--mono); font-size: 17px; color: var(--accent); }
.ctlrow .posbox b span { color: var(--muted); font-weight: 500; }
.ctlrow .posbox small { font-size: 10px; color: var(--muted); }
.ctlrow .volgrp { display: inline-flex; align-items: center; gap: 6px; }
.ctlrow .mrbtn { flex: none; display: inline-flex; align-items: center; justify-content: center;
  width: 28px; height: 26px; padding: 0; border: 1px solid var(--border); border-radius: 6px; background: var(--card);
  color: var(--fg); cursor: pointer; }
.ctlrow .mrbtn svg { width: 16px; height: 16px; display: block; flex: none; }
.ctlrow .mrbtn.on { color: var(--danger); border-color: var(--danger); }
.ctlrow .mrvol { flex: none; width: 72px; }
/* transport loading/error note — FIRST line of the bar. The bar is anchored to
   the viewport bottom, so a top line appearing/disappearing never moves the
   play row (which sits at the bottom) under a finger. */
.sfnote { flex-basis: 100%; order: -1; font-size: 12px; color: var(--muted); padding-bottom: 2px; display: flex; flex-wrap: wrap; gap: 6px; }
.sfnote .sferr { color: var(--danger); }

/* admin "defaults…" opener in the panel titles */
.dp-open { margin-left: 10px; font-size: 11px; padding: 2px 9px; border-radius: 999px; cursor: pointer;
  border: 1px solid var(--border); background: none; color: var(--muted); vertical-align: middle; }
.dp-open:hover { color: var(--accent); border-color: var(--accent); }
.dp-open.on { color: var(--accent); border-color: var(--accent); }
.dp-req { display: inline-flex; align-items: center; gap: 4px; margin-left: 8px; font-size: 11px; padding: 2px 9px; border-radius: 999px;
  border: 1px solid var(--accent); color: var(--accent); text-decoration: none; vertical-align: middle; }
.dp-req:hover { background: var(--accent); color: var(--on-accent); }

/* metronome settings (docked above the bar, .secstrip layout) */
/* master EQ strip (docked above the bar, .secstrip layout) */
.eqrow .eqband { display: inline-flex; flex-direction: column; align-items: center; gap: 2px; }
.eqrow .eqband b { font-size: 10px; font-weight: 500; }
.eqrow .eqband.off { opacity: 0.45; }
.eqrow .eqon { padding: 2px 9px; font-size: 12px; }
.eqrow .eqon.on { background: var(--accent); color: var(--on-accent); border-color: var(--accent); font-weight: 600; }
/* draft/published marker on a stem row; always present (even blank) so the
   grid columns stay aligned from row to row */
.cfgpanel .stem .draft { font-size: 9px;
  padding: 1px 3px; border-radius: 6px; border: 1px solid var(--border); color: var(--muted);
  background: var(--card); white-space: nowrap; overflow: hidden; }
.cfgpanel .stem .draft.on { border-color: var(--accent); color: var(--accent); }
.cfgpanel .stem .draft.ph { visibility: hidden; }
.cfgpanel .stem .draft:disabled { cursor: default; }
.dp-open.pub { border-color: var(--accent); color: var(--accent); }

/* hint that a backing stem is also bound as a MIDI channel override */
.cfgpanel .stem .ovr-hint { margin-left: 5px; font-size: 10px; opacity: 0.85; }
.cfgpanel .stem .ovr-hint svg { width: 11px; height: 11px; vertical-align: -1.5px; }
/* small monochrome inline icon inside a text button (Tab / Sync / trash…) */
.bicon { width: 14px; height: 14px; vertical-align: -2.5px; }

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
  min-height: 60px;
  background: transparent;
  border-radius: 8px;
}
/* the screen chips are the flex children of .bar */
.bar-screen { display: contents; }
/* degree-coloured tile; background, text colour and frame come from tileStyle() */
.chip {
  flex: 1 1 0;
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 4px;
  /* chord names in a condensed face, regular weight: long names (C#m7b5/G)
     still fit a narrow cell */
  font-family: var(--font-chord);
  font-size: 20px;
  font-weight: 500;
  line-height: 1;
  padding: 6px 4px;
  border-radius: 6px;
  white-space: nowrap;
  cursor: default;
  box-shadow: inset 0 -3px 0 var(--shade-1);
  /* short enough to still land on the beat, long enough that the lit tile fades
     in rather than strobing bar to bar */
  transition: background-color .09s linear, color .09s linear;
}
/* ...but not on a phone: the fade repaints the tile for 90 ms starting exactly
   at the chord change, which is the moment the CPU is already busy starting the
   next chord's voices. The colour still switches, just instantly. */
@media (pointer: coarse) {
  .chip { transition: none; }
}
/* multiple chords in a bar: shrink to fit the proportional cells, drop degree */
.chip.multi {
  font-size: 16px;
  padding: 4px 2px;
  min-width: 0;
  box-shadow: inset 0 -2px 0 var(--shade-1);
}
/* No ring on the sounding chip inside a multi-chord bar: the lit tile colour
   now marks it, and a red ring inside the already-red-outlined bar was one
   marker too many. The bar outline still says which bar is playing. */
/* clip the name only (not the chip) so the hover popover can still escape */
.chip .chip-name {
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
}
/* compact degree badge inside a split (2-chord) bar */
.chip.multi .chip-deg {
  font-size: 9px;
  padding: 1px 5px;
}
/* the roman-numeral degree: a legible plate on the tile (currentColor = text);
   at night a darker shade of the tile colour with a near-black numeral */
.chip-deg {
  font-size: 12px;
  font-weight: 800;

  line-height: 1;
  padding: 2px 7px;
  border-radius: 999px;
  background: var(--deg-bg, color-mix(in srgb, currentColor 18%, transparent));
  color: var(--deg-ink, inherit);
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
  box-shadow: 0 8px 24px var(--shade-3);
}
.chord-float .annot-text { color: var(--fg); font-size: 12px; margin-bottom: 4px; max-width: 220px; white-space: pre-wrap; }
.chord-float .pop-deg { text-align: center; font-size: 13px; font-weight: 800; color: var(--fg); margin-bottom: 3px; }
/* the hovered note's pitch + interval, above the stack's diagram */
.chord-float .pop-note { text-align: center; font-size: 11px; color: var(--muted); margin-bottom: 3px; }
.chord-float .pop-diagrams { display: flex; flex-wrap: wrap; justify-content: center; gap: 8px; max-width: 90vw; }
.chord-float .pop-tracks { text-align: center; font-size: 10px; color: var(--muted); max-width: 152px; margin-top: 2px; }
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
/* Notes / Videos / Scale / Chords tab bar; the open tab's panel sits under it */
.songtabs { display: flex; gap: 2px; border-bottom: 1px solid var(--border); margin: 4px 0 0; overflow-x: auto; }
.songtab { background: none; border: none; border-bottom: 2px solid transparent; border-radius: 0; margin-bottom: -1px;
  padding: 7px 12px; color: var(--muted); font-weight: 500; cursor: pointer; white-space: nowrap; }
.songtab:hover { color: var(--fg); }
.songtab.on { color: var(--fg); border-bottom-color: var(--accent); }
.tabcount { font-size: 11px; margin-left: 5px; padding: 0 5px; border: 1px solid var(--border); border-radius: 5px; color: var(--muted); }
.tabpanel { background: var(--card); border: 1px solid var(--border); border-top: none; border-radius: 0 0 8px 8px;
  padding: 12px 14px; margin: 0 0 16px; }
.tabsub { color: var(--muted); font-size: 12px; margin-bottom: 8px; }
.note-adds { display: flex; gap: 8px; flex-wrap: wrap; }
.note-add { font-size: 12px; padding: 4px 10px; }
.chords { display: block; }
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
  box-shadow: 0 1px 4px var(--shade-2);
  cursor: pointer;
  opacity: 0;
  transition: opacity .12s;
}
.song-chord:hover .chord-edit { opacity: 1; }
.chord-edit:hover { border-color: var(--accent); color: var(--accent); }
.mbadge { font-size: 13px; font-weight: 600; padding: 5px 10px; border-radius: 8px; background: var(--chip-bg); white-space: nowrap; }
.mbadge.num { font-family: var(--mono); font-weight: 500; }
.fmtbadge { font-size: 11px; font-weight: 700; letter-spacing: .5px; padding: 3px 7px; border-radius: 6px;
  border: 1px solid var(--border-strong); color: var(--muted); }
.msep { width: 1px; height: 20px; background: var(--border); }

.chord-edit.on {
  opacity: 1;
  color: var(--accent);
  border-color: var(--accent);
}


/* Transposition stepper, deliberately shaped like the tempo one it sits next to
   — same 24px square buttons, same tabular readout — so the pair reads as one
   group of "things that change what you hear". */
.tpsec { display: inline-flex; align-items: center; gap: 4px; color: var(--fg); }
.tpsec .tpbtn {
  width: 24px; height: 24px; padding: 0; border-radius: 6px;
  border: 1px solid var(--border); background: var(--bg); color: var(--fg);
  font-size: 16px; line-height: 1; cursor: pointer;
}
.tpsec .tpbtn:hover:not(:disabled) { background: var(--border); }
.tpsec .tpbtn:disabled { opacity: .4; cursor: not-allowed; }
.tpsec .tpval {
  min-width: 52px; text-align: center; padding: 3px 6px; border-radius: 6px;
  border: 1px solid var(--border); background: var(--bg);
  font-variant-numeric: tabular-nums; font-size: 13px; white-space: nowrap;
}
.tpsec.on .tpval { color: var(--accent); border-color: var(--accent); cursor: pointer; }
.tpsec .tplbl { font-size: 10px; color: var(--muted); margin-right: 3px; }
.tpsec.on .tplbl { color: inherit; opacity: .7; }

/* sound cues. Positions run over an inset track (10px each side) so a cue on
   the downbeat is not cut by the bar's edge. View: a pin straddling the tile's
   bottom edge. Edit: the bar grows a rail underneath, one stop per subdivision. */
.cuepins, .cuerail { position: absolute; left: 10px; right: 10px; pointer-events: none; }
.cuepins { bottom: -2px; height: 0; z-index: 3; }
.cuepins i {
  position: absolute; bottom: 0; width: 9px; height: 9px; margin-left: -4.5px; border-radius: 50%;
  background: var(--accent); box-shadow: 0 0 0 2px var(--bg), 0 1px 3px var(--shade-3);
}
.bar.cueing { padding-bottom: 22px; }
.cuerail { bottom: 3px; height: 16px; pointer-events: auto; z-index: 2; }
.cuerail::before {
  content: ''; position: absolute; left: -6px; right: -6px; top: 7px; height: 2px; border-radius: 1px;
  background: color-mix(in srgb, var(--fg) 14%, transparent);
}
.cuestop {
  position: absolute; top: 0; height: 16px; transform: translateX(-50%); padding: 0; border: none; background: none;
  cursor: pointer; display: flex; align-items: center; justify-content: center;
}
.cuestop i {
  width: 4px; height: 4px; border-radius: 50%; background: color-mix(in srgb, var(--fg) 38%, var(--bg));
  transition: transform .12s, background .12s;
}
.cuestop.beat i { width: 7px; height: 7px; background: color-mix(in srgb, var(--fg) 62%, var(--bg)); }
.cuestop:hover i { background: var(--accent); transform: scale(1.5); }
.cuestop.on i { opacity: 0; } /* the pin sits here */
.cuepins.rail { bottom: 6.5px; }
.cuepins.rail i { box-shadow: 0 0 0 2px var(--bg), 0 0 7px color-mix(in srgb, var(--accent) 70%, transparent); }
.cuerow input[type="range"] { width: 110px; }
.cuerow .db { font-variant-numeric: tabular-nums; min-width: 6ch; text-align: right; }
@media print { .cuepins, .cuerail { display: none; } }

/* annotations */
.bar.annotated {
  box-shadow: inset 0 0 0 1.5px color-mix(in srgb, var(--accent) 45%, transparent);
}
.bar.playing {
  outline: 3px solid var(--playing);
  outline-offset: 1px;
  box-shadow: 0 0 9px color-mix(in srgb, var(--playing) 55%, transparent);
  border-radius: 8px;
}
/* start bar (click-to-set play position) draws no ring of its own — the red
   .playing outline already marks the current bar; a second yellow ring on the
   same bar just read as noise. */
.bar.pick { cursor: pointer; user-select: none; }
.section:not(.sheet-playing) .bar.pick:hover { background: color-mix(in srgb, var(--fg) 10%, transparent); }
/* loop region (committed) + live drag selection: tint + yellow ring; the red
   .playing ring wins on the bar being played */
.bar.loop { background: color-mix(in srgb, var(--accent) 18%, transparent); }
.bar.loopsel { background: color-mix(in srgb, var(--accent) 30%, transparent); }
.bar.loop:not(.playing), .bar.loopsel:not(.playing) { outline: 2px solid var(--accent); outline-offset: 1px; }
.linkbtn {
  background: none; border: none; padding: 0; margin-left: 4px;
  color: var(--accent); cursor: pointer; font: inherit; text-decoration: underline;
}

/* the whole transport (bar + open config panels) sticks together below the
   app header, so the panel stays attached to the floating bar while scrolling. */
/* The floating shell (.transport / .playbar) and the shared control atoms (play,
   ico, tempo stepper, readout, metronome) live in components/transport/*. Only
   the SONG-specific bar pieces stay here; they're slotted into <TransportBar> and
   keep this component's scope, so these rules still reach them. */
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
/* quick mix: fixed right sidebar, full height (the transport stops at its edge) */
.qmix {
  position: fixed; top: 0; right: 0; bottom: 0; z-index: 41; width: var(--rsb-w, 300px);
  overflow-y: auto; display: flex; flex-direction: column; gap: 6px;
  padding: 18px 14px; background: var(--sidebar); border-left: 1px solid var(--border); font-size: 13px;
}
@media (max-width: 899px) { .qmix { display: none; } }
.qmix-head { display: flex; align-items: baseline; gap: 8px; font-weight: 600; margin-bottom: 6px; }
.qmix-head .muted { font-weight: 400; font-size: 12px; }
.qmix-x { margin-left: auto; padding: 0 4px; background: none; border: none; color: var(--muted); font-size: 18px; line-height: 1; }
.qmix-x:hover:not(:disabled) { color: var(--fg); }
/* line 1: dot, name, M, S - line 2: volume across, percentage */
.qrow { display: grid; grid-template-columns: 10px minmax(0, 1fr) auto auto; align-items: center; gap: 4px 8px;
  padding: 8px 0; border-bottom: 1px solid var(--border); }
.qrow .qvol { grid-column: 2 / 4; }
.qrow.off .qname { opacity: .45; }
.qrow .ptdot { width: 10px; height: 10px; border-radius: 50%; }
.qname { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.qvol { width: 100%; }
.qpct { text-align: right; font-family: var(--mono); font-size: 11px; color: var(--muted); }
/* tempo section on the top row: metronome + bpm stepper + snapshots */
.playbar .tempochip { display: inline-flex; align-items: center; gap: 6px; padding: 5px 10px; font-size: 13px;
  border-radius: 8px; color: var(--fg); }
.playbar .tempochip.on { border-color: var(--accent); background: var(--active-bg); }
.playbar .tempochip b { font-variant-numeric: tabular-nums; }
.playbar .tempochip .tc-unit, .playbar .tempochip .tc-caret { color: var(--muted); font-size: 11px; }
/* settings caret glued to an IconToggle (metronome, cues) */
.playbar .subcaret { margin-left: -6px; padding: 5px 3px; background: none; border: none; color: var(--muted); font-size: 10px; cursor: pointer; border-radius: 5px; }
.playbar .subcaret:hover, .playbar .subcaret.on { color: var(--fg); }
.playbar .tempochip .tc-snap { color: var(--accent); font-size: 12px; }
/* Tempo / More menus: floating panels (teleported to body) */
.tmenu-veil { position: fixed; inset: 0; z-index: 1500; }
.tmenu { position: fixed; z-index: 1501; display: flex; flex-direction: column; gap: 10px; padding: 14px 16px;
  background: var(--card); border: 1px solid var(--border-strong); border-radius: 12px;
  box-shadow: 0 16px 40px var(--shade-3); font-size: 13px; color: var(--fg); }
.tmenu .tm-title { font-weight: 600; }
.tmenu .tm-label { font-size: 11px; font-weight: 600; color: var(--muted); }
.tmenu .tm-row { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.tmenu .tm-item > span:first-child { flex: 1; }
.tmenu .tm-sep { height: 1px; background: var(--border); }
.tmenu label.tm-item { cursor: pointer; }
.tmenu .tm-link { width: 100%; padding: 0; background: none; border: none; color: var(--fg); text-align: left; font: inherit; font-size: 13px; }
.tmenu .tm-link kbd { font: 11px var(--mono); padding: 1px 6px; border: 1px solid var(--border-strong); border-radius: 5px; color: var(--muted); }
.tmenu .tempotabs { display: flex; flex-wrap: wrap; gap: 6px; }
.tmenu .tempopick { display: none; max-width: 160px; padding: 4px 6px; font: inherit; font-size: 12px; background: var(--bg); color: var(--fg); border: 1px solid var(--border); border-radius: 7px; }
.tmenu .segtoggle { display: inline-flex; border: 1px solid var(--border); border-radius: 7px; overflow: hidden; }
.tmenu .segtoggle button { padding: 3px 10px; border: none; border-radius: 0; background: none; color: var(--muted); font-size: 12px; }
.tmenu .segtoggle button.on { background: var(--accent); color: var(--on-accent); font-weight: 600; }
/* segmented MIDI|Track and Chords|Tab toggle (the view toggle also sits in the
   "Play this song" bar, to read the tab without playing) */
.playbar .segtoggle, .playthis-bar .segtoggle { display: inline-flex; border: 1px solid var(--border); border-radius: 7px; overflow: hidden; }
.playbar .segtoggle button, .playthis-bar .segtoggle button { border: none; border-radius: 0; min-height: 32px; padding: 5px 11px; color: var(--muted); background: transparent; }
.playbar .segtoggle button + button, .playthis-bar .segtoggle button + button { border-left: 1px solid var(--border); }
.playbar .segtoggle button.on, .playthis-bar .segtoggle button.on { background: var(--accent); color: var(--on-accent); font-weight: 600; }
.playbar .segtoggle button:disabled, .playthis-bar .segtoggle button:disabled { color: var(--muted); opacity: 0.4; cursor: not-allowed; }
/* active segment tinted by what it selects (source / view) */
.playbar .seg-src button.on { background: var(--modec, var(--accent)); color: var(--ink-on-color); }
.playbar .seg-view button.on, .playthis-bar .seg-view button.on { background: var(--viewc, var(--accent)); color: var(--ink-on-color); }
.playbar .segtoggle button:not(.on):not(:disabled):hover, .playthis-bar .segtoggle button:not(.on):not(:disabled):hover { background: var(--border); }
/* the track picker under the "Play this song" bar: a card of its own, not docked */
.readstrip { border: 1px solid var(--border); border-radius: 8px; margin: -4px 0 12px; }
.playbar .savemix { padding: 4px 10px; font-size: 12px; border-radius: 7px; color: var(--muted); }
.playbar .savemix.dirty { background: var(--accent); color: var(--on-accent); border-color: var(--accent); font-weight: 600; }
.playbar label { display: flex; align-items: center; gap: 5px; }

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
.ttab.on { background: var(--c); color: var(--ink-on-color); font-weight: 600; border-color: var(--c); }
.ttab.add { font-weight: 700; }
.ttab .tdel { cursor: pointer; opacity: 0.7; }
.ttab .tdel:hover { opacity: 1; }
.ttab .tdel.disabled { pointer-events: none; opacity: 0.3; }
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
/* name | slider | value, one control per row */
.cfgpanel label { display: grid; grid-template-columns: 78px 1fr 52px; align-items: center; gap: 10px; }
.cfgpanel label > input[type='range'] { width: 100%; }
.cfgpanel label > select { justify-self: start; }
.cfgpanel .small { font-size: 11px; margin: 0; }
/* mixer: master bus row on top, per-stem rows below; columns kept aligned with a
   shared grid template so every volume slider / % lines up vertically */
.cfgpanel .mixer { display: flex; flex-direction: column; gap: 4px; max-width: 520px; }
.cfgpanel .stem {
  display: grid; align-items: center; gap: 6px; padding: 2px 4px; border-radius: 6px;
  grid-template-columns: 18px 24px 24px 36px 110px 1fr 48px 62px 22px;
}
.cfgpanel .stem.drop { outline: 1px dashed var(--accent); outline-offset: -1px; }
.cfgpanel .stem .grip { cursor: grab; color: var(--muted); user-select: none; font-size: 13px; text-align: center; }
.cfgpanel .stem .grip:active { cursor: grabbing; }
.cfgpanel .stem .stem-name { font-size: 12px; padding: 2px 5px; min-width: 0; }
/* name pill: colored tag, click to edit */
.cfgpanel .stem .pill {
  display: inline-flex; align-items: center; cursor: pointer; justify-self: start;
  padding: 2px 10px; border-radius: 999px; color: var(--on-fill); font-size: 12px; font-weight: 600;
  white-space: nowrap; max-width: 100%; overflow: hidden; text-overflow: ellipsis;
}
.cfgpanel .stem .stem-vol { width: 100%; }
.cfgpanel .stem .vpct { text-align: right; font-variant-numeric: tabular-nums; }
.cfgpanel .stem .del { color: var(--muted); padding: 1px 4px; }
.cfgpanel .stem .del:hover { color: var(--accent); }
/* master seek bar: own line under the master row, spanning all columns */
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
/* add-track file-input styled as a bar icon button (it's a <label>, not an atom,
   so it needs the icon-button rules the shared atoms carry themselves) */
.midi-err { color: var(--danger); font-size: 12px; }
/* on/off toggle button (humanizer) */
.toggle { padding: 3px 10px; border: 1px solid var(--border); background: var(--bg); color: var(--muted); border-radius: 7px; cursor: pointer; font-size: 12px; }
.toggle.on { border-color: var(--accent); color: var(--accent); }
.toggle:disabled { opacity: .4; cursor: not-allowed; }
/* compact icon button (trashbin remove) */
.iconbtn { padding: 3px 8px; border: 1px solid var(--border); background: var(--bg); border-radius: 7px; cursor: pointer; font-size: 14px; line-height: 1; }
.iconbtn:hover:not(:disabled) { background: var(--border); }
.iconbtn.danger:hover:not(:disabled) { border-color: var(--danger); }
.iconbtn:disabled { opacity: .4; cursor: not-allowed; }
/* colour | M | S | VU | instrument | octave | volume | pan | reverb | chorus */
/* channel rows stay compact; the pedalboard row (.fxrow) takes the full panel width */
.midi-mixer .mrow, .midi-mixer > .trow, .midi-headrow { max-width: 940px; }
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
/* (the pedal-card styles live in PedalBoard.vue with the markup) */
/* channel presets picker (instrument + fx bundles, global) */
.midi-mixer .fxpresets { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.midi-mixer .fxpresets .fxpsel { max-width: 150px; background: var(--bg); color: var(--fg);
  border: 1px solid var(--border); border-radius: 6px; padding: 2px 5px; font-size: 12px; }
.midi-mixer .fxpresets .del:hover:not(:disabled) { color: var(--danger); border-color: var(--danger); }
/* colored track-name pill + drag grip, like the backing stems */
.midi-mixer .grip { cursor: grab; color: var(--muted); user-select: none; text-align: center; font-size: 13px; }
.midi-mixer .grip:active { cursor: grabbing; }
.midi-mixer .mrow.drop { outline: 1px dashed var(--accent); outline-offset: -1px; }
.midi-mixer .pill { padding: 2px 8px; border-radius: 10px; color: var(--on-fill); font-size: 12px; line-height: 1.4;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
/* track-colour dot, shared look with the backing-stem colour pill */
.midi-mixer .mrow { padding: 2px 0; }
.midi-mixer .minst { background: var(--bg); color: var(--fg); border: 1px solid var(--border); border-radius: 6px; padding: 2px 4px; font-size: 12px; max-width: 100%; }
/* instrument button: looks like the old select, opens the fuzzy-search modal */
.midi-mixer .minst-btn { cursor: pointer; text-align: left; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 3px 6px; }
.midi-mixer .minst-btn:hover { border-color: var(--accent); }
.midi-mixer .moct { display: inline-flex; align-items: center; gap: 3px; font-size: 11px; color: var(--muted); }
.midi-mixer .moct button { width: 18px; height: 18px; padding: 0; line-height: 1; border: 1px solid var(--border); background: var(--bg); color: var(--fg); border-radius: 4px; cursor: pointer; }
.midi-mixer .moct button:disabled { opacity: .3; cursor: not-allowed; }
.midi-mixer .moct b { min-width: 12px; text-align: center; }
.midi-headrow { font-size: 10px; color: var(--muted); padding: 2px 0; }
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
.midi-mixer .ovr-add:disabled { opacity: .35; cursor: not-allowed; }
/* bound-override tag: 🎵 name + remove × */
.midi-mixer .ovr-tag { display: inline-flex; align-items: center; gap: 4px; font-size: 11px; min-width: 0;
  padding: 1px 4px 1px 6px; border-radius: 10px; color: var(--accent);
  background: color-mix(in srgb, var(--accent) 14%, transparent);
  border: 1px solid color-mix(in srgb, var(--accent) 35%, transparent); }
.midi-mixer .ovr-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 110px; }
.midi-mixer .ovr-del { border: none; background: none; color: var(--accent); cursor: pointer; font-size: 14px; line-height: 1; padding: 0 1px; opacity: .7; }
.midi-mixer .ovr-del:hover { opacity: 1; color: var(--danger); }
.midi-mixer .ovr-del:disabled { opacity: .3; cursor: not-allowed; }
/* audio-override picker modal */
.ovr-modal { position: fixed; inset: 0; z-index: 1100; display: flex; align-items: center; justify-content: center;
  background: var(--scrim); backdrop-filter: blur(3px); }
.ovr-modal-box { width: min(360px, 92vw); max-height: 70vh; display: flex; flex-direction: column;
  background: var(--card); border: 1px solid var(--border); border-radius: 12px; overflow: hidden;
  box-shadow: 0 20px 60px var(--shade-3); }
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
/* phone track list (see the max-width: 640px block) */
.phonetracks {
  display: none; flex-direction: column; gap: 4px; max-height: 45vh; overflow-y: auto;
  padding: 8px 12px; background: var(--card); border-top: 1px solid var(--border); font-size: 13px;
}
.phonetracks .ptrow { display: flex; align-items: center; gap: 8px; min-height: 36px; }
.phonetracks .ptrow.off .ptname { opacity: .45; }
.phonetracks .ptdot { flex: none; width: 10px; height: 10px; border-radius: 50%; }
.phonetracks .ptname { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.phonetracks .chbtn { min-width: 36px; min-height: 32px; }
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
.section:not(.sheet-playing) .bar:hover .annot-btn { opacity: .45; }
.section:not(.sheet-playing) .bar:hover .annot-btn:hover { opacity: 1; }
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
  box-shadow: 0 6px 20px var(--shade-3);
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

/* phone: the transport keeps ONLY the essentials (user's spec): the MIDI/Track
   switch, the tempo stepper + snapshot picker, back-to-start / play / stop, master EQ, and the full-width
   seek bar + timecode. Every other switch (chords/tab view, GP/auto, metronome,
   count-in, autoscroll, loop, mute/volume, queue, gear, ⋯) is
   desktop-only — no hidden drawer, they're simply gone on a phone. */
@media (max-width: 640px) {
  .playbar .muted { display: none; }   /* loop info text */
  .playbar .spacer { display: none; }
  .playbar .vsep { display: none; }
  .tmenu .tempopick { display: inline-block; }
  .playbar .segtoggle button { padding: 4px 8px; }
  .playbar .tempochip .tc-snap, .playbar .tempochip .tc-unit { display: none; }
  .playbar .segtoggle:not(.seg-src),   /* chords/tab view */
  .tmenu .tempotabs,                   /* speed snapshot tabs (a select replaces them) */
  .playbar .queue-wrap,
  .ctlrow .volgrp { display: none; }   /* mute + volume */
  /* the gear opens the compact track list, not the desktop mixer */
  .cfgpanel { display: none; }
  .phonetracks { display: flex; }
  .ctlrow { gap: 6px 8px; padding-top: 6px; }
  .ctlrow .posbox { padding: 2px 8px; }
  .ctlrow .posbox b { font-size: 14px; }
  .ctlrow .posbox small { display: none; }
  .chip { font-size: 17px; }
  .chip.multi { font-size: 14px; }

  /* Chord grid takes the whole width. The desktop layout splits the row between
     the grid and the lyrics with a draggable splitter, so the grid carries
     flex-grow:0 and a 320px floor — on a phone that pinned it to 320px and left
     the rest of the line empty instead of filling it. Here it grows, the floor
     goes (nothing left to sit beside it), and the lyrics stack underneath. */
  .barchords { flex: 1 1 100%; min-width: 0; }
  .colgrip { display: none; }        /* dragging the split is a mouse affordance */
  .secrow .lyrics { flex: 1 1 100%; }
}
</style>
