<script setup>
// Create: author a chord grid in a chosen key and play it with the bourdon drone.
// Reuses the song sheet's look (bar boxes, degree colours, floating config bar)
// and music-theory helpers. Structures are stored client-side in localStorage.
import { ref, reactive, computed, watch, onMounted, onUnmounted } from 'vue'
import { createPlayer } from '../playback.js'
import { fetchPattern, ensurePatternSynth, synthState } from '../drumPattern.js'
import { searchSongs, getSong } from '../api.js'
import { diatonicChords, chordDegree, MODES } from '../music.js'
import { useChordTiles } from '../chordTiles.js'
import { chordShape } from '../chordlib.js'
import ChordDiagram from '../components/ChordDiagram.vue'
import Knob from '../components/Knob.vue'
import PedalBoard, { PEDAL_DEF } from '../components/PedalBoard.vue'
import InstrumentPicker from '../components/InstrumentPicker.vue'
import { GM_NAMES } from '../midiPlayer.js'
import TransportBar from '../components/transport/TransportBar.vue'
import PlayButton from '../components/transport/PlayButton.vue'
import IconToggle from '../components/transport/IconToggle.vue'
import TempoStepper from '../components/transport/TempoStepper.vue'
import MetronomeSettings from '../components/transport/MetronomeSettings.vue'
import TimeReadout from '../components/transport/TimeReadout.vue'
import { askConfirm } from '../dialog.js'

// --- persisted drone params (bourdon voice), like the old synth panel -------
const params = ref(loadJSON('createDrone', {
  wave: 'sawtooth', octave: 2, volume: -15, wet: 0.45,
  cutoff: 1200, filterQ: 1, detune: 0, spread: 30,
  attack: 0.12, decay: 0.3, sustain: 0.85, release: 0.8,
}))
watch(params, (v) => localStorage.setItem('createDrone', JSON.stringify(v)), { deep: true })

// --- saved structures: [{ id, name, key, bpm, beatsPerBar, chords }] --------
const structures = ref(loadJSON('createStructures', []))
const selId = ref(structures.value[0]?.id || null)
const cur = computed(() => structures.value.find((s) => s.id === selId.value) || null)
watch(structures, (v) => localStorage.setItem('createStructures', JSON.stringify(v)), { deep: true })

function loadJSON(key, fallback) {
  try { return JSON.parse(localStorage.getItem(key)) ?? fallback } catch { return fallback }
}
function newStruct() {
  const s = { id: 'c' + Date.now().toString(36), name: 'New structure', key: 'C Major', bpm: 90, beatsPerBar: 4, chords: 'C G Am F' }
  structures.value = [...structures.value, s]
  selId.value = s.id
}
async function delStruct(id) {
  if (!await askConfirm('Delete this structure?')) return
  structures.value = structures.value.filter((s) => s.id !== id)
  if (selId.value === id) selId.value = structures.value[0]?.id || null
  stop()
}
// migrate older structures that have no key
watch(cur, (c) => { if (c && c.key == null) c.key = 'C Major' }, { immediate: true })

// --- key helper -------------------------------------------------------------
const NOTE_NAMES = ['C', 'C#', 'D', 'Eb', 'E', 'F', 'F#', 'G', 'Ab', 'A', 'Bb', 'B']
const keyNote = computed(() => (cur.value?.key || 'C Major').match(/^([A-G][#b]?)/)?.[1] || 'C')
// the mode word of the key ("Major", "Minor", "Mixolydian", …) — see music.MODES
const keyMode = computed(() => {
  const w = ((cur.value?.key || '').match(/^[A-G][#b]?\s+(\w+)/) || [])[1] || 'Major'
  const norm = w.charAt(0).toUpperCase() + w.slice(1).toLowerCase()
  return MODES.includes(norm) ? norm : (/minor|aeolian/i.test(w) ? 'Minor' : 'Major')
})
function setKey(note, mode) { if (cur.value) cur.value.key = `${note} ${mode}` }
// picker label: show the church-mode name behind the common one (Major = Ionian,
// Minor = Aeolian) — the stored key string keeps the common word.
function modeLabel(m) {
  if (m === 'Major') return 'Major (Ionian)'
  if (m === 'Minor') return 'Minor (Aeolian)'
  return m
}

// diatonic chords of the current key, with degree colour + guitar shape
const scale = computed(() => (cur.value ? diatonicChords(cur.value.key) : []))
// filled degree tiles + flat degree colour, shared with the song sheet grid
const { tileStyle, chordColor } = useChordTiles(() => cur.value?.key || 'C Major')
function degree(name) { return cur.value ? chordDegree(cur.value.key, name) : '' }
function shapeOf(name) { return chordShape(name) || { frets: null, base_fret: 0 } }
function addChord(name) {
  if (!cur.value) return
  const c = (cur.value.chords || '').trimEnd()
  cur.value.chords = c ? c + ' ' + name : name
}

// --- known progressions (realized against the current key) ------------------
const PRESETS = [
  { label: 'I–IV–V', romans: ['I', 'IV', 'V'] },
  { label: 'I–V–vi–IV', romans: ['I', 'V', 'vi', 'IV'] },
  { label: 'I–vi–IV–V (50s)', romans: ['I', 'vi', 'IV', 'V'] },
  { label: 'ii–V–I (7ths)', romans: ['ii', 'V', 'I'], seventh: true },
  { label: '12-bar blues', romans: ['I', 'I', 'I', 'I', 'IV', 'IV', 'I', 'I', 'V', 'IV', 'I', 'V'], seventh: true },
]
const ROMAN_IDX = { i: 0, ii: 1, iii: 2, iv: 3, v: 4, vi: 5, vii: 6 }
function applyPreset(p) {
  const dia = diatonicChords(cur.value?.key)
  if (!dia.length) return
  cur.value.chords = p.romans.map((r) => {
    const nm = dia[ROMAN_IDX[r.replace(/°/g, '').toLowerCase()]]?.name || r
    return p.seventh ? nm + '7' : nm
  }).join(' ')
}

// --- parse the chord text into bars -----------------------------------------
// whitespace = one bar each; "," = chords within a bar; "|" is ignored.
const bars = computed(() => {
  if (!cur.value) return []
  const toks = String(cur.value.chords || '').replace(/\|/g, ' ').split(/\s+/).filter(Boolean)
  return toks.map((t, i) => ({ absBar: i + 1, chords: t.split(',').filter(Boolean) }))
})

// --- metronome (volume + per-beat click pattern, like the song sheet) -------
const metroVol = ref(Number(localStorage.getItem('createMetroVol') ?? -14))
watch(metroVol, (v) => localStorage.setItem('createMetroVol', v))
const clicks = ref([])
watch(() => Number(cur.value?.beatsPerBar) || 4, (n) => {
  const cu = clicks.value
  clicks.value = Array.from({ length: n }, (_, i) => (cu[i] != null ? cu[i] : i === 0 ? 2 : 1))
}, { immediate: true })
function cycleClick(i) { const nx = [...clicks.value]; nx[i] = (nx[i] + 1) % 3; clicks.value = nx }

// --- pattern overlays (drum + bass, stackable) --------------------------------
// Load the bass/drum patterns (_patterns/<type>/, kept out of the song library)
// and loop them together over
// the grid: their MIDI events (percussion hits AND bass notes) are re-scheduled
// beat-relative on the same Tone transport as the bourdon, so they all follow the
// grid tempo. Several patterns stack — e.g. one drum + one bass under the chords.
// The picker shows each pattern's length (bars, from the index) so you can avoid
// stacking patterns of wildly different lengths; loaded rows show exact beats.
const patternList = ref([])   // [{id, title, bars, pattern_type, tags}] — category=pattern
const overlays = ref([])      // [{ id, title, vol, data: {drums,notes,beats}|null, err }]

// default per-overlay mixer strip: fingered bass, centred, a touch of reverb
const MIX_DEF = { prog: 33, pan: 0, rev: 0.2, cho: 0, oct: 0 }
function persistOverlays() {
  localStorage.setItem('createOverlays', JSON.stringify(
    overlays.value.map((o) => ({ id: o.id, vol: o.vol, mute: o.mute, solo: o.solo, mix: o.mix, pedal: o.pedal }))))
}
// instrument picker (the shared fuzzy modal, same as the song mixer)
const instPickOverlay = ref(null)
const instOptions = computed(() =>
  GM_NAMES.map((nm, p) => ({ key: 'gm:' + p, name: nm, font: 'GM', tags: 'gm' })))
function pickInstrument(opt) {
  const o = instPickOverlay.value
  if (o) { o.mix = { ...o.mix, prog: Number(opt.key.slice(3)) }; persistOverlays() }
  instPickOverlay.value = null
}
// which overlay's pedalboard is open (id), like the song mixer's FX button
const pedalOpenId = ref(null)
function pedalActive(o) {
  const p = o.pedal
  return !!p && Object.keys(PEDAL_DEF).some((k) => p[k] && p[k].on)
}
function patchOverlayPedal(o, stage, part) {
  const cur = o.pedal || JSON.parse(JSON.stringify(PEDAL_DEF))
  o.pedal = { ...cur, [stage]: { ...cur[stage], ...part } }
  persistOverlays()
}
async function addOverlay(id, vol = 1, applyGrid = true, saved = null) {
  const song = patternList.value.find((s) => String(s.id) === String(id))
  if (!song || overlays.value.some((o) => String(o.id) === String(id))) return
  // reactive BEFORE push: the async fetch below assigns row.data through this
  // very reference — a raw object would mutate the underlying target without
  // triggering Vue, leaving the strip stuck on "loading…" until a re-render.
  const row = reactive({
    id: song.id, title: song.title, vol, data: null, err: '',
    mute: !!(saved && saved.mute), solo: !!(saved && saved.solo),
    mix: { ...MIX_DEF, ...(saved && saved.mix) }, pedal: (saved && saved.pedal) || null,
  })
  overlays.value.push(row)
  persistOverlays()
  try { row.data = await fetchPattern(song.id) }
  catch (e) { row.err = String(e?.message || e); return }
  ensurePatternSynth().catch(() => { /* no soundfont — fallback kit will cover */ })
  // A BASS pattern implies a harmony: pull its chord grid into the structure
  // (chords + key + meter) so the bourdon drones the chords the bass line walks —
  // a bass loop under an unrelated grid just clashes. Drum patterns don't touch
  // the grid. (Restores from localStorage skip this: applyGrid=false.)
  if (applyGrid && row.data.notes.length) applyPatternGrid(row)
}
// Load the pattern's own chord grid into the current structure. Flattens the
// parsed song's bars into the create syntax (space = bar, comma = splits within
// a bar; chordless bars sustain the previous chord).
async function applyPatternGrid(row) {
  try {
    const s = await getSong(row.id)
    const toks = []
    let last = ''
    for (const sec of s.sections || []) {
      for (const b of sec.bars || []) {
        const chs = (b.chords || []).filter(Boolean)
        if (chs.length) { toks.push(chs.join(',')); last = chs[chs.length - 1] }
        else if (last) toks.push(last)
      }
    }
    if (!toks.length || !cur.value) return
    cur.value.chords = toks.join(' ')
    if (s.metadata?.key) cur.value.key = s.metadata.key
    const sig = String(s.metadata?.time_signatures || '').match(/^(\d+)\//)
    if (sig) cur.value.beatsPerBar = Number(sig[1])
  } catch { /* keep the current grid */ }
}
function removeOverlay(i) { overlays.value.splice(i, 1); persistOverlays() }
// pattern picker modal: search over title + labels; a row's labels are its
// type (the _patterns/<type>/ folder: drum/bass) plus any user tags (blues…)
const pickerOpen = ref(false)
const pickerQuery = ref('')
function patLabels(s) { return [...new Set([s.pattern_type, ...(s.tags || [])].filter(Boolean))] }
const pickerFiltered = computed(() => {
  const q = pickerQuery.value.trim().toLowerCase()
  if (!q) return patternList.value
  return patternList.value.filter((s) =>
    (s.title || '').toLowerCase().includes(q) || patLabels(s).some((t) => t.toLowerCase().includes(q)))
})
function isStacked(id) { return overlays.value.some((o) => String(o.id) === String(id)) }
function onPickerKey(e) { if (e.key === 'Escape') pickerOpen.value = false }
// what the player consumes each beat: only the successfully loaded overlays
// solo semantics like the song mixer, across the WHOLE board (patterns + drone):
// any solo -> only soloed strips sound
const anySolo = computed(() => droneSolo.value || overlays.value.some((o) => o.solo))
const activeOverlays = computed(() => overlays.value.filter((o) => o.data).map((o) => ({
  ...o.data, vol: o.vol, mix: o.mix, pedal: o.pedal,
  mute: o.mute || (anySolo.value && !o.solo),
})))
const droneAudible = computed(() => !droneMute.value && (!anySolo.value || droneSolo.value))
onMounted(async () => {
  try { patternList.value = (await searchSongs({ category: 'pattern', limit: 200, sort: 'title' })).songs } catch { /* none */ }
  // restore the saved stack (ids + volumes)
  let saved = []
  try { saved = JSON.parse(localStorage.getItem('createOverlays') || '[]') } catch { /* reset */ }
  for (const s of saved) addOverlay(s.id, s.vol, false, s) // restore: keep mix, don't re-clobber the grid
})

// --- drone mixer strip (mute / pan live in the same mixer as the overlays) ---
const droneMute = ref(localStorage.getItem('createDroneMute') === '1')
watch(droneMute, (v) => localStorage.setItem('createDroneMute', v ? '1' : '0'))
const droneSolo = ref(localStorage.getItem('createDroneSolo') === '1')
watch(droneSolo, (v) => localStorage.setItem('createDroneSolo', v ? '1' : '0'))
const dronePan = ref(parseFloat(localStorage.getItem('createDronePan')) || 0)
watch(dronePan, (v) => localStorage.setItem('createDronePan', String(v)))

// total bars of the COMMON cycle: the grid extended to the longest overlay
// (missing chord bars play as silence — spec: track length == drum length)
const totalBars = computed(() => {
  const bpb = Number(cur.value?.beatsPerBar) || 4
  let beats = bars.value.length * bpb
  for (const ov of activeOverlays.value) beats = Math.max(beats, Math.ceil(ov.beats / bpb) * bpb)
  return Math.max(1, Math.ceil(beats / bpb))
})
// the FULL cycle as tiles: chord bars first, then dark SILENCE tiles for the
// padding bars a longer pattern adds (song-sheet style, 𝄽 on black)
const displayBars = computed(() => {
  const out = [...bars.value]
  for (let n = bars.value.length + 1; n <= totalBars.value; n++) out.push({ absBar: n, chords: [], silence: true })
  return out
})
// click a grid bar: live jump while playing, or start playback from that bar
function seekTo(absBar) {
  if (player) { player.seekBar(absBar); currentBar.value = absBar; return }
  play()
  if (player) { player.seekBar(absBar); currentBar.value = absBar }
}

// --- transport (play / pause / stop, mirroring the song sheet) ---------------
const playing = ref(false)
const paused = ref(false) // stopped mid-grid, position kept (resume vs restart)
const currentBar = ref(0)
const metronome = ref(false)
const cfgOpen = ref(false)
let player = null

function play() {
  stop()
  if (!cur.value || !bars.value.length) return
  currentBar.value = 0
  player = createPlayer({
    bpm: () => Number(cur.value?.bpm) || 90,
    beatsPerBar: Number(cur.value.beatsPerBar) || 4,
    bars: bars.value.map((b) => ({ absBar: b.absBar, chord: b.chords[0], chords: b.chords })),
    opts: () => ({
      metronome: metronome.value, bass: droneAudible.value, metroVol: metroVol.value, clicks: clicks.value,
      loop: true, overlays: activeOverlays.value, dronePan: dronePan.value, ...params.value, // create ALWAYS loops
    }),
    onBar: (ab) => { currentBar.value = ab },
    onStop: () => { playing.value = false; paused.value = false; currentBar.value = 0; player = null },
  })
  playing.value = true
  paused.value = false
}
// play button: play → pause (keep position) → resume; a fresh start when idle
function togglePlay() {
  if (playing.value) { if (player) player.pause(); playing.value = false; paused.value = true; return }
  if (paused.value && player) { player.resume(); playing.value = true; paused.value = false; return }
  play()
}
// stop / return to the top: tears the player down and rewinds to bar 1
function stop() {
  if (player) { player.stop(); player = null }
  playing.value = false
  paused.value = false
  currentBar.value = 0
}
// the player captures its bars/tempo at creation — restart on a structural change
watch([() => cur.value?.beatsPerBar, () => cur.value?.chords, selId], () => {
  if (playing.value) play()
})

onMounted(() => { if (!structures.value.length) newStruct() })
onUnmounted(() => stop())
</script>

<template>
  <div class="create">
    <!-- structures sidebar -->
    <div class="clist">
      <div class="chead">
        <strong>Structures</strong>
        <button class="addbtn" @click="newStruct" title="New structure" aria-label="New structure">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round">
            <line x1="12" y1="5" x2="12" y2="19" /><line x1="5" y1="12" x2="19" y2="12" />
          </svg>
        </button>
      </div>
      <ul>
        <li v-for="s in structures" :key="s.id" :class="{ on: s.id === selId }" @click="selId = s.id">
          <span class="nm">{{ s.name || '(unnamed)' }}</span>
          <button class="del" @click.stop="delStruct(s.id)" title="Delete">×</button>
        </li>
        <li v-if="!structures.length" class="muted">No structures yet.</li>
      </ul>
    </div>

    <div class="cmain" v-if="cur">
      <!-- floating transport — the SAME shell + atoms as the song sheet -->
      <TransportBar>
        <PlayButton :playing="playing" @click="togglePlay" />
        <IconToggle round title="Stop / back to the top" :disabled="!playing && !paused" @click="stop">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round">
            <rect x="6" y="6" width="12" height="12" rx="1" />
          </svg>
        </IconToggle>
        <IconToggle :on="metronome" title="Metronome" @click="metronome = !metronome">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M8 21h8l-2.2-15.5A1.5 1.5 0 0 0 12.3 4h-.6a1.5 1.5 0 0 0-1.5 1.5L8 21Z" /><path d="M6.5 16h11" /><path d="m12 14 4-7" />
          </svg>
        </IconToggle>
        <!-- pattern overlays: stack drum/bass patterns from the library under the grid -->
        <button class="drumsec patbtn" title="Add patterns (drum / bass) looping under the grid" @click="pickerOpen = true; pickerQuery = ''">
          <svg class="drumico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
            <ellipse cx="12" cy="7" rx="8" ry="3" /><path d="M4 7v9c0 1.7 3.6 3 8 3s8-1.3 8-3V7" /><path d="M12 10v9" />
          </svg>
          + pattern<span v-if="overlays.length" class="patcount">{{ overlays.length }}</span>
        </button>
        <TempoStepper :tempo="cur.bpm" @update:tempo="cur.bpm = $event" />
        <label class="bpb-l">Beats/bar <input class="bpb" type="number" min="1" max="16" v-model.number="cur.beatsPerBar" /></label>
        <TimeReadout>bar {{ currentBar || 1 }} / {{ totalBars }}</TimeReadout>
        <span class="spacer" />
        <IconToggle :on="cfgOpen" title="Drone settings" @click="cfgOpen = !cfgOpen">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2Z" />
            <circle cx="12" cy="12" r="3" />
          </svg>
        </IconToggle>

        <!-- metronome settings strip: revealed when the metronome is on (like the
             song bar), so it's obviously configurable from the toggle -->
        <template #strips>
          <div class="secstrip" v-if="metronome">
            <span class="muted small">Metronome</span>
            <MetronomeSettings v-model:vol="metroVol" :clicks="clicks" @cycle="cycleClick" />
          </div>
          <!-- MIXER: one channel strip per pattern overlay (mute / vol / pan /
               reverb+chorus sends / instrument for melodic patterns) + the drone -->
          <div class="secstrip ovrow" v-for="(o, i) in overlays" :key="o.id">
            <button class="chbtn" :class="{ on: o.mute }" @click="o.mute = !o.mute; persistOverlays()" title="Mute">M</button>
            <button class="chbtn solo" :class="{ on: o.solo }" @click="o.solo = !o.solo; persistOverlays()" title="Solo">S</button>
            <span class="muted small ovname" :title="o.title">{{ o.title }}</span>
            <span class="sfbadge" :class="synthState"
              :title="synthState === 'ready' ? 'Soundfont synth active' : synthState === 'boot' ? 'Soundfont synth booting…' : synthState === 'failed' ? 'Soundfont unavailable — fallback kit' : 'Synth starts with playback'">
              {{ synthState === 'ready' ? 'SF' : synthState === 'boot' ? '…' : synthState === 'failed' ? '808' : 'SF?' }}</span>
            <template v-if="o.data">
              <button v-if="o.data.notes.length" class="ovinst" @click="instPickOverlay = o"
                :title="'Instrument: ' + GM_NAMES[o.mix.prog || 0] + ' — click to change (fuzzy search)'">
                {{ GM_NAMES[o.mix.prog || 0] }}</button>
              <span v-if="o.data.notes.length" class="ovoct" :title="'Octave ' + (o.mix.oct > 0 ? '+' + o.mix.oct : o.mix.oct)">
                <button @click="o.mix = { ...o.mix, oct: Math.max(-2, (o.mix.oct || 0) - 1) }; persistOverlays()" :disabled="o.mix.oct <= -2">−</button>
                <b>{{ o.mix.oct || 0 }}</b>
                <button @click="o.mix = { ...o.mix, oct: Math.min(2, (o.mix.oct || 0) + 1) }; persistOverlays()" :disabled="o.mix.oct >= 2">+</button>
              </span>
              <input type="range" min="0" max="1.5" step="0.05" v-model.number="o.vol" @change="persistOverlays"
                :title="'Volume ' + Math.round(o.vol * 100) + '%'" />
              <Knob class="kpan" :model-value="o.mix.pan" @update:model-value="o.mix = { ...o.mix, pan: $event }; persistOverlays()"
                :min="-1" :max="1" :default="0" color="var(--deg-5)" title="Pan (L/R)" />
              <Knob class="krev" :model-value="o.mix.rev" @update:model-value="o.mix = { ...o.mix, rev: $event }; persistOverlays()"
                :min="0" :max="1" :default="0.3" color="var(--deg-2)" title="Reverb send" />
              <Knob class="kcho" :model-value="o.mix.cho" @update:model-value="o.mix = { ...o.mix, cho: $event }; persistOverlays()"
                :min="0" :max="1" :default="0" color="var(--deg-1)" title="Chorus send" />
              <button class="chbtn fxbtn" :class="{ on: pedalActive(o), open: pedalOpenId === o.id }"
                @click="pedalOpenId = pedalOpenId === o.id ? null : o.id"
                :title="'Pedalboard — comp/TS/amp/mod/eq/vol/delay/reverb insert' + (pedalActive(o) ? ' (on)' : '')">FX</button>
              <span class="muted small ovlen">{{ o.data.beats }} beats ≈ {{ Math.ceil(o.data.beats / (cur.beatsPerBar || 4)) }} bars</span>
            </template>
            <span v-else-if="o.err" class="muted small drumerr">⚠ {{ o.err }}</span>
            <span v-else class="muted small ovload">loading…</span>
            <button v-if="o.data && o.data.notes.length" class="ovgrid" @click="applyPatternGrid(o)"
              title="Load this pattern's chord grid (chords + key + meter) so the drone follows it">grid ⟳</button>
            <button class="ovdel" @click="removeOverlay(i)" title="Remove this pattern">×</button>
          </div>
          <!-- the open strip's pedalboard: the same board as the song mixer -->
          <div class="secstrip ovfxrow" v-for="o in overlays.filter((x) => x.id === pedalOpenId && x.data)" :key="'fx' + o.id">
            <PedalBoard :cfg="o.pedal || PEDAL_DEF" @patch="(st, part) => patchOverlayPedal(o, st, part)" />
          </div>
          <!-- the drone as a strip in the same mixer (full sound design in the gear panel) -->
          <div class="secstrip ovrow" v-if="overlays.length">
            <button class="chbtn" :class="{ on: droneMute }" @click="droneMute = !droneMute" title="Mute the drone">M</button>
            <button class="chbtn solo" :class="{ on: droneSolo }" @click="droneSolo = !droneSolo" title="Solo the drone">S</button>
            <span class="muted small ovname">Drone</span>
            <input type="range" min="-40" max="0" step="1" v-model.number="params.volume"
              :title="'Drone volume ' + params.volume + ' dB'" />
            <Knob class="kpan" :model-value="dronePan" @update:model-value="dronePan = $event"
              :min="-1" :max="1" :default="0" color="var(--deg-5)" title="Pan (L/R)" />
            <span class="muted small ovlen">chords of the grid · full settings in ⚙</span>
          </div>
        </template>

        <!-- bourdon (drone) settings panel (gear, docked above the bar) -->
        <template #panel>
          <div class="cfgpanel" v-if="cfgOpen">
            <div class="cfg-cols">
              <div class="cfgcol">
                <div class="col-title">Drone</div>
                <label>Wave
                  <select v-model="params.wave">
                    <option>sine</option><option>triangle</option><option>sawtooth</option><option>square</option>
                  </select>
                </label>
                <label>Octave <input type="range" min="1" max="5" step="1" v-model.number="params.octave" /> {{ params.octave }}</label>
                <label>Volume <input type="range" min="-40" max="0" step="1" v-model.number="params.volume" /> {{ params.volume }} dB</label>
                <label>Attack <input type="range" min="0" max="1" step="0.005" v-model.number="params.attack" /> {{ params.attack }} s</label>
                <label>Decay <input type="range" min="0" max="2" step="0.05" v-model.number="params.decay" /> {{ params.decay }} s</label>
                <label>Sustain <input type="range" min="0" max="1" step="0.05" v-model.number="params.sustain" /> {{ Math.round(params.sustain * 100) }} %</label>
                <label>Release <input type="range" min="0" max="3" step="0.05" v-model.number="params.release" /> {{ params.release }} s</label>
                <label>Cutoff <input type="range" min="100" max="4000" step="50" v-model.number="params.cutoff" /> {{ params.cutoff }} Hz</label>
                <label>Filter Q <input type="range" min="0" max="12" step="0.5" v-model.number="params.filterQ" /> {{ params.filterQ }}</label>
                <label>Detune <input type="range" min="-1200" max="1200" step="10" v-model.number="params.detune" /> {{ params.detune }} c</label>
                <label>Reverb <input type="range" min="0" max="1" step="0.05" v-model.number="params.wet" /> {{ Math.round(params.wet * 100) }} %</label>
                <label>Spread <input type="range" min="0" max="60" step="2" v-model.number="params.spread" /> {{ params.spread }} c</label>
              </div>
            </div>
          </div>
        </template>
      </TransportBar>
      <!-- clearance so the grid can scroll out from under the fixed bar -->
      <div class="transport-clearance"></div>

      <!-- instrument picker: the shared fuzzy modal (same as the song mixer) -->
      <InstrumentPicker v-if="instPickOverlay" :title="'Instrument — ' + instPickOverlay.title"
        :options="instOptions" :current-key="'gm:' + (instPickOverlay.mix.prog || 0)"
        @pick="pickInstrument" @close="instPickOverlay = null" />

      <!-- pattern picker modal: all patterns (category=pattern), searchable, with their
           type + tags (drum / bass / blues / …) and length; click to stack -->
      <div v-if="pickerOpen" class="patmodal-veil" @mousedown.self="pickerOpen = false" @keydown="onPickerKey">
        <div class="patmodal">
          <div class="pm-head">
            <strong>Patterns</strong>
            <input class="pm-search" v-model="pickerQuery" v-focus placeholder="filter by name or tag (drum, blues…)"
              @keydown.esc="pickerOpen = false" />
            <button class="pm-close" @click="pickerOpen = false" title="Close">×</button>
          </div>
          <div v-if="!pickerFiltered.length" class="muted small pm-empty">No pattern matches.</div>
          <ul class="pm-list">
            <li v-for="d in pickerFiltered" :key="d.id" class="pm-item" :class="{ added: isStacked(d.id) }">
              <button class="pm-add" :disabled="isStacked(d.id)" @click="addOverlay(d.id)"
                :title="isStacked(d.id) ? 'Already in the stack' : 'Add to the stack'">
                <svg v-if="isStacked(d.id)" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">
                  <polyline points="20 6 9 17 4 12" />
                </svg>
                <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round">
                  <line x1="12" y1="5" x2="12" y2="19" /><line x1="5" y1="12" x2="19" y2="12" />
                </svg>
              </button>
              <span class="pm-meta" @click="!isStacked(d.id) && addOverlay(d.id)">
                <span class="pm-title">{{ d.title }}</span>
                <span class="pm-tags">
                  <span v-for="t in patLabels(d)" :key="t" class="pm-tag">{{ t }}</span>
                  <span v-if="!patLabels(d).length" class="muted small">no tags</span>
                </span>
              </span>
              <span class="pm-len muted">{{ d.bars }} bars</span>
            </li>
          </ul>
        </div>
      </div>

      <!-- header: name + key -->
      <div class="toolbar">
        <label class="nm-in">Name <input v-model="cur.name" placeholder="structure name" /></label>
        <span class="keysel" title="Key (tonality)">
          <span class="muted">Key</span>
          <select :value="keyNote" @change="setKey($event.target.value, keyMode)">
            <option v-for="n in NOTE_NAMES" :key="n">{{ n }}</option>
          </select>
          <select class="modesel" :value="keyMode" @change="setKey(keyNote, $event.target.value)" title="Mode — Major/Minor plus the church modes">
            <option v-for="m in MODES" :key="m" :value="m">{{ modeLabel(m) }}</option>
          </select>
        </span>
      </div>

      <!-- tonality helper: the diatonic scale with diagrams + degrees + colours -->
      <div class="scale">
        <div class="scard" v-for="d in scale" :key="d.roman"
             :style="{ '--c': chordColor(d.name) }" @click="addChord(d.name)" :title="'Add ' + d.name">
          <span class="sdeg">{{ d.roman }}</span>
          <span class="sname">{{ d.name }}</span>
          <ChordDiagram :name="d.name" :frets="shapeOf(d.name).frets" :base-fret="shapeOf(d.name).base_fret"
            :color="chordColor(d.name)" />
        </div>
      </div>

      <!-- known progressions -->
      <div class="presets">
        <span class="muted">Progressions:</span>
        <button v-for="p in PRESETS" :key="p.label" @click="applyPreset(p)">{{ p.label }}</button>
      </div>

      <!-- manual chord editor -->
      <label class="chords-in">Chords
        <textarea v-model="cur.chords" rows="2"
          placeholder="C G Am F   (space = one bar; comma = chords within a bar; | ignored)"></textarea>
      </label>

      <!-- grid: same filled degree-coloured tiles as a song sheet -->
      <div class="grid">
        <div class="bar pick" v-for="b in displayBars" :key="b.absBar" :class="{ playing: currentBar === b.absBar, silence: b.silence }"
          @click="seekTo(b.absBar)" :title="b.silence ? 'Silence (pattern padding) — play from this bar' : 'Play from this bar'">
          <span class="barnum">{{ b.absBar }}</span>
          <span class="bar-screen">
            <span v-if="!b.chords.length" class="chip empty" :class="{ dark: b.silence }">𝄽</span>
            <span v-for="(c, ci) in b.chords" :key="ci" class="chip" :class="{ multi: b.chords.length > 1 }"
              :style="tileStyle(c)">
              <span class="chip-name">{{ c }}</span>
              <span class="chip-deg" v-if="degree(c) && b.chords.length <= 2">{{ degree(c) }}</span>
            </span>
          </span>
        </div>
        <span v-if="!bars.length" class="muted">Pick chords from the scale, a progression, or type them above.</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.create { display: grid; grid-template-columns: 220px 1fr; gap: 18px; }

/* sidebar */
.clist .chead { display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px; }
.clist ul { list-style: none; margin: 0; padding: 0; }
.clist li { display: flex; align-items: center; gap: 6px; padding: 6px 8px; border-radius: 6px; cursor: pointer; }
.clist li.on { background: var(--border); }
.clist li .nm { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.clist li .del { background: none; border: none; color: var(--muted); cursor: pointer; }
.clist li .del:hover { color: #e2555a; }
.clist .addbtn { display: inline-flex; align-items: center; justify-content: center; width: 26px; height: 26px; padding: 0; background: var(--bg); border: 1px solid var(--border); color: var(--muted); border-radius: 7px; cursor: pointer; transition: color .12s, border-color .12s, background .12s; }
.clist .addbtn:hover { color: var(--accent); border-color: var(--accent); background: var(--border); }
.clist .addbtn svg { width: 16px; height: 16px; display: block; }

/* transport: the shell (TransportBar, fixed to the viewport bottom) and the
   control atoms carry their own styles — only the create-specific bits live here */
.bpb-l { display: flex; align-items: center; gap: 5px; color: var(--muted); }
/* drum-pattern picker in the bar */
.drumsec { display: inline-flex; align-items: center; gap: 5px; color: var(--muted); }
.drumsec .drumico { width: 15px; height: 15px; flex: none; }
.drumsel { max-width: 160px; background: var(--card); color: var(--fg);
  border: 1px solid var(--border); border-radius: 6px; padding: 3px 6px; font-size: 12px; }
.secstrip .drumerr { color: #e2a05e; }
/* MIXER strips: a fixed-column grid so every row's controls line up — flex
   drifted as soon as rows had different sets (drums: no instrument/octave;
   drone: no sends). Each control claims its column; missing ones leave gaps. */
.secstrip.ovrow { display: grid; align-items: center; column-gap: 10px; overflow-x: auto;
  grid-template-columns: 22px 22px minmax(80px, 170px) 34px minmax(90px, 160px) 62px 110px 26px 26px 26px 38px minmax(70px, 1fr) auto 24px; }
.ovrow > .chbtn:not(.solo):not(.fxbtn) { grid-column: 1; }
.ovrow > .chbtn.solo { grid-column: 2; }
.ovrow > .ovname { grid-column: 3; }
.ovrow > .sfbadge { grid-column: 4; justify-self: center; }
.ovrow > .ovinst { grid-column: 5; }
.ovrow > .ovoct { grid-column: 6; }
.ovrow > input[type=range] { grid-column: 7; }
.ovrow > .kpan { grid-column: 8; }
.ovrow > .krev { grid-column: 9; }
.ovrow > .kcho { grid-column: 10; }
.ovrow > .fxbtn { grid-column: 11; justify-self: start; }
.ovrow > .ovlen { grid-column: 12; }
.ovrow > .drumerr, .ovrow > .ovload { grid-column: 5 / 13; }
.ovrow > .ovgrid { grid-column: 13; }
.ovrow > .ovdel { grid-column: 14; }
.ovrow .ovname { font-weight: 600; color: var(--fg); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ovrow input[type=range] { width: 110px; }
.ovrow .ovdel { background: none; border: none; color: var(--muted); font-size: 15px; cursor: pointer; padding: 0 4px; }
.ovrow .ovdel:hover { color: #e2555a; }
.ovrow .chbtn { width: 22px; height: 22px; padding: 0; font-size: 11px; font-weight: 700;
  border: 1px solid var(--border); border-radius: 5px; background: var(--card); color: var(--muted); cursor: pointer; }
.ovrow .chbtn.on { color: #e2555a; border-color: #e2555a; }
.ovrow .chbtn.solo.on { color: var(--accent); border-color: var(--accent); }
.ovrow .fxbtn { width: auto; padding: 0 7px; font-size: 10px; letter-spacing: .3px; }
.ovrow .fxbtn.on { color: var(--accent); border-color: var(--accent); }
.ovrow .fxbtn.open { border-color: var(--accent); }
.ovrow .ovoct { display: inline-flex; align-items: center; gap: 3px; }
.ovrow .ovoct button { width: 18px; height: 18px; padding: 0; font-size: 12px; line-height: 1;
  border: 1px solid var(--border); border-radius: 4px; background: var(--card); color: var(--muted); cursor: pointer; }
.ovrow .ovoct b { min-width: 14px; text-align: center; font-size: 11px; color: var(--fg); }
.sfbadge { flex: none; font-size: 9px; font-weight: 700; letter-spacing: .3px; padding: 1px 5px;
  border-radius: 8px; border: 1px solid var(--border); color: var(--muted); }
.sfbadge.ready { color: #10b981; border-color: #10b981; }
.sfbadge.boot { color: var(--accent); border-color: var(--accent); }
.sfbadge.failed { color: #e2555a; border-color: #e2555a; }
.bar.pick { cursor: pointer; }
.ovrow .ovinst { max-width: 150px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
  background: var(--card); color: var(--fg); text-align: left; cursor: pointer;
  border: 1px solid var(--border); border-radius: 6px; padding: 2px 8px; font-size: 12px; }
.ovrow .ovinst:hover { border-color: var(--accent); }
.ovrow .ovgrid { background: none; border: 1px solid var(--border); border-radius: 6px; color: var(--muted);
  font-size: 11px; padding: 2px 7px; cursor: pointer; }
.ovrow .ovgrid:hover { color: var(--accent); border-color: var(--accent); }
/* "+ pattern" button in the bar */
.patbtn { background: var(--card); border: 1px solid var(--border); border-radius: 7px;
  color: var(--muted); padding: 4px 10px; font-size: 12px; cursor: pointer; }
.patbtn:hover { color: var(--fg); border-color: var(--accent); }
.patcount { margin-left: 5px; min-width: 15px; height: 15px; padding: 0 3px; display: inline-block;
  font-size: 10px; line-height: 15px; text-align: center; border-radius: 8px;
  background: var(--accent); color: #1a1a1a; font-weight: 700; }
/* pattern picker modal */
.patmodal-veil { position: fixed; inset: 0; z-index: 80; background: rgba(0,0,0,.45);
  display: flex; align-items: center; justify-content: center; }
.patmodal { width: min(560px, 92vw); max-height: 70vh; display: flex; flex-direction: column;
  background: var(--card); border: 1px solid var(--border); border-radius: 12px;
  box-shadow: 0 12px 40px rgba(0,0,0,.5); padding: 14px; }
.pm-head { display: flex; align-items: center; gap: 10px; margin-bottom: 10px; }
.pm-search { flex: 1; background: var(--bg); border: 1px solid var(--border); color: var(--fg);
  border-radius: 7px; padding: 6px 10px; }
.pm-close { background: none; border: none; color: var(--muted); font-size: 20px; cursor: pointer; }
.pm-close:hover { color: var(--fg); }
.pm-empty { padding: 8px 2px; }
.pm-list { list-style: none; margin: 0; padding: 0; overflow-y: auto; }
.pm-item { display: flex; align-items: center; gap: 10px; padding: 7px 6px; border-radius: 8px; }
.pm-item:hover { background: var(--border); }
.pm-item.added { opacity: .55; }
.pm-add { flex: none; width: 26px; height: 26px; border-radius: 50%; border: 1px solid var(--accent);
  background: none; color: var(--accent); cursor: pointer;
  display: inline-flex; align-items: center; justify-content: center; padding: 0; }
.pm-add svg { width: 14px; height: 14px; display: block; }
.pm-add:hover:not(:disabled) { background: var(--accent); color: #1a1a1a; }
.pm-add:disabled { border-color: var(--border); color: var(--muted); cursor: default; }
.pm-close { display: inline-flex; align-items: center; justify-content: center; width: 28px; height: 28px; padding: 0; }
.pm-meta { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 3px; cursor: pointer; }
.pm-title { color: var(--fg); font-weight: 600; font-size: 14px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.pm-tags { display: flex; flex-wrap: wrap; gap: 4px; }
.pm-tag { font-size: 11px; padding: 1px 8px; border-radius: 9px; border: 1px solid var(--border); color: var(--muted); }
.pm-len { flex: none; font-size: 12px; font-variant-numeric: tabular-nums; }
.bpb { width: 46px; text-align: center; background: var(--bg); color: var(--fg); border: 1px solid var(--border); border-radius: 6px; padding: 3px 4px; }
/* clearance so the grid can scroll clear of the fixed bar */
.transport-clearance { height: 150px; }
/* metronome strip docked above the bar (same frosted look as the song sheet) */
.secstrip { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; padding: 6px 16px; background: color-mix(in srgb, var(--card) 88%, transparent); backdrop-filter: blur(9px); -webkit-backdrop-filter: blur(9px); border-top: 1px solid var(--border); font-size: 12px; color: var(--muted); }
.secstrip .small { font-size: 11px; }

/* drone + metronome panel (docked above the fixed bar) */
.cfgpanel { display: flex; flex-direction: column; gap: 8px; padding: 10px 12px; border: none; border-top: 1px solid var(--border); background: var(--card); font-size: 12px; color: var(--muted); }
.cfg-cols { display: flex; gap: 28px; align-items: flex-start; flex-wrap: wrap; }
.cfgcol { display: flex; flex-direction: column; gap: 7px; min-width: 280px; }
.cfgpanel .col-title { color: var(--fg); font-weight: 600; }
.cfgpanel label { display: grid; grid-template-columns: 78px 1fr 52px; align-items: center; gap: 10px; }
.cfgpanel label > input[type='range'] { width: 100%; }
.cfgpanel label > select { justify-self: start; }

/* header */
.toolbar { display: flex; gap: 18px; align-items: center; flex-wrap: wrap; margin-bottom: 12px; }
.toolbar label, .keysel { display: flex; align-items: center; gap: 6px; color: var(--muted); font-size: 13px; }
.toolbar input, .keysel select { background: var(--bg); border: 1px solid var(--border); color: var(--fg); border-radius: 6px; padding: 4px 8px; }

/* tonality helper cards */
.scale { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 14px; }
.scard { display: flex; flex-direction: column; align-items: center; gap: 2px; padding: 8px 10px 4px; border: 1px solid var(--border); border-top: 3px solid var(--c); border-radius: 8px; cursor: pointer; background: var(--card); }
.scard:hover { background: var(--border); }
.scard .sdeg { font-size: 11px; font-weight: 600; color: var(--c); }
.scard .sname { font-weight: 700; color: var(--c); }

/* progressions */
.presets { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-bottom: 12px; }
.presets button { font-size: 12px; padding: 4px 12px; border: 1px solid var(--border); background: var(--bg); color: var(--fg); border-radius: 999px; cursor: pointer; }
.presets button:hover { background: var(--border); }

/* manual editor */
.chords-in { display: block; color: var(--muted); font-size: 13px; margin-bottom: 14px; }
.chords-in textarea { display: block; width: 100%; box-sizing: border-box; margin-top: 4px; background: var(--bg); border: 1px solid var(--border); color: var(--fg); border-radius: 6px; padding: 8px; font-family: ui-monospace, monospace; }

/* grid — solid degree-coloured tiles, same look as the song sheet (see
   chordTiles.js: background + text colour come from tileStyle()) */
.grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(96px, 1fr)); gap: 6px; }
.bar { display: flex; align-items: stretch; gap: 3px; position: relative; padding: 12px 3px 3px; min-height: 52px; background: transparent; border-radius: 8px; }
.bar.playing { outline: 2px solid var(--accent); outline-offset: 1px; }
.barnum { position: absolute; top: 1px; left: 4px; font-size: 9px; color: var(--muted); font-variant-numeric: tabular-nums; z-index: 1; }
.bar-screen { display: contents; }
.chip { flex: 1 1 0; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 3px; font-size: 17px; font-weight: 800; line-height: 1; padding: 6px 5px; border-radius: 6px; white-space: nowrap; box-shadow: inset 0 -3px 0 rgba(0, 0, 0, 0.18); }
.chip.multi { font-size: 13px; font-weight: 700; padding: 4px 3px; min-width: 0; box-shadow: inset 0 -2px 0 rgba(0, 0, 0, 0.18); }
.chip.multi .chip-name { max-width: 100%; overflow: hidden; text-overflow: ellipsis; }
.chip-deg { font-size: 12px; font-weight: 800; letter-spacing: .04em; line-height: 1; padding: 2px 7px; border-radius: 999px; background: color-mix(in srgb, currentColor 18%, transparent); font-variant-numeric: tabular-nums; }
.chip.multi .chip-deg { font-size: 9px; padding: 1px 5px; }
.chip.empty { color: var(--muted); background: transparent; box-shadow: none; font-weight: 400; font-size: 22px; }
/* silence tiles: the cycle bars beyond the chord grid — black squares, 𝄽 */
.bar.silence { background: color-mix(in srgb, #000 55%, var(--bg)); border: 1px solid var(--border); }
.chip.empty.dark { color: color-mix(in srgb, var(--muted) 55%, transparent); }
</style>
