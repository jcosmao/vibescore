<script setup>
// Create: author a chord grid in a chosen key and play it with the bourdon drone.
// Reuses the song sheet's look (bar boxes, degree colours, floating config bar)
// and music-theory helpers. Structures are stored client-side in localStorage.
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { createPlayer } from '../playback.js'
import { fetchDrumPattern } from '../drumPattern.js'
import { searchSongs } from '../api.js'
import { diatonicChords, chordDegree } from '../music.js'
import { useChordTiles } from '../chordTiles.js'
import { chordShape } from '../chordlib.js'
import ChordDiagram from '../components/ChordDiagram.vue'
import TransportBar from '../components/transport/TransportBar.vue'
import PlayButton from '../components/transport/PlayButton.vue'
import IconToggle from '../components/transport/IconToggle.vue'
import TempoStepper from '../components/transport/TempoStepper.vue'
import MetronomeSettings from '../components/transport/MetronomeSettings.vue'
import TimeReadout from '../components/transport/TimeReadout.vue'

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
function delStruct(id) {
  if (!confirm('Delete this structure?')) return
  structures.value = structures.value.filter((s) => s.id !== id)
  if (selId.value === id) selId.value = structures.value[0]?.id || null
  stop()
}
// migrate older structures that have no key
watch(cur, (c) => { if (c && c.key == null) c.key = 'C Major' }, { immediate: true })

// --- key helper -------------------------------------------------------------
const NOTE_NAMES = ['C', 'C#', 'D', 'Eb', 'E', 'F', 'F#', 'G', 'Ab', 'A', 'Bb', 'B']
const keyNote = computed(() => (cur.value?.key || 'C Major').match(/^([A-G][#b]?)/)?.[1] || 'C')
const keyMode = computed(() => (/minor/i.test(cur.value?.key || '') ? 'Minor' : 'Major'))
function setKey(note, mode) { if (cur.value) cur.value.key = `${note} ${mode}` }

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

// --- drum-pattern overlay ----------------------------------------------------
// Pick a drum pattern from the library (the songs tagged "drum") and loop it
// over the grid: its MIDI drum hits are re-scheduled beat-relative on the same
// Tone transport as the bourdon, so it follows the grid tempo exactly.
const drumList = ref([])            // [{id, title}] — songs tagged "drum"
const drumSelId = ref(localStorage.getItem('createDrumPattern') || '')
const drumData = ref(null)          // parsed {events, beats} for the selection
const drumVol = ref(parseFloat(localStorage.getItem('createDrumVol')) || 0.8)
const drumErr = ref('')
watch(drumVol, (v) => localStorage.setItem('createDrumVol', String(v)))
watch(drumSelId, async (id) => {
  localStorage.setItem('createDrumPattern', id || '')
  drumErr.value = ''
  drumData.value = null
  if (!id) return
  try { drumData.value = await fetchDrumPattern(id) }
  catch (e) { drumErr.value = String(e?.message || e); drumSelId.value = drumSelId.value === id ? '' : drumSelId.value }
}, { immediate: true })
onMounted(async () => {
  try { drumList.value = (await searchSongs({ tag: ['drum'], limit: 200, sort: 'title' })).songs } catch { /* none */ }
})

// --- transport (play / pause / stop, mirroring the song sheet) ---------------
const playing = ref(false)
const paused = ref(false) // stopped mid-grid, position kept (resume vs restart)
const currentBar = ref(0)
const metronome = ref(false)
const loopAll = ref(false)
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
      metronome: metronome.value, bass: true, metroVol: metroVol.value, clicks: clicks.value,
      loop: loopAll.value, drums: drumData.value, drumVol: drumVol.value, ...params.value,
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
watch([() => cur.value?.beatsPerBar, () => cur.value?.chords, selId, loopAll], () => {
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
        <IconToggle :on="loopAll" title="Loop the whole grid" @click="loopAll = !loopAll">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="m17 2 4 4-4 4" /><path d="M3 11v-1a4 4 0 0 1 4-4h14" /><path d="m7 22-4-4 4-4" /><path d="M21 13v1a4 4 0 0 1-4 4H3" />
          </svg>
        </IconToggle>
        <!-- drum-pattern overlay: pick from the library's "drum"-tagged patterns -->
        <span class="drumsec" title="Loop a drum pattern over the grid">
          <svg class="drumico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
            <ellipse cx="12" cy="7" rx="8" ry="3" /><path d="M4 7v9c0 1.7 3.6 3 8 3s8-1.3 8-3V7" /><path d="M12 10v9" />
          </svg>
          <select class="drumsel" v-model="drumSelId">
            <option value="">no drums</option>
            <option v-for="d in drumList" :key="d.id" :value="String(d.id)">{{ d.title }}</option>
          </select>
        </span>
        <TempoStepper :tempo="cur.bpm" @update:tempo="cur.bpm = $event" />
        <label class="bpb-l">Beats/bar <input class="bpb" type="number" min="1" max="16" v-model.number="cur.beatsPerBar" /></label>
        <TimeReadout>bar {{ currentBar || 1 }} / {{ bars.length }}</TimeReadout>
        <span class="spacer" />
        <IconToggle :on="cfgOpen" title="Drone (bourdon) settings" @click="cfgOpen = !cfgOpen">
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
          <!-- drum overlay strip: volume for the selected pattern (or the error) -->
          <div class="secstrip" v-if="drumSelId || drumErr">
            <span class="muted small">Drums</span>
            <template v-if="drumData">
              <input type="range" min="0" max="1.5" step="0.05" v-model.number="drumVol"
                :title="'Drum volume ' + Math.round(drumVol * 100) + '%'" />
              <span class="muted small">{{ Math.round(drumVol * 100) }}%</span>
              <span class="muted small">{{ drumData.beats }} beats, loops with the grid</span>
            </template>
            <span v-else-if="drumErr" class="muted small drumerr">⚠ {{ drumErr }}</span>
            <span v-else class="muted small">loading pattern…</span>
          </div>
        </template>

        <!-- bourdon (drone) settings panel (gear, docked above the bar) -->
        <template #panel>
          <div class="cfgpanel" v-if="cfgOpen">
            <div class="cfg-cols">
              <div class="cfgcol">
                <div class="col-title">Bourdon (drone)</div>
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

      <!-- header: name + key -->
      <div class="toolbar">
        <label class="nm-in">Name <input v-model="cur.name" placeholder="structure name" /></label>
        <span class="keysel" title="Key (tonality)">
          <span class="muted">Key</span>
          <select :value="keyNote" @change="setKey($event.target.value, keyMode)">
            <option v-for="n in NOTE_NAMES" :key="n">{{ n }}</option>
          </select>
          <span class="modetog">
            <button :class="{ on: keyMode === 'Major' }" @click="setKey(keyNote, 'Major')">Major</button>
            <button :class="{ on: keyMode === 'Minor' }" @click="setKey(keyNote, 'Minor')">Minor</button>
          </span>
        </span>
      </div>

      <!-- tonality helper: the diatonic scale with diagrams + degrees + colours -->
      <div class="scale">
        <div class="scard" v-for="d in scale" :key="d.roman"
             :style="{ '--c': chordColor(d.name) }" @click="addChord(d.name)" :title="'Add ' + d.name">
          <span class="sdeg">{{ d.roman }}</span>
          <span class="sname">{{ d.name }}</span>
          <ChordDiagram :name="d.name" :frets="shapeOf(d.name).frets" :base-fret="shapeOf(d.name).base_fret" :color="chordColor(d.name)" />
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
        <div class="bar" v-for="b in bars" :key="b.absBar" :class="{ playing: currentBar === b.absBar }">
          <span class="barnum">{{ b.absBar }}</span>
          <span class="bar-screen">
            <span v-if="!b.chords.length" class="chip empty">𝄽</span>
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
.modetog { display: inline-flex; border: 1px solid var(--border); border-radius: 7px; overflow: hidden; }
.modetog button { border: none; background: var(--bg); color: var(--muted); padding: 4px 10px; cursor: pointer; }
.modetog button.on { background: var(--accent); color: #1a1a1a; font-weight: 600; }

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
</style>
